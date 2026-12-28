package tunnel

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/alyoxx/tnl/internal/cloudflare"
	"github.com/alyoxx/tnl/internal/cloudflared"
	"github.com/alyoxx/tnl/internal/config"
	"github.com/alyoxx/tnl/internal/health"
)

var subRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type RouteView struct {
	Sub              string     `json:"sub"`
	FQDN             string     `json:"fqdn"`
	URL              string     `json:"url"`
	Target           string     `json:"target"`
	TTLMinutes       int        `json:"ttl_minutes"`
	CreatedAt        time.Time  `json:"created_at"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	RemainingSeconds int64      `json:"remaining_seconds"`
	TargetStatus     string     `json:"target_status"`
	LatencyMs        int64      `json:"latency_ms"`
}

type StatusView struct {
	Configured  bool               `json:"configured"`
	BaseDomain  string             `json:"base_domain"`
	AccountID   string             `json:"account_id,omitempty"`
	AccountName string             `json:"account_name,omitempty"`
	ZoneID      string             `json:"zone_id,omitempty"`
	TunnelID    string             `json:"tunnel_id,omitempty"`
	TunnelName  string             `json:"tunnel_name,omitempty"`
	RoutesCount int                `json:"routes_count"`
	Cloudflared cloudflared.Status `json:"cloudflared"`
	Version     string             `json:"version"`
}

type VerifyResponse struct {
	Valid    bool                 `json:"valid"`
	Accounts []cloudflare.Account `json:"accounts"`
	Zones    []cloudflare.Zone    `json:"zones"`
	Tunnels  []cloudflare.Tunnel  `json:"tunnels"`
}

type CompleteSetupInput struct {
	APIToken     string `json:"api_token"`
	AccountID    string `json:"account_id"`
	AccountName  string `json:"account_name"`
	ZoneID       string `json:"zone_id"`
	BaseDomain   string `json:"base_domain"`
	TunnelID     string `json:"tunnel_id"`
	TunnelName   string `json:"tunnel_name"`
	CreateTunnel bool   `json:"create_tunnel"`
}

type Service struct {
	store   *config.Store
	cfMgr   *cloudflared.Manager
	checker *health.Checker
	version string

	mu     sync.Mutex
	timers map[string]*time.Timer
	stopCh chan struct{}
}

func NewService(store *config.Store, cfMgr *cloudflared.Manager, version string) *Service {
	return &Service{
		store:   store,
		cfMgr:   cfMgr,
		checker: health.NewChecker(),
		version: version,
		timers:  make(map[string]*time.Timer),
		stopCh:  make(chan struct{}),
	}
}

func (s *Service) StartBackground(ctx context.Context) {
	cfg := s.store.Get()
	if cfg.IsConfigured() {
		go func() {
			_ = s.cfMgr.Start(ctx, cfg.TunnelToken)
		}()
		s.reconcileTimers(ctx)
		s.probeAll(ctx)
	}

	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.probeAll(context.Background())
			}
		}
	}()
}

func (s *Service) Shutdown() {
	close(s.stopCh)
	s.mu.Lock()
	for sub, t := range s.timers {
		t.Stop()
		delete(s.timers, sub)
	}
	s.mu.Unlock()
	s.cfMgr.Stop()
}

func (s *Service) Status() StatusView {
	cfg := s.store.Get()
	return StatusView{
		Configured:  cfg.IsConfigured(),
		BaseDomain:  cfg.BaseDomain,
		AccountID:   cfg.AccountID,
		AccountName: cfg.AccountName,
		ZoneID:      cfg.ZoneID,
		TunnelID:    cfg.TunnelID,
		TunnelName:  cfg.TunnelName,
		RoutesCount: len(cfg.Routes),
		Cloudflared: s.cfMgr.Status(),
		Version:     s.version,
	}
}

func (s *Service) VerifyToken(ctx context.Context, token string) (VerifyResponse, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return VerifyResponse{}, errors.New("api_token is required")
	}
	cf := cloudflare.NewClient(token)
	accounts, err := cf.ListAccounts(ctx)
	if err != nil {
		return VerifyResponse{}, err
	}
	zones, err := cf.ListZones(ctx)
	if err != nil {
		return VerifyResponse{}, err
	}
	var tunnels []cloudflare.Tunnel
	if len(accounts) > 0 {
		tunnels, err = cf.ListTunnels(ctx, accounts[0].ID)
		if err != nil {
			tunnels = []cloudflare.Tunnel{}
		}
	}
	return VerifyResponse{
		Valid:    true,
		Accounts: accounts,
		Zones:    zones,
		Tunnels:  tunnels,
	}, nil
}

func (s *Service) ListTunnelsForAccount(ctx context.Context, token, accountID string) ([]cloudflare.Tunnel, error) {
	cf := cloudflare.NewClient(token)
	return cf.ListTunnels(ctx, accountID)
}

func (s *Service) CompleteSetup(ctx context.Context, in CompleteSetupInput, startDaemon bool) (StatusView, error) {
	in.APIToken = strings.TrimSpace(in.APIToken)
	in.AccountID = strings.TrimSpace(in.AccountID)
	in.ZoneID = strings.TrimSpace(in.ZoneID)
	in.BaseDomain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(in.BaseDomain)), ".")
	in.TunnelID = strings.TrimSpace(in.TunnelID)
	in.TunnelName = strings.TrimSpace(in.TunnelName)

	if in.APIToken == "" || in.AccountID == "" || in.ZoneID == "" || in.BaseDomain == "" {
		return StatusView{}, errors.New("api_token, account_id, zone_id, and base_domain are required")
	}

	cf := cloudflare.NewClient(in.APIToken)

	if in.CreateTunnel || in.TunnelID == "" {
		name := in.TunnelName
		if name == "" {
			host, _ := os.Hostname()
			if host == "" {
				host = "arch"
			}
			name = "tnl-" + strings.ToLower(host)
		}
		tun, err := cf.CreateTunnel(ctx, in.AccountID, name)
		if err != nil {
			return StatusView{}, fmt.Errorf("failed to create tunnel: %w", err)
		}
		in.TunnelID = tun.ID
		in.TunnelName = tun.Name
	}

	tunToken, err := cf.GetTunnelToken(ctx, in.AccountID, in.TunnelID)
	if err != nil {
		return StatusView{}, fmt.Errorf("failed to retrieve tunnel token: %w", err)
	}

	_, err = s.store.Update(func(cfg *config.Config) error {
		cfg.APIToken = in.APIToken
		cfg.AccountID = in.AccountID
		cfg.AccountName = in.AccountName
		cfg.ZoneID = in.ZoneID
		cfg.BaseDomain = in.BaseDomain
		cfg.TunnelID = in.TunnelID
		cfg.TunnelName = in.TunnelName
		cfg.TunnelToken = tunToken
		return nil
	})
	if err != nil {
		return StatusView{}, err
	}

	if startDaemon {
		if err := s.cfMgr.Start(ctx, tunToken); err != nil {
			return s.Status(), fmt.Errorf("config saved, but cloudflared failed to start: %w", err)
		}
	}
	return s.Status(), nil
}

func (s *Service) ResetSetup(ctx context.Context) error {
	s.mu.Lock()
	for sub, t := range s.timers {
		t.Stop()
		delete(s.timers, sub)
	}
	s.mu.Unlock()
	s.cfMgr.Stop()

	_, err := s.store.Update(func(cfg *config.Config) error {
		*cfg = config.Config{Routes: []config.Route{}}
		return nil
	})
	return err
}

func NormalizeSub(sub string) (string, error) {
	sub = strings.ToLower(strings.TrimSpace(sub))
	if !subRegex.MatchString(sub) {
		return "", errors.New("invalid subdomain: use lowercase letters, numbers, and hyphens only")
	}
	return sub, nil
}

func NormalizeTarget(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("target is required")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid target URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("target URL must start with http:// or https://")
	}
	if u.Host == "" {
		return "", errors.New("target URL must include a host")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (s *Service) ListRoutes() []RouteView {
	cfg := s.store.Get()
	now := time.Now().UTC()
	out := make([]RouteView, 0, len(cfg.Routes))
	for _, r := range cfg.Routes {
		var rem int64
		if r.ExpiresAt != nil {
			diff := int64(r.ExpiresAt.Sub(now).Seconds())
			if diff < 0 {
				diff = 0
			}
			rem = diff
		}
		h := s.checker.Get(r.Target)
		out = append(out, RouteView{
			Sub:              r.Sub,
			FQDN:             r.FQDN,
			URL:              r.URL,
			Target:           r.Target,
			TTLMinutes:       r.TTLMinutes,
			CreatedAt:        r.CreatedAt,
			ExpiresAt:        r.ExpiresAt,
			RemainingSeconds: rem,
			TargetStatus:     h.Status,
			LatencyMs:        h.LatencyMs,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func (s *Service) Expose(ctx context.Context, subRaw, targetRaw string, ttlMinutes int) (RouteView, error) {
	cfg := s.store.Get()
	if !cfg.IsConfigured() {
		return RouteView{}, errors.New("tnl is not configured yet")
	}

	sub, err := NormalizeSub(subRaw)
	if err != nil {
		return RouteView{}, err
	}
	target, err := NormalizeTarget(targetRaw)
	if err != nil {
		return RouteView{}, err
	}
	if ttlMinutes < 0 {
		ttlMinutes = 0
	}

	fqdn := sub + "." + cfg.BaseDomain
	pubURL := "https://" + fqdn

	cf := cloudflare.NewClient(cfg.APIToken)
	existing, err := cf.GetTunnelIngress(ctx, cfg.AccountID, cfg.TunnelID)
	if err != nil {
		existing = nil
	}

	nextRules := make([]cloudflare.IngressRule, 0, len(existing)+1)
	newRule := cloudflare.IngressRule{
		Hostname: fqdn,
		Service:  target,
	}
	if strings.HasPrefix(target, "https://") {
		newRule.OriginRequest = &cloudflare.OriginRequestConfig{NoTLSVerify: true}
	}
	nextRules = append(nextRules, newRule)
	for _, r := range existing {
		if strings.EqualFold(r.Hostname, fqdn) {
			continue
		}
		if r.Hostname == "" && strings.HasPrefix(r.Service, "http_status:") {
			continue
		}
		nextRules = append(nextRules, r)
	}

	if err := cf.PutTunnelIngress(ctx, cfg.AccountID, cfg.TunnelID, nextRules); err != nil {
		return RouteView{}, err
	}
	if err := cf.UpsertCNAME(ctx, cfg.ZoneID, fqdn, cfg.TunnelID); err != nil {
		return RouteView{}, err
	}

	now := time.Now().UTC()
	var exp *time.Time
	if ttlMinutes > 0 {
		t := now.Add(time.Duration(ttlMinutes) * time.Minute)
		exp = &t
	}
	route := config.Route{
		Sub:        sub,
		FQDN:       fqdn,
		URL:        pubURL,
		Target:     target,
		TTLMinutes: ttlMinutes,
		CreatedAt:  now,
		ExpiresAt:  exp,
	}

	_, err = s.store.Update(func(c *config.Config) error {
		filtered := make([]config.Route, 0, len(c.Routes)+1)
		for _, r := range c.Routes {
			if r.Sub != sub {
				filtered = append(filtered, r)
			}
		}
		filtered = append(filtered, route)
		c.Routes = filtered
		return nil
	})
	if err != nil {
		return RouteView{}, err
	}

	s.scheduleTimer(sub, exp)
	probeRes := s.checker.Probe(ctx, target)

	var rem int64
	if exp != nil {
		rem = int64(exp.Sub(now).Seconds())
	}
	return RouteView{
		Sub:              route.Sub,
		FQDN:             route.FQDN,
		URL:              route.URL,
		Target:           route.Target,
		TTLMinutes:       route.TTLMinutes,
		CreatedAt:        route.CreatedAt,
		ExpiresAt:        route.ExpiresAt,
		RemainingSeconds: rem,
		TargetStatus:     probeRes.Status,
		LatencyMs:        probeRes.LatencyMs,
	}, nil
}

func (s *Service) Delete(ctx context.Context, subRaw string) error {
	cfg := s.store.Get()
	if !cfg.IsConfigured() {
		return errors.New("tnl is not configured yet")
	}
	sub, err := NormalizeSub(subRaw)
	if err != nil {
		return err
	}
	fqdn := sub + "." + cfg.BaseDomain

	s.cancelTimer(sub)

	cf := cloudflare.NewClient(cfg.APIToken)
	existing, err := cf.GetTunnelIngress(ctx, cfg.AccountID, cfg.TunnelID)
	if err == nil {
		filtered := make([]cloudflare.IngressRule, 0, len(existing))
		for _, r := range existing {
			if strings.EqualFold(r.Hostname, fqdn) {
				continue
			}
			filtered = append(filtered, r)
		}
		if err := cf.PutTunnelIngress(ctx, cfg.AccountID, cfg.TunnelID, filtered); err != nil {
			return err
		}
	}

	if err := cf.DeleteCNAME(ctx, cfg.ZoneID, fqdn); err != nil {
		return err
	}

	_, err = s.store.Update(func(c *config.Config) error {
		next := make([]config.Route, 0, len(c.Routes))
		for _, r := range c.Routes {
			if r.Sub != sub {
				next = append(next, r)
			}
		}
		c.Routes = next
		return nil
	})
	return err
}

func (s *Service) KillAll(ctx context.Context) (int, error) {
	cfg := s.store.Get()
	if !cfg.IsConfigured() {
		return 0, errors.New("tnl is not configured yet")
	}

	s.mu.Lock()
	for sub, t := range s.timers {
		t.Stop()
		delete(s.timers, sub)
	}
	s.mu.Unlock()

	cf := cloudflare.NewClient(cfg.APIToken)
	if err := cf.PutTunnelIngress(ctx, cfg.AccountID, cfg.TunnelID, nil); err != nil {
		return 0, err
	}

	count := len(cfg.Routes)
	for _, r := range cfg.Routes {
		_ = cf.DeleteCNAME(ctx, cfg.ZoneID, r.FQDN)
	}

	_, err := s.store.Update(func(c *config.Config) error {
		c.Routes = []config.Route{}
		return nil
	})
	return count, err
}

func (s *Service) RestartCloudflared(ctx context.Context) error {
	cfg := s.store.Get()
	if !cfg.IsConfigured() {
		return errors.New("tnl is not configured yet")
	}
	return s.cfMgr.Start(ctx, cfg.TunnelToken)
}

func (s *Service) scheduleTimer(sub string, exp *time.Time) {
	s.mu.Lock()
	if old, ok := s.timers[sub]; ok {
		old.Stop()
		delete(s.timers, sub)
	}
	if exp == nil {
		s.mu.Unlock()
		return
	}
	delay := time.Until(*exp)
	if delay <= 0 {
		s.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = s.Delete(ctx, sub)
		}()
		return
	}
	s.timers[sub] = time.AfterFunc(delay, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = s.Delete(ctx, sub)
	})
	s.mu.Unlock()
}

func (s *Service) cancelTimer(sub string) {
	s.mu.Lock()
	if t, ok := s.timers[sub]; ok {
		t.Stop()
		delete(s.timers, sub)
	}
	s.mu.Unlock()
}

func (s *Service) reconcileTimers(ctx context.Context) {
	cfg := s.store.Get()
	now := time.Now().UTC()
	for _, r := range cfg.Routes {
		if r.ExpiresAt != nil {
			if !r.ExpiresAt.After(now) {
				_ = s.Delete(ctx, r.Sub)
			} else {
				s.scheduleTimer(r.Sub, r.ExpiresAt)
			}
		}
	}
}

func (s *Service) probeAll(ctx context.Context) {
	cfg := s.store.Get()
	var wg sync.WaitGroup
	for _, r := range cfg.Routes {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			s.checker.Probe(pctx, target)
		}(r.Target)
	}
	wg.Wait()
}
