package server

import (
	"encoding/json"
	"net/http"
	"time"

	"remotedesk/internal/session"
)

type Handler struct {
	registry *session.Registry
	version  string
	started  time.Time
}

func NewHandler(registry *session.Registry, version string, signalingHandlers ...http.Handler) http.Handler {
	h := &Handler{
		registry: registry,
		version:  version,
		started:  time.Now().UTC(),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.health)
	mux.HandleFunc("GET /v1/status", h.status)
	if len(signalingHandlers) > 0 && signalingHandlers[0] != nil {
		mux.Handle("GET /v1/ws", signalingHandlers[0])
	}
	return securityHeaders(mux)
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) status(w http.ResponseWriter, _ *http.Request) {
	stats := h.registry.Stats()
	writeJSON(w, http.StatusOK, struct {
		Version        string `json:"version"`
		UptimeSeconds  int64  `json:"uptimeSeconds"`
		OnlineDevices  int    `json:"onlineDevices"`
		ActiveSessions int    `json:"activeSessions"`
	}{
		Version:        h.version,
		UptimeSeconds:  max(0, int64(time.Since(h.started).Seconds())),
		OnlineDevices:  stats.OnlineDevices,
		ActiveSessions: stats.ActiveSessions,
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
