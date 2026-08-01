package remote

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"remotedesk/internal/peer"
	"remotedesk/internal/protocol"
	"remotedesk/internal/session"
	"remotedesk/internal/signalingclient"
)

type EventKind string

const (
	EventSessionStarted EventKind = "session_started"
	EventSessionClosed  EventKind = "session_closed"
	EventPeer           EventKind = "peer"
	EventServerError    EventKind = "server_error"
	EventError          EventKind = "error"
)

type Event struct {
	Kind        EventKind
	Session     signalingclient.SessionInfo
	Peer        peer.Event
	ServerError protocol.ErrorPayload
	Err         error
}

type Config struct {
	ICEServers     []webrtc.ICEServer
	EventQueueSize int
}

type Manager struct {
	signaling *signalingclient.Client
	config    Config
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	events    chan Event
	closeOnce sync.Once

	mu         sync.RWMutex
	activePeer *peer.Peer
	activeInfo signalingclient.SessionInfo
}

func NewManager(signaling *signalingclient.Client, config Config) (*Manager, error) {
	if signaling == nil {
		return nil, errors.New("signaling client is required")
	}
	if config.EventQueueSize <= 0 {
		config.EventQueueSize = 128
	}
	ctx, cancel := context.WithCancel(context.Background())
	manager := &Manager{
		signaling: signaling,
		config:    config,
		ctx:       ctx,
		cancel:    cancel,
		done:      make(chan struct{}),
		events:    make(chan Event, config.EventQueueSize),
	}
	go manager.run()
	return manager, nil
}

func (m *Manager) Events() <-chan Event {
	return m.events
}

func (m *Manager) Done() <-chan struct{} {
	return m.done
}

func (m *Manager) ActiveSession() (signalingclient.SessionInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activePeer == nil {
		return signalingclient.SessionInfo{}, false
	}
	return m.activeInfo, true
}

func (m *Manager) RequestSession(ctx context.Context, targetID string) (string, error) {
	m.mu.RLock()
	busy := m.activePeer != nil
	m.mu.RUnlock()
	if busy {
		return "", errors.New("a remote session is already active")
	}
	return m.signaling.RequestSession(ctx, targetID)
}

func (m *Manager) SendControl(ctx context.Context, data []byte) error {
	m.mu.RLock()
	activePeer := m.activePeer
	m.mu.RUnlock()
	if activePeer == nil {
		return errors.New("remote session is not active")
	}
	return activePeer.SendControl(ctx, data)
}

func (m *Manager) WriteH264Sample(data []byte, duration time.Duration) error {
	m.mu.RLock()
	activePeer := m.activePeer
	m.mu.RUnlock()
	if activePeer == nil {
		return errors.New("remote session is not active")
	}
	return activePeer.WriteH264Sample(data, duration)
}

func (m *Manager) RequestKeyFrame(mediaSSRC uint32) error {
	m.mu.RLock()
	activePeer := m.activePeer
	m.mu.RUnlock()
	if activePeer == nil {
		return errors.New("remote session is not active")
	}
	return activePeer.RequestKeyFrame(mediaSSRC)
}

func (m *Manager) ConnectionPath() (string, error) {
	m.mu.RLock()
	activePeer := m.activePeer
	m.mu.RUnlock()
	if activePeer == nil {
		return "", errors.New("remote session is not active")
	}
	return activePeer.ConnectionPath()
}

func (m *Manager) CloseSession(ctx context.Context) error {
	m.mu.RLock()
	activeInfo := m.activeInfo
	active := m.activePeer != nil
	m.mu.RUnlock()
	if !active {
		return errors.New("remote session is not active")
	}
	_, err := m.signaling.CloseSession(ctx, activeInfo.ID)
	return err
}

func (m *Manager) Close() error {
	var closeErr error
	m.closeOnce.Do(func() {
		m.cancel()
		m.mu.Lock()
		if m.activePeer != nil {
			closeErr = m.activePeer.Close()
			m.activePeer = nil
			m.activeInfo = signalingclient.SessionInfo{}
		}
		m.mu.Unlock()
		if err := m.signaling.Close(); closeErr == nil {
			closeErr = err
		}
	})
	return closeErr
}

func (m *Manager) run() {
	defer close(m.done)
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.signaling.Done():
			m.emit(Event{Kind: EventError, Err: errors.New("signaling connection closed")})
			return
		case event := <-m.signaling.Events():
			if event.Err != nil {
				m.emit(Event{Kind: EventError, Err: event.Err})
				continue
			}
			m.handleSignalingMessage(event.Message)
		}
	}
}

func (m *Manager) handleSignalingMessage(message protocol.Envelope) {
	switch message.Type {
	case protocol.TypeSessionStarted:
		m.startPeer(message.SessionID)
	case protocol.TypeSignal:
		var signal protocol.SignalPayload
		if err := json.Unmarshal(message.Payload, &signal); err != nil {
			m.emit(Event{Kind: EventError, Err: err})
			return
		}
		m.mu.RLock()
		activePeer := m.activePeer
		activeSessionID := m.activeInfo.ID
		m.mu.RUnlock()
		if activePeer == nil || activeSessionID != message.SessionID {
			m.emit(Event{Kind: EventError, Err: errors.New("received signal for inactive session")})
			return
		}
		if err := activePeer.HandleSignal(signal.Kind, signal.Data); err != nil {
			m.emit(Event{Kind: EventError, Err: err})
		}
	case protocol.TypeSessionClosed:
		m.stopPeer(message.SessionID)
		m.emit(Event{Kind: EventSessionClosed})
	case protocol.TypeError:
		var payload protocol.ErrorPayload
		if err := json.Unmarshal(message.Payload, &payload); err != nil {
			m.emit(Event{Kind: EventError, Err: err})
			return
		}
		m.emit(Event{Kind: EventServerError, ServerError: payload})
	case protocol.TypePong:
		return
	}
}

func (m *Manager) startPeer(sessionID string) {
	info, exists := m.signaling.Session(sessionID)
	if !exists {
		m.emit(Event{Kind: EventError, Err: errors.New("signaling session metadata is unavailable")})
		return
	}

	m.mu.Lock()
	if m.activePeer != nil {
		m.mu.Unlock()
		m.emit(Event{Kind: EventError, Err: errors.New("attempted to start a second peer session")})
		return
	}
	createdPeer, err := peer.New(peer.Config{
		SessionID:  info.ID,
		Role:       info.Role,
		ICEServers: m.config.ICEServers,
		OnSignal: func(kind string, data json.RawMessage) {
			ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
			defer cancel()
			if _, sendErr := m.signaling.SendSignal(ctx, info.ID, kind, data); sendErr != nil {
				m.emit(Event{Kind: EventError, Err: sendErr})
			}
		},
	})
	if err != nil {
		m.mu.Unlock()
		m.emit(Event{Kind: EventError, Err: err})
		return
	}
	m.activePeer = createdPeer
	m.activeInfo = info
	m.mu.Unlock()

	go m.watchPeer(createdPeer, info.ID)
	m.emit(Event{Kind: EventSessionStarted, Session: info})
	if info.Role == session.RoleControlling {
		if err := createdPeer.StartOffer(); err != nil {
			m.emit(Event{Kind: EventError, Err: err})
		}
	}
}

func (m *Manager) watchPeer(value *peer.Peer, sessionID string) {
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-value.Done():
			return
		case event := <-value.Events():
			m.mu.RLock()
			isActive := m.activePeer == value && m.activeInfo.ID == sessionID
			m.mu.RUnlock()
			if isActive {
				m.emit(Event{Kind: EventPeer, Peer: event})
			}
		}
	}
}

func (m *Manager) stopPeer(sessionID string) {
	m.mu.Lock()
	if m.activePeer == nil || m.activeInfo.ID != sessionID {
		m.mu.Unlock()
		return
	}
	activePeer := m.activePeer
	m.activePeer = nil
	m.activeInfo = signalingclient.SessionInfo{}
	m.mu.Unlock()
	_ = activePeer.Close()
}

func (m *Manager) emit(event Event) {
	select {
	case <-m.ctx.Done():
	case m.events <- event:
	default:
		m.cancel()
	}
}
