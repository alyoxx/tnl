package cloudflared

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

type State string

const (
	StateStopped      State = "stopped"
	StateDownloading  State = "downloading"
	StateStarting     State = "starting"
	StateConnected    State = "connected"
	StateReconnecting State = "reconnecting"
	StateError        State = "error"
)

type Status struct {
	State          State      `json:"state"`
	PID            int        `json:"pid"`
	BinaryPath     string     `json:"binary_path"`
	Version        string     `json:"version,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	RestartCount   int        `json:"restart_count"`
	ConnectedSince *time.Time `json:"connected_since,omitempty"`
}

type Manager struct {
	dataDir string

	mu             sync.RWMutex
	status         Status
	token          string
	cancel         context.CancelFunc
	doneCh         chan struct{}
	activeCmd      *exec.Cmd
	supervisorLive bool
}

func NewManager(dataDir string) *Manager {
	return &Manager{
		dataDir: dataDir,
		status: Status{
			State: StateStopped,
		},
	}
}

func (m *Manager) localBinPath() string {
	return filepath.Join(m.dataDir, "cloudflared")
}

func (m *Manager) FindBinary() (string, bool) {
	local := m.localBinPath()
	if info, err := os.Stat(local); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return local, true
	}
	if p, err := exec.LookPath("cloudflared"); err == nil {
		return p, true
	}
	return "", false
}

func downloadURLForArch() (string, error) {
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("automatic cloudflared download supports linux; detected %s", runtime.GOOS)
	}
	var arch string
	switch runtime.GOARCH {
	case "amd64":
		arch = "amd64"
	case "arm64":
		arch = "arm64"
	case "arm":
		arch = "arm"
	default:
		return "", fmt.Errorf("unsupported architecture: %s", runtime.GOARCH)
	}
	return fmt.Sprintf("https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-%s", arch), nil
}

func (m *Manager) EnsureBinary(ctx context.Context) (string, error) {
	if p, ok := m.FindBinary(); ok {
		m.mu.Lock()
		m.status.BinaryPath = p
		m.mu.Unlock()
		m.refreshVersion(ctx, p)
		return p, nil
	}

	dlURL, err := downloadURLForArch()
	if err != nil {
		m.setError(err.Error())
		return "", err
	}

	m.mu.Lock()
	m.status.State = StateDownloading
	m.status.LastError = ""
	m.mu.Unlock()

	if err := os.MkdirAll(m.dataDir, 0o700); err != nil {
		m.setError(err.Error())
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		m.setError(err.Error())
		return "", err
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		m.setError(err.Error())
		return "", fmt.Errorf("download cloudflared failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("download cloudflared HTTP %d", resp.StatusCode)
		m.setError(err.Error())
		return "", err
	}

	tmp, err := os.CreateTemp(m.dataDir, "cloudflared-*.tmp")
	if err != nil {
		m.setError(err.Error())
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, io.LimitReader(resp.Body, 256<<20)); err != nil {
		_ = tmp.Close()
		m.setError(err.Error())
		return "", err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		m.setError(err.Error())
		return "", err
	}
	if err := tmp.Close(); err != nil {
		m.setError(err.Error())
		return "", err
	}

	dest := m.localBinPath()
	if err := os.Rename(tmpPath, dest); err != nil {
		m.setError(err.Error())
		return "", err
	}
	cleanup = false

	m.mu.Lock()
	m.status.BinaryPath = dest
	m.mu.Unlock()
	m.refreshVersion(ctx, dest)
	return dest, nil
}

func (m *Manager) refreshVersion(ctx context.Context, binPath string) {
	vctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vctx, binPath, "--version").CombinedOutput()
	if err != nil {
		return
	}
	line := strings.TrimSpace(string(out))
	m.mu.Lock()
	m.status.Version = line
	m.mu.Unlock()
}

func (m *Manager) Start(ctx context.Context, tunnelToken string) error {
	tunnelToken = strings.TrimSpace(tunnelToken)
	if tunnelToken == "" {
		return errors.New("missing tunnel token")
	}

	binPath, err := m.EnsureBinary(ctx)
	if err != nil {
		return err
	}

	m.Stop()

	supCtx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})

	m.mu.Lock()
	m.token = tunnelToken
	m.cancel = cancel
	m.doneCh = doneCh
	m.supervisorLive = true
	m.status.BinaryPath = binPath
	m.status.State = StateStarting
	m.status.LastError = ""
	m.status.RestartCount = 0
	m.status.ConnectedSince = nil
	m.mu.Unlock()

	go m.supervise(supCtx, doneCh, binPath, tunnelToken)
	return nil
}

func (m *Manager) Restart(ctx context.Context) error {
	m.mu.RLock()
	tok := m.token
	m.mu.RUnlock()
	if tok == "" {
		return errors.New("tunnel not started")
	}
	return m.Start(ctx, tok)
}

func (m *Manager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	doneCh := m.doneCh
	cmd := m.activeCmd
	m.cancel = nil
	m.doneCh = nil
	m.supervisorLive = false
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(4 * time.Second):
			m.mu.RLock()
			c := m.activeCmd
			m.mu.RUnlock()
			if c != nil && c.Process != nil {
				_ = c.Process.Kill()
			}
			<-doneCh
		}
	}

	m.mu.Lock()
	m.status.State = StateStopped
	m.status.PID = 0
	m.status.ConnectedSince = nil
	m.mu.Unlock()
}

func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.status
	return cp
}

func (m *Manager) setError(msg string) {
	m.mu.Lock()
	m.status.State = StateError
	m.status.LastError = msg
	m.mu.Unlock()
}

func (m *Manager) supervise(ctx context.Context, doneCh chan struct{}, binPath, tunnelToken string) {
	defer close(doneCh)
	backoff := time.Second

	for {
		if ctx.Err() != nil {
			return
		}

		m.mu.Lock()
		if m.status.RestartCount > 0 {
			m.status.State = StateReconnecting
		} else {
			m.status.State = StateStarting
		}
		m.mu.Unlock()

		runStart := time.Now()
		err := m.runOnce(ctx, binPath, tunnelToken)
		if ctx.Err() != nil {
			return
		}

		if time.Since(runStart) > 30*time.Second {
			backoff = time.Second
		}

		m.mu.Lock()
		m.status.PID = 0
		m.status.ConnectedSince = nil
		m.status.RestartCount++
		m.status.State = StateReconnecting
		if err != nil {
			m.status.LastError = err.Error()
		}
		m.mu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (m *Manager) runOnce(ctx context.Context, binPath, tunnelToken string) error {
	// Pass TUNNEL_TOKEN via environment so it does not leak in /proc/<pid>/cmdline.
	cmd := exec.Command(binPath, "tunnel", "--no-autoupdate", "run")
	cmd.Env = append(os.Environ(), "TUNNEL_TOKEN="+tunnelToken)

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	m.mu.Lock()
	m.activeCmd = cmd
	m.status.PID = cmd.Process.Pid
	m.mu.Unlock()

	var lastErrLine string
	var lineMu sync.Mutex
	scanPipe := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		for sc.Scan() {
			line := sc.Text()
			lower := strings.ToLower(line)
			if strings.Contains(lower, "registered tunnel connection") || strings.Contains(lower, "connection") && strings.Contains(lower, "registered") {
				now := time.Now().UTC()
				m.mu.Lock()
				m.status.State = StateConnected
				m.status.LastError = ""
				if m.status.ConnectedSince == nil {
					m.status.ConnectedSince = &now
				}
				m.mu.Unlock()
			} else if strings.Contains(lower, "err") || strings.Contains(lower, "failed") {
				lineMu.Lock()
				lastErrLine = line
				lineMu.Unlock()
			}
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); scanPipe(stderr) }()
	go func() { defer wg.Done(); scanPipe(stdout) }()

	waitDone := make(chan error, 1)
	go func() {
		wg.Wait()
		waitDone <- cmd.Wait()
	}()

	select {
	case <-ctx.Done():
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-waitDone:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-waitDone
		}
		m.mu.Lock()
		m.activeCmd = nil
		m.mu.Unlock()
		return ctx.Err()
	case err := <-waitDone:
		m.mu.Lock()
		m.activeCmd = nil
		m.mu.Unlock()
		lineMu.Lock()
		le := lastErrLine
		lineMu.Unlock()
		if err != nil {
			if le != "" {
				return fmt.Errorf("%v: %s", err, le)
			}
			return err
		}
		return errors.New("cloudflared exited unexpectedly")
	}
}
