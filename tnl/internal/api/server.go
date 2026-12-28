package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/alyoxx/tnl/internal/tunnel"
	"github.com/alyoxx/tnl/web"
)

type Server struct {
	svc *tunnel.Service
	mux *http.ServeMux
}

func NewServer(svc *tunnel.Service) *Server {
	s := &Server{
		svc: svc,
		mux: http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.HandleFunc("GET /api/status", s.handleStatus)
	s.mux.HandleFunc("POST /api/setup/verify", s.handleSetupVerify)
	s.mux.HandleFunc("POST /api/setup/tunnels", s.handleSetupTunnels)
	s.mux.HandleFunc("POST /api/setup/complete", s.handleSetupComplete)
	s.mux.HandleFunc("POST /api/setup/reset", s.handleSetupReset)
	s.mux.HandleFunc("GET /api/routes", s.handleListRoutes)
	s.mux.HandleFunc("POST /api/routes", s.handleCreateRoute)
	s.mux.HandleFunc("DELETE /api/routes/{sub}", s.handleDeleteRoute)
	s.mux.HandleFunc("POST /api/kill", s.handleKill)
	s.mux.HandleFunc("POST /api/cloudflared/restart", s.handleRestartCloudflared)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(web.IndexHTML)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.Status())
}

func (s *Server) handleSetupVerify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIToken string `json:"api_token"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.svc.VerifyToken(r.Context(), body.APIToken)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSetupTunnels(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIToken  string `json:"api_token"`
		AccountID string `json:"account_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tunnels, err := s.svc.ListTunnelsForAccount(r.Context(), body.APIToken, body.AccountID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tunnels": tunnels})
}

func (s *Server) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	var body tunnel.CompleteSetupInput
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	status, err := s.svc.CompleteSetup(r.Context(), body, true)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleSetupReset(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.ResetSetup(r.Context()); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.Status())
}

func (s *Server) handleListRoutes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"routes": s.svc.ListRoutes(),
	})
}

func (s *Server) handleCreateRoute(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Sub        string `json:"sub"`
		Target     string `json:"target"`
		TTLMinutes int    `json:"ttl_minutes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	route, err := s.svc.Expose(r.Context(), body.Sub, body.Target, body.TTLMinutes)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, route)
}

func (s *Server) handleDeleteRoute(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimSpace(r.PathValue("sub"))
	if err := s.svc.Delete(r.Context(), sub); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": sub})
}

func (s *Server) handleKill(w http.ResponseWriter, r *http.Request) {
	count, err := s.svc.KillAll(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"killed": count,
	})
}

func (s *Server) handleRestartCloudflared(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.RestartCloudflared(r.Context()); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.Status())
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
