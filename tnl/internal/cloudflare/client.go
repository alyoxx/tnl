package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultBaseURL = "https://api.cloudflare.com/client/v4"

type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

func NewClient(token string) *Client {
	return &Client{
		baseURL: defaultBaseURL,
		token:   strings.TrimSpace(token),
		httpClient: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type apiResponse[T any] struct {
	Success bool       `json:"success"`
	Errors  []apiError `json:"errors"`
	Result  T          `json:"result"`
}

type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Zone struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type Tunnel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type OriginRequestConfig struct {
	NoTLSVerify bool `json:"noTLSVerify,omitempty"`
}

type IngressRule struct {
	Hostname      string               `json:"hostname,omitempty"`
	Service       string               `json:"service"`
	OriginRequest *OriginRequestConfig `json:"originRequest,omitempty"`
}

type tunnelConfigEnvelope struct {
	Config struct {
		Ingress []IngressRule `json:"ingress"`
	} `json:"config"`
}

type dnsRecord struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
	TTL     int    `json:"ttl"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("cloudflare request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}

	if out == nil {
		var env apiResponse[json.RawMessage]
		if err := json.Unmarshal(respBytes, &env); err != nil {
			if resp.StatusCode >= 400 {
				return fmt.Errorf("cloudflare HTTP %d", resp.StatusCode)
			}
			return err
		}
		if !env.Success || resp.StatusCode >= 400 {
			return formatCFError(resp.StatusCode, env.Errors)
		}
		return nil
	}

	if err := json.Unmarshal(respBytes, out); err != nil {
		if resp.StatusCode >= 400 {
			return fmt.Errorf("cloudflare HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("invalid cloudflare response: %w", err)
	}
	return nil
}

func formatCFError(status int, errs []apiError) error {
	if len(errs) > 0 {
		parts := make([]string, 0, len(errs))
		for _, e := range errs {
			parts = append(parts, fmt.Sprintf("%s (code %d)", e.Message, e.Code))
		}
		return fmt.Errorf("cloudflare API error (%d): %s", status, strings.Join(parts, "; "))
	}
	return fmt.Errorf("cloudflare API HTTP %d", status)
}

func (c *Client) ListAccounts(ctx context.Context) ([]Account, error) {
	var env apiResponse[[]Account]
	if err := c.do(ctx, http.MethodGet, "/accounts?per_page=50", nil, &env); err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, formatCFError(400, env.Errors)
	}
	return env.Result, nil
}

func (c *Client) ListZones(ctx context.Context) ([]Zone, error) {
	var env apiResponse[[]Zone]
	if err := c.do(ctx, http.MethodGet, "/zones?per_page=50&status=active", nil, &env); err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, formatCFError(400, env.Errors)
	}
	return env.Result, nil
}

func (c *Client) ListTunnels(ctx context.Context, accountID string) ([]Tunnel, error) {
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel?is_deleted=false&per_page=50", url.PathEscape(accountID))
	var env apiResponse[[]Tunnel]
	if err := c.do(ctx, http.MethodGet, path, nil, &env); err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, formatCFError(400, env.Errors)
	}
	return env.Result, nil
}

func (c *Client) CreateTunnel(ctx context.Context, accountID, name string) (Tunnel, error) {
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel", url.PathEscape(accountID))
	payload := map[string]string{
		"name":       name,
		"config_src": "cloudflare",
	}
	var env apiResponse[Tunnel]
	if err := c.do(ctx, http.MethodPost, path, payload, &env); err != nil {
		return Tunnel{}, err
	}
	if !env.Success {
		return Tunnel{}, formatCFError(400, env.Errors)
	}
	return env.Result, nil
}

func (c *Client) GetTunnelToken(ctx context.Context, accountID, tunnelID string) (string, error) {
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/token", url.PathEscape(accountID), url.PathEscape(tunnelID))
	var env apiResponse[string]
	if err := c.do(ctx, http.MethodGet, path, nil, &env); err != nil {
		return "", err
	}
	if !env.Success || env.Result == "" {
		return "", formatCFError(400, env.Errors)
	}
	return env.Result, nil
}

func (c *Client) GetTunnelIngress(ctx context.Context, accountID, tunnelID string) ([]IngressRule, error) {
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations", url.PathEscape(accountID), url.PathEscape(tunnelID))
	var env apiResponse[tunnelConfigEnvelope]
	if err := c.do(ctx, http.MethodGet, path, nil, &env); err != nil {
		return nil, err
	}
	if !env.Success {
		return nil, formatCFError(400, env.Errors)
	}
	return env.Result.Config.Ingress, nil
}

func (c *Client) PutTunnelIngress(ctx context.Context, accountID, tunnelID string, rules []IngressRule) error {
	filtered := make([]IngressRule, 0, len(rules)+1)
	for _, r := range rules {
		if r.Hostname == "" && strings.HasPrefix(r.Service, "http_status:") {
			continue
		}
		filtered = append(filtered, r)
	}
	filtered = append(filtered, IngressRule{Service: "http_status:404"})

	path := fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations", url.PathEscape(accountID), url.PathEscape(tunnelID))
	var payload tunnelConfigEnvelope
	payload.Config.Ingress = filtered
	return c.do(ctx, http.MethodPut, path, payload, nil)
}

func (c *Client) UpsertCNAME(ctx context.Context, zoneID, fqdn, tunnelID string) error {
	target := tunnelID + ".cfargotunnel.com"
	listPath := fmt.Sprintf("/zones/%s/dns_records?type=CNAME&name=%s", url.PathEscape(zoneID), url.QueryEscape(fqdn))
	var env apiResponse[[]dnsRecord]
	if err := c.do(ctx, http.MethodGet, listPath, nil, &env); err != nil {
		return err
	}
	if !env.Success {
		return formatCFError(400, env.Errors)
	}

	payload := map[string]any{
		"type":    "CNAME",
		"name":    fqdn,
		"content": target,
		"proxied": true,
		"ttl":     1,
	}

	if len(env.Result) > 0 {
		recID := env.Result[0].ID
		putPath := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(recID))
		return c.do(ctx, http.MethodPut, putPath, payload, nil)
	}
	postPath := fmt.Sprintf("/zones/%s/dns_records", url.PathEscape(zoneID))
	return c.do(ctx, http.MethodPost, postPath, payload, nil)
}

func (c *Client) DeleteCNAME(ctx context.Context, zoneID, fqdn string) error {
	listPath := fmt.Sprintf("/zones/%s/dns_records?type=CNAME&name=%s", url.PathEscape(zoneID), url.QueryEscape(fqdn))
	var env apiResponse[[]dnsRecord]
	if err := c.do(ctx, http.MethodGet, listPath, nil, &env); err != nil {
		return err
	}
	if !env.Success {
		return formatCFError(400, env.Errors)
	}
	for _, rec := range env.Result {
		delPath := fmt.Sprintf("/zones/%s/dns_records/%s", url.PathEscape(zoneID), url.PathEscape(rec.ID))
		if err := c.do(ctx, http.MethodDelete, delPath, nil, nil); err != nil {
			return err
		}
	}
	return nil
}
