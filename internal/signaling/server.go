package signaling

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remotedesk/internal/identity"
	"remotedesk/internal/protocol"
	"remotedesk/internal/session"
)

const maxSignalDataBytes = 48 << 10

type Config struct {
	HandshakeTimeout  time.Duration
	WriteTimeout      time.Duration
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	MaxMessageBytes   int64
	SendQueueSize     int
	ICEProvider       func(deviceID string) []protocol.ICEServer
}

func DefaultConfig() Config {
	return Config{
		HandshakeTimeout:  10 * time.Second,
		WriteTimeout:      10 * time.Second,
		HeartbeatInterval: 25 * time.Second,
		HeartbeatTimeout:  10 * time.Second,
		MaxMessageBytes:   64 << 10,
		SendQueueSize:     32,
	}
}

type Server struct {
	registry *session.Registry
	logger   *slog.Logger
	config   Config

	mu      sync.RWMutex
	clients map[string]*client
}

type client struct {
	deviceID      string
	publicKey     ed25519.PublicKey
	publicKeyText string
	conn          *websocket.Conn
	sendQueue     chan protocol.Envelope
	lastSequence  map[string]uint64
	ctx           context.Context
	cancel        context.CancelFunc
	stopOnce      sync.Once
}

func New(registry *session.Registry, logger *slog.Logger, config Config) *Server {
	defaults := DefaultConfig()
	if config.HandshakeTimeout <= 0 {
		config.HandshakeTimeout = defaults.HandshakeTimeout
	}
	if config.WriteTimeout <= 0 {
		config.WriteTimeout = defaults.WriteTimeout
	}
	if config.HeartbeatInterval <= 0 {
		config.HeartbeatInterval = defaults.HeartbeatInterval
	}
	if config.HeartbeatTimeout <= 0 {
		config.HeartbeatTimeout = defaults.HeartbeatTimeout
	}
	if config.MaxMessageBytes <= 0 {
		config.MaxMessageBytes = defaults.MaxMessageBytes
	}
	if config.SendQueueSize <= 0 {
		config.SendQueueSize = defaults.SendQueueSize
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		registry: registry,
		logger:   logger,
		config:   config,
		clients:  make(map[string]*client),
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:    []string{protocol.Subprotocol},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(s.config.MaxMessageBytes)

	if conn.Subprotocol() != protocol.Subprotocol {
		_ = conn.Close(websocket.StatusPolicyViolation, "subprotocol required")
		return
	}

	registeredClient, err := s.authenticate(conn)
	if err != nil {
		return
	}
	if err := s.registerClient(registeredClient); err != nil {
		s.writeHandshakeError(conn, "device_online", "device is already connected")
		return
	}
	defer s.unregisterClient(registeredClient)
	defer registeredClient.stop()

	go s.writeLoop(registeredClient)
	go s.heartbeatLoop(registeredClient)

	registered, _ := protocol.NewEnvelope(protocol.TypeRegistered, "", "", protocol.RegisteredPayload{
		DeviceID:   registeredClient.deviceID,
		Role:       string(session.RoleIdle),
		ICEServers: s.iceServers(registeredClient.deviceID),
	})
	if !registeredClient.enqueue(registered) {
		return
	}

	s.readLoop(registeredClient)
}

func (s *Server) iceServers(deviceID string) []protocol.ICEServer {
	if s.config.ICEProvider == nil {
		return nil
	}
	servers := s.config.ICEProvider(deviceID)
	if len(servers) > 8 {
		servers = servers[:8]
	}
	return servers
}

func (s *Server) authenticate(conn *websocket.Conn) (*client, error) {
	challenge, err := randomToken(32)
	if err != nil {
		s.writeHandshakeError(conn, "server_error", "could not create challenge")
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), s.config.HandshakeTimeout)
	defer cancel()

	challengeMessage, _ := protocol.NewEnvelope(protocol.TypeChallenge, "", "", protocol.ChallengePayload{
		ProtocolVersion: protocol.Version,
		Nonce:           challenge,
		ExpiresAt:       time.Now().Add(s.config.HandshakeTimeout).Unix(),
	})
	if err := wsjson.Write(ctx, conn, challengeMessage); err != nil {
		return nil, err
	}

	var envelope protocol.Envelope
	if err := wsjson.Read(ctx, conn, &envelope); err != nil {
		return nil, err
	}
	if envelope.Type != protocol.TypeRegister {
		s.writeHandshakeError(conn, "registration_required", "first message must be register")
		return nil, errors.New("first message was not registration")
	}

	var registration protocol.RegisterPayload
	if err := decodePayload(envelope.Payload, &registration); err != nil {
		s.writeHandshakeError(conn, "invalid_registration", "invalid registration payload")
		return nil, err
	}
	if registration.Challenge != challenge {
		s.writeHandshakeError(conn, "invalid_challenge", "registration challenge mismatch")
		return nil, errors.New("registration challenge mismatch")
	}
	deviceID, err := identity.NormalizeDeviceID(registration.DeviceID)
	if err != nil {
		s.writeHandshakeError(conn, "invalid_identity", "invalid device identity")
		return nil, err
	}
	publicKey, err := identity.VerifyRegistration(
		deviceID,
		registration.PublicKey,
		challenge,
		registration.Signature,
	)
	if err != nil {
		s.writeHandshakeError(conn, "invalid_identity", "invalid device identity")
		return nil, err
	}
	publicKeyText, err := identity.EncodePublicKey(publicKey)
	if err != nil {
		s.writeHandshakeError(conn, "invalid_identity", "invalid device identity")
		return nil, err
	}

	clientContext, clientCancel := context.WithCancel(context.Background())
	return &client{
		deviceID:      deviceID,
		publicKey:     publicKey,
		publicKeyText: publicKeyText,
		conn:          conn,
		sendQueue:     make(chan protocol.Envelope, s.config.SendQueueSize),
		lastSequence:  make(map[string]uint64),
		ctx:           clientContext,
		cancel:        clientCancel,
	}, nil
}

func (s *Server) registerClient(value *client) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.clients[value.deviceID]; exists {
		return session.ErrDeviceAlreadyOnline
	}
	if err := s.registry.RegisterDevice(value.deviceID); err != nil {
		return err
	}
	s.clients[value.deviceID] = value
	s.logger.Debug("signaling client connected", "onlineDevices", len(s.clients))
	return nil
}

func (s *Server) unregisterClient(value *client) {
	s.mu.Lock()
	current, exists := s.clients[value.deviceID]
	if !exists || current != value {
		s.mu.Unlock()
		return
	}
	delete(s.clients, value.deviceID)
	ended, hadSession, _ := s.registry.RemoveDevice(value.deviceID)
	var peer *client
	if hadSession {
		peerID := ended.ControllerID
		if peerID == value.deviceID {
			peerID = ended.TargetID
		}
		peer = s.clients[peerID]
	}
	onlineCount := len(s.clients)
	s.mu.Unlock()

	if peer != nil {
		closed, _ := protocol.NewEnvelope(protocol.TypeSessionClosed, "", ended.ID, protocol.SessionClosedPayload{
			Reason: "peer_disconnected",
		})
		peer.enqueue(closed)
	}
	s.logger.Debug("signaling client disconnected", "onlineDevices", onlineCount)
}

func (s *Server) readLoop(value *client) {
	for {
		var envelope protocol.Envelope
		if err := wsjson.Read(value.ctx, value.conn, &envelope); err != nil {
			return
		}
		_ = s.registry.TouchDevice(value.deviceID)

		switch envelope.Type {
		case protocol.TypePing:
			pong, _ := protocol.NewEnvelope(protocol.TypePong, envelope.RequestID, "", protocol.PongPayload{
				ServerTime: time.Now().Unix(),
			})
			value.enqueue(pong)
		case protocol.TypeSessionRequest:
			s.handleSessionRequest(value, envelope)
		case protocol.TypeSignal:
			s.handleSignal(value, envelope)
		case protocol.TypeSessionClose:
			s.handleSessionClose(value, envelope)
		default:
			s.sendError(value, envelope.RequestID, "unsupported_message", "unsupported message type")
		}
	}
}

func (s *Server) writeLoop(value *client) {
	for {
		select {
		case <-value.ctx.Done():
			return
		case message := <-value.sendQueue:
			ctx, cancel := context.WithTimeout(context.Background(), s.config.WriteTimeout)
			err := wsjson.Write(ctx, value.conn, message)
			cancel()
			if err != nil {
				value.stop()
				return
			}
		}
	}
}

func (s *Server) heartbeatLoop(value *client) {
	ticker := time.NewTicker(s.config.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-value.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), s.config.HeartbeatTimeout)
			err := value.conn.Ping(ctx)
			cancel()
			if err != nil {
				value.stop()
				return
			}
			_ = s.registry.TouchDevice(value.deviceID)
		}
	}
}

func (s *Server) handleSessionRequest(controller *client, envelope protocol.Envelope) {
	var request protocol.SessionRequestPayload
	if err := decodePayload(envelope.Payload, &request); err != nil {
		s.sendError(controller, envelope.RequestID, "invalid_request", "invalid session request")
		return
	}
	targetID, err := identity.NormalizeDeviceID(request.TargetID)
	if err != nil {
		s.sendError(controller, envelope.RequestID, "invalid_target", "invalid target device id")
		return
	}

	s.mu.Lock()
	target := s.clients[targetID]
	if target == nil {
		s.mu.Unlock()
		s.sendError(controller, envelope.RequestID, "target_offline", "target device is offline")
		return
	}
	opened, err := s.registry.OpenSession(controller.deviceID, targetID)
	if err != nil {
		s.mu.Unlock()
		s.sendSessionOpenError(controller, envelope.RequestID, err)
		return
	}
	controllerPeerKey := target.publicKeyText
	targetPeerKey := controller.publicKeyText
	s.mu.Unlock()

	controllerMessage, _ := protocol.NewEnvelope(protocol.TypeSessionStarted, envelope.RequestID, opened.ID, protocol.SessionStartedPayload{
		PeerID:        target.deviceID,
		PeerPublicKey: controllerPeerKey,
		Role:          string(session.RoleControlling),
	})
	targetMessage, _ := protocol.NewEnvelope(protocol.TypeSessionStarted, "", opened.ID, protocol.SessionStartedPayload{
		PeerID:        controller.deviceID,
		PeerPublicKey: targetPeerKey,
		Role:          string(session.RoleControlled),
	})
	controllerOK := controller.enqueue(controllerMessage)
	targetOK := target.enqueue(targetMessage)
	if !controllerOK || !targetOK {
		s.endSessionInternal(opened.ID, "signaling_failed")
	}
}

func (s *Server) handleSignal(sender *client, envelope protocol.Envelope) {
	if envelope.SessionID == "" {
		s.sendError(sender, envelope.RequestID, "invalid_session", "session id is required")
		return
	}
	var signal protocol.SignalPayload
	if err := decodePayload(envelope.Payload, &signal); err != nil {
		s.sendError(sender, envelope.RequestID, "invalid_signal", "invalid signaling payload")
		return
	}
	if signal.From != "" {
		s.sendError(sender, envelope.RequestID, "invalid_signal", "clients cannot set signal sender")
		return
	}
	if signal.Kind != protocol.SignalOffer && signal.Kind != protocol.SignalAnswer && signal.Kind != protocol.SignalICE {
		s.sendError(sender, envelope.RequestID, "invalid_signal", "unsupported signal kind")
		return
	}
	if signal.Sequence == 0 || len(signal.Data) == 0 || len(signal.Data) > maxSignalDataBytes {
		s.sendError(sender, envelope.RequestID, "invalid_signal", "invalid signal sequence or data")
		return
	}
	if last := sender.lastSequence[envelope.SessionID]; signal.Sequence <= last {
		s.sendError(sender, envelope.RequestID, "signal_replay", "signal sequence must increase")
		return
	}
	if err := identity.VerifySignal(sender.publicKey, envelope.SessionID, signal.Kind, signal.Sequence, signal.Data, signal.Signature); err != nil {
		s.sendError(sender, envelope.RequestID, "invalid_signature", "invalid signal signature")
		return
	}

	s.mu.RLock()
	active, exists := s.registry.Session(envelope.SessionID)
	if !exists || (active.ControllerID != sender.deviceID && active.TargetID != sender.deviceID) {
		s.mu.RUnlock()
		s.sendError(sender, envelope.RequestID, "invalid_session", "session is not active")
		return
	}
	peerID := active.ControllerID
	if peerID == sender.deviceID {
		peerID = active.TargetID
	}
	peer := s.clients[peerID]
	s.mu.RUnlock()
	if peer == nil {
		s.endSessionInternal(active.ID, "peer_disconnected")
		s.sendError(sender, envelope.RequestID, "peer_offline", "peer is offline")
		return
	}

	sender.lastSequence[envelope.SessionID] = signal.Sequence
	signal.From = sender.deviceID
	forwarded, _ := protocol.NewEnvelope(protocol.TypeSignal, envelope.RequestID, envelope.SessionID, signal)
	if !peer.enqueue(forwarded) {
		s.endSessionInternal(active.ID, "signaling_failed")
		s.sendError(sender, envelope.RequestID, "peer_offline", "peer is unavailable")
	}
}

func (s *Server) handleSessionClose(sender *client, envelope protocol.Envelope) {
	if envelope.SessionID == "" {
		s.sendError(sender, envelope.RequestID, "invalid_session", "session id is required")
		return
	}

	s.mu.Lock()
	active, exists := s.registry.Session(envelope.SessionID)
	if !exists || (active.ControllerID != sender.deviceID && active.TargetID != sender.deviceID) {
		s.mu.Unlock()
		s.sendError(sender, envelope.RequestID, "invalid_session", "session is not active")
		return
	}
	ended, err := s.registry.EndSession(envelope.SessionID)
	if err != nil {
		s.mu.Unlock()
		s.sendError(sender, envelope.RequestID, "invalid_session", "session is not active")
		return
	}
	controller := s.clients[ended.ControllerID]
	target := s.clients[ended.TargetID]
	s.mu.Unlock()

	s.sendClosedToParticipants(controller, target, sender, envelope.RequestID, ended.ID, "user_closed")
}

func (s *Server) endSessionInternal(sessionID, reason string) {
	s.mu.Lock()
	ended, err := s.registry.EndSession(sessionID)
	if err != nil {
		s.mu.Unlock()
		return
	}
	controller := s.clients[ended.ControllerID]
	target := s.clients[ended.TargetID]
	s.mu.Unlock()

	s.sendClosedToParticipants(controller, target, nil, "", ended.ID, reason)
}

func (s *Server) sendClosedToParticipants(controller, target, requester *client, requestID, sessionID, reason string) {
	for _, participant := range []*client{controller, target} {
		if participant == nil {
			continue
		}
		participantRequestID := ""
		if participant == requester {
			participantRequestID = requestID
		}
		closed, _ := protocol.NewEnvelope(protocol.TypeSessionClosed, participantRequestID, sessionID, protocol.SessionClosedPayload{
			Reason: reason,
		})
		participant.enqueue(closed)
	}
}

func (s *Server) sendSessionOpenError(value *client, requestID string, err error) {
	switch {
	case errors.Is(err, session.ErrDeviceOffline):
		s.sendError(value, requestID, "target_offline", "target device is offline")
	case errors.Is(err, session.ErrControllerBusy), errors.Is(err, session.ErrTargetBusy):
		s.sendError(value, requestID, "device_busy", "controller or target is busy")
	case errors.Is(err, session.ErrSameDevice):
		s.sendError(value, requestID, "same_device", "cannot control the same device")
	default:
		s.sendError(value, requestID, "server_error", "could not create session")
	}
}

func (s *Server) sendError(value *client, requestID, code, message string) {
	envelope, _ := protocol.NewEnvelope(protocol.TypeError, requestID, "", protocol.ErrorPayload{
		Code:    code,
		Message: message,
	})
	value.enqueue(envelope)
}

func (s *Server) writeHandshakeError(conn *websocket.Conn, code, message string) {
	ctx, cancel := context.WithTimeout(context.Background(), s.config.WriteTimeout)
	defer cancel()
	envelope, _ := protocol.NewEnvelope(protocol.TypeError, "", "", protocol.ErrorPayload{
		Code:    code,
		Message: message,
	})
	_ = wsjson.Write(ctx, conn, envelope)
	_ = conn.Close(websocket.StatusPolicyViolation, code)
}

func (value *client) enqueue(message protocol.Envelope) bool {
	select {
	case <-value.ctx.Done():
		return false
	case value.sendQueue <- message:
		return true
	default:
		value.stop()
		return false
	}
}

func (value *client) stop() {
	value.stopOnce.Do(func() {
		value.cancel()
		value.conn.CloseNow()
	})
}

func decodePayload(raw json.RawMessage, destination any) error {
	if len(raw) == 0 {
		return errors.New("payload is required")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("payload contains multiple values")
		}
		return err
	}
	return nil
}

func randomToken(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}
