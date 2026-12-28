package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/alyoxx/tnl/internal/api"
	"github.com/alyoxx/tnl/internal/cloudflared"
	"github.com/alyoxx/tnl/internal/config"
	"github.com/alyoxx/tnl/internal/qr"
	"github.com/alyoxx/tnl/internal/selfupdate"
	"github.com/alyoxx/tnl/internal/tunnel"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	cmd := os.Args[1]
	switch cmd {
	case "serve":
		runServe(os.Args[2:])
	case "ls", "list":
		runList()
	case "rm", "remove", "delete":
		runRemove(os.Args[2:])
	case "kill":
		runKill()
	case "update":
		runUpdate()
	case "version", "-v", "--version":
		fmt.Printf("tnl %s\n", version)
	case "-h", "--help", "help":
		printUsage()
	default:
		runExpose(os.Args[1:])
	}
}

func daemonAddr() string {
	if a := os.Getenv("TNL_ADDR"); a != "" {
		return strings.TrimRight(a, "/")
	}
	return "http://127.0.0.1:8787"
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	defaultListen := os.Getenv("TNL_LISTEN")
	if defaultListen == "" {
		defaultListen = "127.0.0.1:8787"
	}
	listen := fs.String("listen", defaultListen, "HTTP listen address")
	_ = fs.Parse(args)

	store, err := config.Open("")
	if err != nil {
		fatalf("failed to open config: %v", err)
	}
	dataDir, err := config.DataDir()
	if err != nil {
		fatalf("failed to resolve data dir: %v", err)
	}

	cfMgr := cloudflared.NewManager(dataDir)
	svc := tunnel.NewService(store, cfMgr, version)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	svc.StartBackground(ctx)

	srv := &http.Server{
		Addr:              *listen,
		Handler:           api.NewServer(svc),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		fmt.Printf("tnl %s listening on http://%s\n", version, *listen)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		svc.Shutdown()
		fatalf("server error: %v", err)
	case <-ctx.Done():
		fmt.Println("\nshutting down tnl...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		svc.Shutdown()
	}
}

func runExpose(args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: tnl <port_or_url> <sub> [--ttl 2h]")
		os.Exit(1)
	}
	rawTarget := args[0]
	sub := args[1]

	fs := flag.NewFlagSet("expose", flag.ExitOnError)
	ttlStr := fs.String("ttl", "", "optional time-to-live (e.g. 30m, 2h, 1d)")
	_ = fs.Parse(args[2:])

	target := normalizeCLITarget(rawTarget)
	ttlMinutes, err := parseTTLMinutes(*ttlStr)
	if err != nil {
		fatalf("invalid --ttl: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	var route tunnel.RouteView
	if err := callDaemon(ctx, http.MethodPost, "/api/routes", map[string]any{
		"sub":         sub,
		"target":      target,
		"ttl_minutes": ttlMinutes,
	}, &route); err == nil {
		printExposedRoute(route, false)
		return
	}

	// Fallback to direct config mode if daemon is not running
	svc := openStandaloneService()
	route, err = svc.Expose(ctx, sub, target, ttlMinutes)
	if err != nil {
		fatalf("%v", err)
	}
	printExposedRoute(route, ttlMinutes > 0)
}

func printExposedRoute(route tunnel.RouteView, warnNoDaemon bool) {
	fmt.Printf("\n  Public URL : %s\n", route.URL)
	fmt.Printf("  Target     : %s\n", route.Target)
	if route.TTLMinutes > 0 && route.ExpiresAt != nil {
		fmt.Printf("  Expires    : %s (%d min)\n", route.ExpiresAt.Local().Format("15:04:05 MST"), route.TTLMinutes)
	} else {
		fmt.Printf("  Expires    : Permanent\n")
	}
	if warnNoDaemon {
		fmt.Printf("  Note       : tnl daemon is not running; start `tnl serve` so TTL auto-expiry fires on time.\n")
	}
	if code, err := qr.RenderTerminal(route.URL); err == nil {
		fmt.Println()
		fmt.Print(code)
	}
	fmt.Println()
}

func runList() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var resp struct {
		Routes []tunnel.RouteView `json:"routes"`
	}
	if err := callDaemon(ctx, http.MethodGet, "/api/routes", nil, &resp); err != nil {
		svc := openStandaloneService()
		resp.Routes = svc.ListRoutes()
	}

	if len(resp.Routes) == 0 {
		fmt.Println("No active tunnels.")
		return
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "SUB\tPUBLIC URL\tTARGET\tHEALTH\tTTL")
	for _, r := range resp.Routes {
		ttlLabel := "permanent"
		if r.TTLMinutes > 0 {
			ttlLabel = formatRemaining(r.RemainingSeconds)
		}
		healthLabel := r.TargetStatus
		if healthLabel == "" {
			healthLabel = "-"
		} else if r.TargetStatus == "up" && r.LatencyMs > 0 {
			healthLabel = fmt.Sprintf("up (%dms)", r.LatencyMs)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Sub, r.URL, r.Target, healthLabel, ttlLabel)
	}
	_ = w.Flush()
}

func runRemove(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: tnl rm <sub>")
		os.Exit(1)
	}
	sub := args[0]
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := callDaemon(ctx, http.MethodDelete, "/api/routes/"+url.PathEscape(sub), nil, nil); err == nil {
		fmt.Printf("Removed tunnel: %s\n", sub)
		return
	}
	svc := openStandaloneService()
	if err := svc.Delete(ctx, sub); err != nil {
		fatalf("%v", err)
	}
	fmt.Printf("Removed tunnel: %s\n", sub)
}

func runKill() {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	var out struct {
		Killed int `json:"killed"`
	}
	if err := callDaemon(ctx, http.MethodPost, "/api/kill", nil, &out); err == nil {
		fmt.Printf("Kill switch activated: cleared %d tunnel(s).\n", out.Killed)
		return
	}
	svc := openStandaloneService()
	n, err := svc.KillAll(ctx)
	if err != nil {
		fatalf("%v", err)
	}
	fmt.Printf("Kill switch activated: cleared %d tunnel(s).\n", n)
}

func runUpdate() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	latest, updated, err := selfupdate.Update(ctx, version)
	if err != nil {
		fatalf("update failed: %v", err)
	}
	if !updated {
		fmt.Printf("tnl is already up to date (%s).\n", latest)
		return
	}
	fmt.Printf("Updated tnl to %s. If running as a systemd service, run: sudo systemctl restart tnl\n", latest)
}

func openStandaloneService() *tunnel.Service {
	store, err := config.Open("")
	if err != nil {
		fatalf("failed to open config: %v", err)
	}
	dataDir, err := config.DataDir()
	if err != nil {
		fatalf("failed to resolve data dir: %v", err)
	}
	return tunnel.NewService(store, cloudflared.NewManager(dataDir), version)
}

func callDaemon(ctx context.Context, method, path string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, daemonAddr()+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var errObj struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &errObj) == nil && errObj.Error != "" {
			fatalf("%s", errObj.Error)
		}
		fatalf("server returned HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func normalizeCLITarget(raw string) string {
	raw = strings.TrimSpace(raw)
	if port, err := strconv.Atoi(raw); err == nil && port > 0 && port <= 65535 {
		return fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	if strings.HasPrefix(raw, ":") {
		return "http://127.0.0.1" + raw
	}
	if !strings.Contains(raw, "://") {
		return "http://" + raw
	}
	return raw
}

func parseTTLMinutes(s string) (int, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "0" || s == "perm" || s == "permanent" {
		return 0, nil
	}
	if strings.HasSuffix(s, "d") {
		daysStr := strings.TrimSuffix(s, "d")
		days, err := strconv.Atoi(daysStr)
		if err != nil || days < 0 {
			return 0, errors.New("invalid day duration")
		}
		return days * 24 * 60, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, errors.New("expected duration like 30m, 2h, or 1d")
	}
	mins := int(d.Minutes())
	if d > 0 && mins == 0 {
		mins = 1
	}
	return mins, nil
}

func formatRemaining(sec int64) string {
	if sec <= 0 {
		return "expiring"
	}
	d := time.Duration(sec) * time.Second
	if d >= time.Hour {
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	if d >= time.Minute {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%ds", sec)
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "tnl: "+format+"\n", args...)
	os.Exit(1)
}

func printUsage() {
	fmt.Printf(`tnl %s — Cloudflare Tunnel controller & web dashboard

Usage:
  tnl serve [--listen 127.0.0.1:8787]        Start API server, web UI, and cloudflared
  tnl <port_or_url> <sub> [--ttl 2h]         Expose a local port/URL and print QR code
  tnl ls                                     List active tunnels
  tnl rm <sub>                               Remove a tunnel and its DNS record
  tnl kill                                   Emergency kill switch (remove all tunnels)
  tnl update                                 Update tnl from GitHub Releases
  tnl version                                Print version
`, version)
}
