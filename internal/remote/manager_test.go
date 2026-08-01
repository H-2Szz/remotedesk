package remote

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"remotedesk/internal/identity"
	"remotedesk/internal/password"
	"remotedesk/internal/peer"
	"remotedesk/internal/remoteauth"
	"remotedesk/internal/session"
	"remotedesk/internal/signaling"
	"remotedesk/internal/signalingclient"
)

func TestManagersConnectThroughSignalingThenExchangeP2PControl(t *testing.T) {
	registry := session.NewRegistry()
	serverConfig := signaling.DefaultConfig()
	serverConfig.HeartbeatInterval = time.Hour
	signalingServer := signaling.New(registry, slog.New(slog.NewTextHandler(io.Discard, nil)), serverConfig)
	httpServer := httptest.NewServer(signalingServer)
	defer httpServer.Close()
	websocketURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")

	controller := newTestManager(t, websocketURL)
	defer controller.Close()
	target := newTestManager(t, websocketURL)
	defer target.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, err := controller.RequestSession(ctx, target.signaling.DeviceID()); err != nil {
		t.Fatalf("RequestSession() error = %v", err)
	}
	waitForManagerPeerEvent(t, controller, peer.EventDataChannelOpen)
	waitForManagerPeerEvent(t, target, peer.EventDataChannelOpen)

	controllerSession, ok := controller.ActiveSession()
	if !ok {
		t.Fatal("controller session is not active")
	}
	binding, err := remoteauth.Binding(
		controllerSession.ID,
		controller.signaling.DeviceID(),
		target.signaling.DeviceID(),
	)
	if err != nil {
		t.Fatalf("remoteauth.Binding() error = %v", err)
	}
	verifier, err := password.Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("password.Hash() error = %v", err)
	}
	hostAuth, err := remoteauth.NewHost(verifier, binding)
	if err != nil {
		t.Fatalf("remoteauth.NewHost() error = %v", err)
	}
	challengeMessage, err := hostAuth.InitialMessage()
	if err != nil {
		t.Fatalf("InitialMessage() error = %v", err)
	}
	if err := target.SendControl(ctx, challengeMessage); err != nil {
		t.Fatalf("target SendControl(challenge) error = %v", err)
	}
	challengeEvent := waitForManagerPeerEvent(t, controller, peer.EventControlMessage)
	challenge, err := remoteauth.ParseChallengeMessage(challengeEvent.Peer.Data)
	if err != nil {
		t.Fatalf("ParseChallengeMessage() error = %v", err)
	}
	proofMessage, err := remoteauth.BuildProofMessage(challenge, "correct horse battery staple", binding)
	if err != nil {
		t.Fatalf("BuildProofMessage() error = %v", err)
	}
	if err := controller.SendControl(ctx, proofMessage); err != nil {
		t.Fatalf("controller SendControl(proof) error = %v", err)
	}
	proofEvent := waitForManagerPeerEvent(t, target, peer.EventControlMessage)
	authOutcome, err := hostAuth.HandleProofMessage(proofEvent.Peer.Data)
	if err != nil || !authOutcome.Accepted {
		t.Fatalf("HandleProofMessage() = %+v, %v", authOutcome, err)
	}
	if err := target.SendControl(ctx, authOutcome.Response); err != nil {
		t.Fatalf("target SendControl(result) error = %v", err)
	}
	resultEvent := waitForManagerPeerEvent(t, controller, peer.EventControlMessage)
	authResult, err := remoteauth.ParseResultMessage(resultEvent.Peer.Data)
	if err != nil || !authResult.Accepted {
		t.Fatalf("ParseResultMessage() = %+v, %v", authResult, err)
	}

	controlMessage := []byte(`{"type":"input.test","x":100,"y":200}`)
	if err := controller.SendControl(ctx, controlMessage); err != nil {
		t.Fatalf("SendControl() error = %v", err)
	}
	received := waitForManagerPeerEvent(t, target, peer.EventControlMessage)
	if string(received.Peer.Data) != string(controlMessage) {
		t.Fatalf("received control = %s, want %s", received.Peer.Data, controlMessage)
	}

	if err := controller.CloseSession(ctx); err != nil {
		t.Fatalf("CloseSession() error = %v", err)
	}
	waitForManagerEvent(t, controller, EventSessionClosed)
	waitForManagerEvent(t, target, EventSessionClosed)
	if got := registry.Stats().ActiveSessions; got != 0 {
		t.Fatalf("server ActiveSessions = %d, want 0", got)
	}
}

func newTestManager(t *testing.T, websocketURL string) *Manager {
	t.Helper()
	_, privateKey, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair() error = %v", err)
	}
	clientConfig := signalingclient.DefaultConfig()
	clientConfig.URL = websocketURL
	clientConfig.PrivateKey = privateKey
	clientConfig.HeartbeatInterval = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, err := signalingclient.Dial(ctx, clientConfig)
	if err != nil {
		t.Fatalf("signalingclient.Dial() error = %v", err)
	}
	manager, err := NewManager(client, Config{})
	if err != nil {
		client.Close()
		t.Fatalf("NewManager() error = %v", err)
	}
	return manager
}

func waitForManagerPeerEvent(t *testing.T, manager *Manager, kind peer.EventKind) Event {
	t.Helper()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event := <-manager.Events():
			if event.Kind == EventError {
				t.Fatalf("manager error = %v", event.Err)
			}
			if event.Kind == EventServerError {
				t.Fatalf("server error = %+v", event.ServerError)
			}
			if event.Kind == EventPeer && event.Peer.Kind == kind {
				return event
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for peer event %s", kind)
		}
	}
}

func waitForManagerEvent(t *testing.T, manager *Manager, kind EventKind) Event {
	t.Helper()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event := <-manager.Events():
			if event.Kind == EventError {
				t.Fatalf("manager error = %v", event.Err)
			}
			if event.Kind == kind {
				return event
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for manager event %s", kind)
		}
	}
}
