package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"remotedesk/internal/session"
)

func TestHealth(t *testing.T) {
	h := NewHandler(session.NewRegistry(), "test")
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	if got := res.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

func TestStatusReturnsCountsButNoDeviceIDs(t *testing.T) {
	r := session.NewRegistry()
	if err := r.RegisterDevice("private-device-id"); err != nil {
		t.Fatalf("RegisterDevice() error = %v", err)
	}
	h := NewHandler(r, "0.1.0-test")
	req := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusOK)
	}
	var body struct {
		Version        string `json:"version"`
		OnlineDevices  int    `json:"onlineDevices"`
		ActiveSessions int    `json:"activeSessions"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if body.Version != "0.1.0-test" || body.OnlineDevices != 1 || body.ActiveSessions != 0 {
		t.Fatalf("status body = %+v", body)
	}
	if got := res.Body.String(); got != "" {
		t.Fatalf("response has unread trailing data: %q", got)
	}
}
