package signalingclient

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"remotedesk/internal/identity"
	"remotedesk/internal/protocol"
	"remotedesk/internal/session"
	"remotedesk/internal/signaling"
)

func TestTwoClientsCreateSessionExchangeSignedSignalAndClose(t *testing.T) {
	registry := session.NewRegistry()
	serverConfig := signaling.DefaultConfig()
	serverConfig.HeartbeatInterval = time.Hour
	serverConfig.ICEProvider = func(deviceID string) []protocol.ICEServer {
		return []protocol.ICEServer{{
			URLs:       []string{"turn:127.0.0.1:3478?transport=udp"},
			Username:   "expiry:" + deviceID,
			Credential: "ephemeral-test-credential",
		}}
	}
	signalingServer := signaling.New(registry, slog.New(slog.NewTextHandler(io.Discard, nil)), serverConfig)
	httpServer := httptest.NewServer(signalingServer)
	defer httpServer.Close()
	websocketURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")

	controller := dialTestClient(t, websocketURL)
	defer controller.Close()
	controllerICE := controller.ICEServers()
	if len(controllerICE) != 1 || controllerICE[0].Username != "expiry:"+controller.DeviceID() {
		t.Fatalf("controller ICE configuration = %+v", controllerICE)
	}
	target := dialTestClient(t, websocketURL)
	defer target.Close()

	requestContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	requestID, err := controller.RequestSession(requestContext, target.DeviceID())
	if err != nil {
		t.Fatalf("RequestSession() error = %v", err)
	}
	controllerStarted := waitForMessage(t, controller, protocol.TypeSessionStarted)
	targetStarted := waitForMessage(t, target, protocol.TypeSessionStarted)
	if controllerStarted.RequestID != requestID || controllerStarted.SessionID != targetStarted.SessionID {
		t.Fatalf("started messages = %+v / %+v", controllerStarted, targetStarted)
	}
	controllerSession, ok := controller.Session(controllerStarted.SessionID)
	if !ok || controllerSession.PeerID != target.DeviceID() || controllerSession.Role != session.RoleControlling {
		t.Fatalf("controller session = %+v, active=%v", controllerSession, ok)
	}
	targetSession, ok := target.Session(targetStarted.SessionID)
	if !ok || targetSession.PeerID != controller.DeviceID() || targetSession.Role != session.RoleControlled {
		t.Fatalf("target session = %+v, active=%v", targetSession, ok)
	}

	signalData := json.RawMessage(`{"sdp":"signed-offer"}`)
	if _, err := controller.SendSignal(requestContext, controllerStarted.SessionID, protocol.SignalOffer, signalData); err != nil {
		t.Fatalf("SendSignal() error = %v", err)
	}
	forwarded := waitForMessage(t, target, protocol.TypeSignal)
	var forwardedPayload protocol.SignalPayload
	if err := json.Unmarshal(forwarded.Payload, &forwardedPayload); err != nil {
		t.Fatalf("Unmarshal(signal) error = %v", err)
	}
	if forwardedPayload.From != controller.DeviceID() || string(forwardedPayload.Data) != string(signalData) {
		t.Fatalf("forwarded signal = %+v", forwardedPayload)
	}

	if _, err := controller.CloseSession(requestContext, controllerStarted.SessionID); err != nil {
		t.Fatalf("CloseSession() error = %v", err)
	}
	waitForMessage(t, controller, protocol.TypeSessionClosed)
	waitForMessage(t, target, protocol.TypeSessionClosed)
	if _, ok := controller.Session(controllerStarted.SessionID); ok {
		t.Fatal("controller session remains active after close")
	}
	if got := registry.Stats().ActiveSessions; got != 0 {
		t.Fatalf("server ActiveSessions = %d, want 0", got)
	}
}

func dialTestClient(t *testing.T, websocketURL string) *Client {
	t.Helper()
	_, privateKey, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair() error = %v", err)
	}
	config := DefaultConfig()
	config.URL = websocketURL
	config.PrivateKey = privateKey
	config.HeartbeatInterval = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := Dial(ctx, config)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	return client
}

func waitForMessage(t *testing.T, client *Client, messageType string) protocol.Envelope {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case event := <-client.Events():
			if event.Err != nil {
				t.Fatalf("signaling event error = %v", event.Err)
			}
			if event.Message.Type == messageType {
				return event.Message
			}
		case <-client.Done():
			t.Fatal("signaling client stopped before expected message")
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", messageType)
		}
	}
}
