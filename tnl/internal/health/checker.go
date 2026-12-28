package health

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Result struct {
	Status    string    `json:"status"` // "up", "down", "checking"
	LatencyMs int64     `json:"latency_ms"`
	CheckedAt time.Time `json:"checked_at"`
}

type Checker struct {
	mu      sync.RWMutex
	results map[string]Result
	client  *http.Client
}

func NewChecker() *Checker {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // local origins often use self-signed certs
		},
		DialContext: (&net.Dialer{
			Timeout: 1500 * time.Millisecond,
		}).DialContext,
	}
	return &Checker{
		results: make(map[string]Result),
		client: &http.Client{
			Timeout:   2500 * time.Millisecond,
			Transport: tr,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *Checker) Probe(ctx context.Context, target string) Result {
	start := time.Now()
	status := "down"

	u, err := url.Parse(target)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
		if reqErr == nil {
			resp, doErr := c.client.Do(req)
			if doErr == nil {
				_ = resp.Body.Close()
				status = "up"
			} else {
				// Fallback to raw TCP dial in case the local service rejects HEAD or isn't HTTP
				host := u.Host
				if _, _, splitErr := net.SplitHostPort(host); splitErr != nil {
					if u.Scheme == "https" {
						host = net.JoinHostPort(u.Hostname(), "443")
					} else {
						host = net.JoinHostPort(u.Hostname(), "80")
					}
				}
				conn, dialErr := (&net.Dialer{Timeout: 1500 * time.Millisecond}).DialContext(ctx, "tcp", host)
				if dialErr == nil {
					_ = conn.Close()
					status = "up"
				}
			}
		}
	}

	res := Result{
		Status:    status,
		LatencyMs: time.Since(start).Milliseconds(),
		CheckedAt: time.Now().UTC(),
	}

	c.mu.Lock()
	c.results[target] = res
	c.mu.Unlock()
	return res
}

func (c *Checker) Get(target string) Result {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if res, ok := c.results[target]; ok {
		return res
	}
	return Result{Status: "checking"}
}

func (c *Checker) Remove(target string) {
	c.mu.Lock()
	delete(c.results, target)
	c.mu.Unlock()
}
