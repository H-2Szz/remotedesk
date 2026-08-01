package signalingclient

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remotedesk/internal/identity"
	"remotedesk/internal/protocol"
	"remotedesk/internal/session"
)

type Config struct {
	URL               string
	ClientVersion     string
	PrivateKey        ed25519.PrivateKey
	HandshakeTimeout  time.Duration
	WriteTimeout      time.Duration
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	MaxMessageBytes   int64
	SendQueueSize     int
	EventQueueSize    int
}

func DefaultConfig() Config {
	return Config{
		ClientVersion:     "0.1.0-dev",
		HandshakeTimeout:  10 * time.Second,
		WriteTimeout:      10 * time.Second,
		HeartbeatInterval: 20 * time.Second,
		HeartbeatTimeout:  10 * time.Second,
		MaxMessageBytes:   64 << 10,
		SendQueueSize:     32,
		EventQueueSize:    64,
	}
}

type Event struct {
	Message protocol.Envelope
	Err     error
}

type SessionInfo struct {
	ID            string
	PeerID        string
	PeerPublicKey ed25519.PublicKey
	Role          session.Role
}

type peerState struct {
	info         SessionInfo
	lastSequence uint64
}

type Client struct {
	deviceID   string
	publicKey  ed25519.PublicKey
	privateKey ed25519.PrivateKey
	conn       *websocket.Conn
	config     Config
	iceServers []protocol.ICEServer

	ctx       context.Context
	cancel    context.CancelFunc
	stopOnce  sync.Once
	done      chan struct{}
	sendQueue chan protocol.Envelope
	events    chan Event

	stateMu           sync.RWMutex
	sessions          map[string]*peerState
	pendingTargets    map[string]string
	outboundSequences map[string]uint64
}

func Dial(ctx context.Context, config Config) (*Client, error) {
	config = withDefaults(config)
	if err := validateConfig(config); err != nil {
		return nil, err
	}
	publicKey, ok := config.PrivateKey.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("private key is not Ed25519")
	}
	deviceID, err := identity.DeviceID(publicKey)
	if err != nil {
		return nil, err
	}

	handshakeContext, cancel := context.WithTimeout(ctx, config.HandshakeTimeout)
	defer cancel()
	conn, _, err := websocket.Dial(handshakeContext, config.URL, &websocket.DialOptions{
		Subprotocols:    []string{protocol.Subprotocol},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(config.MaxMessageBytes)
	if conn.Subprotocol() != protocol.Subprotocol {
		conn.CloseNow()
		return nil, errors.New("server did not negotiate RemoteDesk signaling protocol")
	}

	registered, err := performHandshake(handshakeContext, conn, config, deviceID, publicKey)
	if err != nil {
		conn.CloseNow()
		return nil, err
	}

	clientContext, clientCancel := context.WithCancel(context.Background())
	client := &Client{
		deviceID:          deviceID,
		publicKey:         publicKey,
		privateKey:        append(ed25519.PrivateKey(nil), config.PrivateKey...),
		conn:              conn,
		config:            config,
		iceServers:        cloneICEServers(registered.ICEServers),
		ctx:               clientContext,
		cancel:            clientCancel,
		done:              make(chan struct{}),
		sendQueue:         make(chan protocol.Envelope, config.SendQueueSize),
		events:            make(chan Event, config.EventQueueSize),
		sessions:          make(map[string]*peerState),
		pendingTargets:    make(map[string]string),
		outboundSequences: make(map[string]uint64),
	}
	go client.writeLoop()
	go client.readLoop()
	go client.heartbeatLoop()
	return client, nil
}

func (c *Client) ICEServers() []protocol.ICEServer {
	return cloneICEServers(c.iceServers)
}

func (c *Client) DeviceID() string {
	return c.deviceID
}

func (c *Client) Events() <-chan Event {
	return c.events
}

func (c *Client) Done() <-chan struct{} {
	return c.done
}

func (c *Client) Session(sessionID string) (SessionInfo, bool) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	peer, exists := c.sessions[sessionID]
	if !exists {
		return SessionInfo{}, false
	}
	return peer.info, true
}

func (c *Client) RequestSession(ctx context.Context, targetID string) (string, error) {
	normalizedTarget, err := identity.NormalizeDeviceID(targetID)
	if err != nil {
		return "", err
	}
	if normalizedTarget == c.deviceID {
		return "", errors.New("cannot control the same device")
	}
	requestID, err := randomID(12)
	if err != nil {
		return "", err
	}
	envelope, err := protocol.NewEnvelope(protocol.TypeSessionRequest, requestID, "", protocol.SessionRequestPayload{
		TargetID: normalizedTarget,
	})
	if err != nil {
		return "", err
	}

	c.stateMu.Lock()
	c.pendingTargets[requestID] = normalizedTarget
	c.stateMu.Unlock()
	if err := c.enqueue(ctx, envelope); err != nil {
		c.stateMu.Lock()
		delete(c.pendingTargets, requestID)
		c.stateMu.Unlock()
		return "", err
	}
	return requestID, nil
}

func (c *Client) SendSignal(ctx context.Context, sessionID, kind string, data json.RawMessage) (string, error) {
	if kind != protocol.SignalOffer && kind != protocol.SignalAnswer && kind != protocol.SignalICE {
		return "", errors.New("unsupported signal kind")
	}
	if len(data) == 0 || !json.Valid(data) {
		return "", errors.New("signal data must be valid JSON")
	}

	c.stateMu.Lock()
	if _, exists := c.sessions[sessionID]; !exists {
		c.stateMu.Unlock()
		return "", errors.New("session is not active")
	}
	sequence := c.outboundSequences[sessionID] + 1
	c.outboundSequences[sessionID] = sequence
	c.stateMu.Unlock()

	signature, err := identity.SignSignal(c.privateKey, sessionID, kind, sequence, data)
	if err != nil {
		return "", err
	}
	requestID, err := randomID(12)
	if err != nil {
		return "", err
	}
	envelope, err := protocol.NewEnvelope(protocol.TypeSignal, requestID, sessionID, protocol.SignalPayload{
		Kind:      kind,
		Sequence:  sequence,
		Data:      data,
		Signature: signature,
	})
	if err != nil {
		return "", err
	}
	if err := c.enqueue(ctx, envelope); err != nil {
		return "", err
	}
	return requestID, nil
}

func (c *Client) CloseSession(ctx context.Context, sessionID string) (string, error) {
	c.stateMu.RLock()
	_, exists := c.sessions[sessionID]
	c.stateMu.RUnlock()
	if !exists {
		return "", errors.New("session is not active")
	}
	requestID, err := randomID(12)
	if err != nil {
		return "", err
	}
	envelope, err := protocol.NewEnvelope(protocol.TypeSessionClose, requestID, sessionID, protocol.SessionClosePayload{})
	if err != nil {
		return "", err
	}
	if err := c.enqueue(ctx, envelope); err != nil {
		return "", err
	}
	return requestID, nil
}

func (c *Client) Ping(ctx context.Context) (string, error) {
	requestID, err := randomID(12)
	if err != nil {
		return "", err
	}
	envelope, _ := protocol.NewEnvelope(protocol.TypePing, requestID, "", nil)
	if err := c.enqueue(ctx, envelope); err != nil {
		return "", err
	}
	return requestID, nil
}

func (c *Client) Close() error {
	err := c.conn.Close(websocket.StatusNormalClosure, "client closing")
	c.stop(nil)
	return err
}

func performHandshake(ctx context.Context, conn *websocket.Conn, config Config, deviceID string, publicKey ed25519.PublicKey) (protocol.RegisteredPayload, error) {
	var challengeMessage protocol.Envelope
	if err := wsjson.Read(ctx, conn, &challengeMessage); err != nil {
		return protocol.RegisteredPayload{}, err
	}
	if challengeMessage.Type != protocol.TypeChallenge {
		return protocol.RegisteredPayload{}, errors.New("server did not send a registration challenge")
	}
	var challenge protocol.ChallengePayload
	if err := decodePayload(challengeMessage.Payload, &challenge); err != nil {
		return protocol.RegisteredPayload{}, err
	}
	if challenge.ProtocolVersion != protocol.Version || challenge.Nonce == "" || challenge.ExpiresAt < time.Now().Unix() {
		return protocol.RegisteredPayload{}, errors.New("invalid or expired server challenge")
	}
	publicKeyText, err := identity.EncodePublicKey(publicKey)
	if err != nil {
		return protocol.RegisteredPayload{}, err
	}
	signature, err := identity.SignRegistration(config.PrivateKey, challenge.Nonce, deviceID)
	if err != nil {
		return protocol.RegisteredPayload{}, err
	}
	registration, _ := protocol.NewEnvelope(protocol.TypeRegister, "", "", protocol.RegisterPayload{
		DeviceID:      deviceID,
		PublicKey:     publicKeyText,
		Challenge:     challenge.Nonce,
		Signature:     signature,
		ClientVersion: config.ClientVersion,
	})
	if err := wsjson.Write(ctx, conn, registration); err != nil {
		return protocol.RegisteredPayload{}, err
	}

	var response protocol.Envelope
	if err := wsjson.Read(ctx, conn, &response); err != nil {
		return protocol.RegisteredPayload{}, err
	}
	if response.Type == protocol.TypeError {
		var payload protocol.ErrorPayload
		if err := decodePayload(response.Payload, &payload); err != nil {
			return protocol.RegisteredPayload{}, err
		}
		return protocol.RegisteredPayload{}, fmt.Errorf("registration rejected: %s", payload.Code)
	}
	if response.Type != protocol.TypeRegistered {
		return protocol.RegisteredPayload{}, errors.New("server did not confirm registration")
	}
	var registered protocol.RegisteredPayload
	if err := decodePayload(response.Payload, &registered); err != nil {
		return protocol.RegisteredPayload{}, err
	}
	registeredID, err := identity.NormalizeDeviceID(registered.DeviceID)
	if err != nil || registeredID != deviceID || registered.Role != string(session.RoleIdle) {
		return protocol.RegisteredPayload{}, errors.New("server returned invalid registration identity or role")
	}
	if err := validateICEServers(registered.ICEServers); err != nil {
		return protocol.RegisteredPayload{}, err
	}
	return registered, nil
}

func validateICEServers(servers []protocol.ICEServer) error {
	if len(servers) > 8 {
		return errors.New("server returned too many ICE servers")
	}
	for _, server := range servers {
		if len(server.URLs) == 0 || len(server.URLs) > 8 {
			return errors.New("server returned invalid ICE server URLs")
		}
		for _, rawURL := range server.URLs {
			parsed, err := url.Parse(rawURL)
			if err != nil || (parsed.Scheme != "stun" && parsed.Scheme != "turn" && parsed.Scheme != "turns") {
				return errors.New("server returned an unsupported ICE server URL")
			}
		}
	}
	return nil
}

func cloneICEServers(servers []protocol.ICEServer) []protocol.ICEServer {
	result := make([]protocol.ICEServer, len(servers))
	for i, server := range servers {
		result[i] = server
		result[i].URLs = append([]string(nil), server.URLs...)
	}
	return result
}

func (c *Client) readLoop() {
	for {
		var envelope protocol.Envelope
		if err := wsjson.Read(c.ctx, c.conn, &envelope); err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				c.stop(nil)
			} else {
				c.stop(err)
			}
			return
		}
		if err := c.validateInbound(envelope); err != nil {
			c.stop(err)
			return
		}
		c.emit(Event{Message: envelope})
	}
}

func (c *Client) writeLoop() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case message := <-c.sendQueue:
			ctx, cancel := context.WithTimeout(context.Background(), c.config.WriteTimeout)
			err := wsjson.Write(ctx, c.conn, message)
			cancel()
			if err != nil {
				c.stop(err)
				return
			}
		}
	}
}

func (c *Client) heartbeatLoop() {
	ticker := time.NewTicker(c.config.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), c.config.HeartbeatTimeout)
			err := c.conn.Ping(ctx)
			cancel()
			if err != nil {
				c.stop(err)
				return
			}
		}
	}
}

func (c *Client) validateInbound(envelope protocol.Envelope) error {
	switch envelope.Type {
	case protocol.TypePong:
		var payload protocol.PongPayload
		return decodePayload(envelope.Payload, &payload)
	case protocol.TypeError:
		var payload protocol.ErrorPayload
		if err := decodePayload(envelope.Payload, &payload); err != nil {
			return err
		}
		c.stateMu.Lock()
		delete(c.pendingTargets, envelope.RequestID)
		c.stateMu.Unlock()
		return nil
	case protocol.TypeSessionStarted:
		return c.acceptSession(envelope)
	case protocol.TypeSignal:
		return c.verifySignal(envelope)
	case protocol.TypeSessionClosed:
		var payload protocol.SessionClosedPayload
		if err := decodePayload(envelope.Payload, &payload); err != nil {
			return err
		}
		c.stateMu.Lock()
		delete(c.sessions, envelope.SessionID)
		delete(c.outboundSequences, envelope.SessionID)
		c.stateMu.Unlock()
		return nil
	default:
		return fmt.Errorf("unexpected server message type %q", envelope.Type)
	}
}

func (c *Client) acceptSession(envelope protocol.Envelope) error {
	if envelope.SessionID == "" {
		return errors.New("session.started did not include a session id")
	}
	var payload protocol.SessionStartedPayload
	if err := decodePayload(envelope.Payload, &payload); err != nil {
		return err
	}
	peerID, err := identity.NormalizeDeviceID(payload.PeerID)
	if err != nil {
		return err
	}
	peerPublicKey, err := identity.DecodePublicKey(payload.PeerPublicKey)
	if err != nil {
		return err
	}
	derivedID, err := identity.DeviceID(peerPublicKey)
	if err != nil || derivedID != peerID {
		return identity.ErrIdentityMismatch
	}
	role := session.Role(payload.Role)
	if role != session.RoleControlling && role != session.RoleControlled {
		return errors.New("invalid session role")
	}

	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if len(c.sessions) != 0 {
		return errors.New("server attempted to open more than one session")
	}
	if role == session.RoleControlling {
		expectedTarget, exists := c.pendingTargets[envelope.RequestID]
		if !exists || expectedTarget != peerID {
			return errors.New("session peer does not match requested target")
		}
		delete(c.pendingTargets, envelope.RequestID)
	} else if envelope.RequestID != "" {
		return errors.New("incoming controlled session included a request id")
	}
	c.sessions[envelope.SessionID] = &peerState{
		info: SessionInfo{
			ID:            envelope.SessionID,
			PeerID:        peerID,
			PeerPublicKey: peerPublicKey,
			Role:          role,
		},
	}
	return nil
}

func (c *Client) verifySignal(envelope protocol.Envelope) error {
	var payload protocol.SignalPayload
	if err := decodePayload(envelope.Payload, &payload); err != nil {
		return err
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	peer, exists := c.sessions[envelope.SessionID]
	if !exists {
		return errors.New("signal belongs to an inactive session")
	}
	from, err := identity.NormalizeDeviceID(payload.From)
	if err != nil || from != peer.info.PeerID {
		return errors.New("signal sender does not match session peer")
	}
	if payload.Sequence == 0 || payload.Sequence <= peer.lastSequence {
		return errors.New("received replayed signaling message")
	}
	if err := identity.VerifySignal(
		peer.info.PeerPublicKey,
		envelope.SessionID,
		payload.Kind,
		payload.Sequence,
		payload.Data,
		payload.Signature,
	); err != nil {
		return err
	}
	peer.lastSequence = payload.Sequence
	return nil
}

func (c *Client) enqueue(ctx context.Context, envelope protocol.Envelope) error {
	select {
	case <-c.ctx.Done():
		return errors.New("signaling client is closed")
	case <-ctx.Done():
		return ctx.Err()
	case c.sendQueue <- envelope:
		return nil
	}
}

func (c *Client) emit(event Event) {
	select {
	case c.events <- event:
	default:
		c.stop(errors.New("signaling event queue is full"))
	}
}

func (c *Client) stop(err error) {
	c.stopOnce.Do(func() {
		if err != nil && websocket.CloseStatus(err) != websocket.StatusNormalClosure {
			select {
			case c.events <- Event{Err: err}:
			default:
			}
		}
		c.cancel()
		c.conn.CloseNow()
		close(c.done)
	})
}

func withDefaults(config Config) Config {
	defaults := DefaultConfig()
	if config.ClientVersion == "" {
		config.ClientVersion = defaults.ClientVersion
	}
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
	if config.EventQueueSize <= 0 {
		config.EventQueueSize = defaults.EventQueueSize
	}
	return config
}

func validateConfig(config Config) error {
	parsed, err := url.Parse(config.URL)
	if err != nil || (parsed.Scheme != "ws" && parsed.Scheme != "wss") || parsed.Host == "" {
		return errors.New("signaling URL must use ws or wss and include a host")
	}
	if len(config.PrivateKey) != ed25519.PrivateKeySize {
		return errors.New("valid Ed25519 private key is required")
	}
	return nil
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

func randomID(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}
