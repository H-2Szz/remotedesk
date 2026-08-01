package signaling

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remotedesk/internal/identity"
	"remotedesk/internal/protocol"
	"remotedesk/internal/session"
)

type testPeer struct {
	conn       *websocket.Conn
	deviceID   string
	publicKey  ed25519.PublicKey
	privateKey ed25519.PrivateKey
}

func TestAuthenticatedSessionLifecycleAndSignedSignalForwarding(t *testing.T) {
	registry := session.NewRegistry()
	config := DefaultConfig()
	config.HeartbeatInterval = time.Hour
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	signalingServer := New(registry, logger, config)
	httpServer := httptest.NewServer(signalingServer)
	defer httpServer.Close()
	websocketURL := "ws" + strings.TrimPrefix(httpServer.URL, "http")

	controller := connectTestPeer(t, websocketURL)
	defer controller.conn.CloseNow()
	target := connectTestPeer(t, websocketURL)
	defer target.conn.CloseNow()
	secondController := connectTestPeer(t, websocketURL)
	defer secondController.conn.CloseNow()

	formattedTarget, err := identity.FormatDeviceID(target.deviceID)
	if err != nil {
		t.Fatalf("FormatDeviceID() error = %v", err)
	}
	writeMessage(t, controller.conn, protocol.TypeSessionRequest, "open-1", "", protocol.SessionRequestPayload{
		TargetID: formattedTarget,
	})
	controllerStarted := readMessage(t, controller.conn)
	targetStarted := readMessage(t, target.conn)
	if controllerStarted.Type != protocol.TypeSessionStarted || targetStarted.Type != protocol.TypeSessionStarted {
		t.Fatalf("session messages = %q/%q, want session.started/session.started", controllerStarted.Type, targetStarted.Type)
	}
	if controllerStarted.SessionID == "" || targetStarted.SessionID != controllerStarted.SessionID {
		t.Fatalf("session IDs = %q/%q", controllerStarted.SessionID, targetStarted.SessionID)
	}
	var controllerStartPayload protocol.SessionStartedPayload
	decodeMessagePayload(t, controllerStarted, &controllerStartPayload)
	if controllerStartPayload.PeerID != target.deviceID || controllerStartPayload.Role != string(session.RoleControlling) {
		t.Fatalf("controller start payload = %+v", controllerStartPayload)
	}
	derivedPeerID := mustDeviceIDFromEncodedKey(t, controllerStartPayload.PeerPublicKey)
	if derivedPeerID != target.deviceID {
		t.Fatalf("peer key derives ID %q, want %q", derivedPeerID, target.deviceID)
	}

	writeMessage(t, secondController.conn, protocol.TypeSessionRequest, "open-busy", "", protocol.SessionRequestPayload{
		TargetID: target.deviceID,
	})
	busyMessage := readMessage(t, secondController.conn)
	assertErrorCode(t, busyMessage, "device_busy")

	signalData := json.RawMessage(`{"type":"offer","sdp":"test-sdp"}`)
	signature, err := identity.SignSignal(controller.privateKey, controllerStarted.SessionID, protocol.SignalOffer, 1, signalData)
	if err != nil {
		t.Fatalf("SignSignal() error = %v", err)
	}
	signalPayload := protocol.SignalPayload{
		Kind:      protocol.SignalOffer,
		Sequence:  1,
		Data:      signalData,
		Signature: signature,
	}
	writeMessage(t, controller.conn, protocol.TypeSignal, "signal-1", controllerStarted.SessionID, signalPayload)
	forwarded := readMessage(t, target.conn)
	if forwarded.Type != protocol.TypeSignal || forwarded.SessionID != controllerStarted.SessionID {
		t.Fatalf("forwarded message = %+v", forwarded)
	}
	var forwardedSignal protocol.SignalPayload
	decodeMessagePayload(t, forwarded, &forwardedSignal)
	if forwardedSignal.From != controller.deviceID {
		t.Fatalf("signal From = %q, want %q", forwardedSignal.From, controller.deviceID)
	}
	if err := identity.VerifySignal(controller.publicKey, forwarded.SessionID, forwardedSignal.Kind, forwardedSignal.Sequence, forwardedSignal.Data, forwardedSignal.Signature); err != nil {
		t.Fatalf("forwarded signal signature error = %v", err)
	}

	writeMessage(t, controller.conn, protocol.TypeSignal, "signal-replay", controllerStarted.SessionID, signalPayload)
	replayError := readMessage(t, controller.conn)
	assertErrorCode(t, replayError, "signal_replay")

	writeMessage(t, controller.conn, protocol.TypeSessionClose, "close-1", controllerStarted.SessionID, protocol.SessionClosePayload{})
	controllerClosed := readMessage(t, controller.conn)
	targetClosed := readMessage(t, target.conn)
	if controllerClosed.Type != protocol.TypeSessionClosed || targetClosed.Type != protocol.TypeSessionClosed {
		t.Fatalf("close messages = %q/%q", controllerClosed.Type, targetClosed.Type)
	}

	writeMessage(t, secondController.conn, protocol.TypeSessionRequest, "open-2", "", protocol.SessionRequestPayload{
		TargetID: target.deviceID,
	})
	secondStarted := readMessage(t, secondController.conn)
	targetStartedAgain := readMessage(t, target.conn)
	if secondStarted.Type != protocol.TypeSessionStarted || targetStartedAgain.Type != protocol.TypeSessionStarted {
		t.Fatalf("reopened messages = %q/%q", secondStarted.Type, targetStartedAgain.Type)
	}
}

func TestRegistrationRejectsForgedProof(t *testing.T) {
	registry := session.NewRegistry()
	config := DefaultConfig()
	config.HeartbeatInterval = time.Hour
	server := New(registry, slog.New(slog.NewTextHandler(io.Discard, nil)), config)
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(httpServer.URL, "http"), &websocket.DialOptions{
		Subprotocols: []string{protocol.Subprotocol},
	})
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer conn.CloseNow()

	challengeMessage := readMessage(t, conn)
	var challenge protocol.ChallengePayload
	decodeMessagePayload(t, challengeMessage, &challenge)
	publicKey, privateKey, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair() error = %v", err)
	}
	deviceID, _ := identity.DeviceID(publicKey)
	publicKeyText, _ := identity.EncodePublicKey(publicKey)
	forgedSignature, err := identity.SignRegistration(privateKey, "not-the-server-challenge", deviceID)
	if err != nil {
		t.Fatalf("SignRegistration() error = %v", err)
	}
	writeMessage(t, conn, protocol.TypeRegister, "", "", protocol.RegisterPayload{
		DeviceID:  deviceID,
		PublicKey: publicKeyText,
		Challenge: challenge.Nonce,
		Signature: forgedSignature,
	})
	response := readMessage(t, conn)
	assertErrorCode(t, response, "invalid_identity")
	if got := registry.Stats().OnlineDevices; got != 0 {
		t.Fatalf("OnlineDevices = %d, want 0", got)
	}
}

func connectTestPeer(t *testing.T, websocketURL string) *testPeer {
	t.Helper()
	publicKey, privateKey, err := identity.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair() error = %v", err)
	}
	deviceID, err := identity.DeviceID(publicKey)
	if err != nil {
		t.Fatalf("DeviceID() error = %v", err)
	}
	publicKeyText, err := identity.EncodePublicKey(publicKey)
	if err != nil {
		t.Fatalf("EncodePublicKey() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, websocketURL, &websocket.DialOptions{
		Subprotocols: []string{protocol.Subprotocol},
	})
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}

	challengeMessage := readMessage(t, conn)
	if challengeMessage.Type != protocol.TypeChallenge {
		conn.CloseNow()
		t.Fatalf("first message type = %q, want challenge", challengeMessage.Type)
	}
	var challenge protocol.ChallengePayload
	decodeMessagePayload(t, challengeMessage, &challenge)
	signature, err := identity.SignRegistration(privateKey, challenge.Nonce, deviceID)
	if err != nil {
		conn.CloseNow()
		t.Fatalf("SignRegistration() error = %v", err)
	}
	writeMessage(t, conn, protocol.TypeRegister, "register", "", protocol.RegisterPayload{
		DeviceID:      deviceID,
		PublicKey:     publicKeyText,
		Challenge:     challenge.Nonce,
		Signature:     signature,
		ClientVersion: "test",
	})
	registered := readMessage(t, conn)
	if registered.Type != protocol.TypeRegistered {
		conn.CloseNow()
		t.Fatalf("registration response type = %q, want registered", registered.Type)
	}

	return &testPeer{
		conn:       conn,
		deviceID:   deviceID,
		publicKey:  publicKey,
		privateKey: privateKey,
	}
}

func writeMessage(t *testing.T, conn *websocket.Conn, messageType, requestID, sessionID string, payload any) {
	t.Helper()
	envelope, err := protocol.NewEnvelope(messageType, requestID, sessionID, payload)
	if err != nil {
		t.Fatalf("NewEnvelope() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, conn, envelope); err != nil {
		t.Fatalf("wsjson.Write() error = %v", err)
	}
}

func readMessage(t *testing.T, conn *websocket.Conn) protocol.Envelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var envelope protocol.Envelope
	if err := wsjson.Read(ctx, conn, &envelope); err != nil {
		t.Fatalf("wsjson.Read() error = %v", err)
	}
	return envelope
}

func decodeMessagePayload(t *testing.T, envelope protocol.Envelope, destination any) {
	t.Helper()
	if err := json.Unmarshal(envelope.Payload, destination); err != nil {
		t.Fatalf("json.Unmarshal(%s payload) error = %v", envelope.Type, err)
	}
}

func assertErrorCode(t *testing.T, envelope protocol.Envelope, expected string) {
	t.Helper()
	if envelope.Type != protocol.TypeError {
		t.Fatalf("message type = %q, want error", envelope.Type)
	}
	var payload protocol.ErrorPayload
	decodeMessagePayload(t, envelope, &payload)
	if payload.Code != expected {
		t.Fatalf("error code = %q, want %q", payload.Code, expected)
	}
}

func mustDeviceIDFromEncodedKey(t *testing.T, encoded string) string {
	t.Helper()
	publicKey, err := identity.DecodePublicKey(encoded)
	if err != nil {
		t.Fatalf("DecodePublicKey() error = %v", err)
	}
	deviceID, err := identity.DeviceID(publicKey)
	if err != nil {
		t.Fatalf("DeviceID() error = %v", err)
	}
	return deviceID
}
