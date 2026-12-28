package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Route struct {
	Sub        string     `json:"sub"`
	FQDN       string     `json:"fqdn"`
	URL        string     `json:"url"`
	Target     string     `json:"target"`
	TTLMinutes int        `json:"ttl_minutes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

type Config struct {
	APIToken    string    `json:"api_token"`
	AccountID   string    `json:"account_id"`
	AccountName string    `json:"account_name,omitempty"`
	ZoneID      string    `json:"zone_id"`
	BaseDomain  string    `json:"base_domain"`
	TunnelID    string    `json:"tunnel_id"`
	TunnelName  string    `json:"tunnel_name,omitempty"`
	TunnelToken string    `json:"tunnel_token"`
	Routes      []Route   `json:"routes"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (c Config) IsConfigured() bool {
	return c.APIToken != "" &&
		c.AccountID != "" &&
		c.ZoneID != "" &&
		c.BaseDomain != "" &&
		c.TunnelID != "" &&
		c.TunnelToken != ""
}

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func DefaultConfigPath() (string, error) {
	if p := os.Getenv("TNL_CONFIG"); p != "" {
		return p, nil
	}
	if d := os.Getenv("TNL_DATA_DIR"); d != "" {
		return filepath.Join(d, "config.json"), nil
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "tnl", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "tnl", "config.json"), nil
}

func DataDir() (string, error) {
	p, err := DefaultConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Dir(p), nil
}

func Open(path string) (*Store, error) {
	if path == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return nil, err
		}
	}
	s := &Store{
		path: path,
		cfg:  Config{Routes: []Route{}},
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.cfg = Config{Routes: []Route{}}
			return nil
		}
		return err
	}
	if len(data) == 0 {
		s.cfg = Config{Routes: []Route{}}
		return nil
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if cfg.Routes == nil {
		cfg.Routes = []Route{}
	}
	s.cfg = cfg
	return nil
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cp := s.cfg
	cp.Routes = make([]Route, len(s.cfg.Routes))
	copy(cp.Routes, s.cfg.Routes)
	return cp
}

func (s *Store) Update(fn func(cfg *Config) error) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cp := s.cfg
	cp.Routes = make([]Route, len(s.cfg.Routes))
	copy(cp.Routes, s.cfg.Routes)

	if err := fn(&cp); err != nil {
		return Config{}, err
	}
	if cp.Routes == nil {
		cp.Routes = []Route{}
	}
	cp.UpdatedAt = time.Now().UTC()

	if err := s.writeLocked(cp); err != nil {
		return Config{}, err
	}
	s.cfg = cp

	out := cp
	out.Routes = make([]Route, len(cp.Routes))
	copy(out.Routes, cp.Routes)
	return out, nil
}

func (s *Store) writeLocked(cfg Config) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "config-*.json.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(s.path, 0o600)
}
