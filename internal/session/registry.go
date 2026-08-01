package session

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"
)

type Role string

const (
	RoleIdle        Role = "idle"
	RoleControlling Role = "controlling"
	RoleControlled  Role = "controlled"
)

var (
	ErrInvalidDeviceID     = errors.New("invalid device id")
	ErrDeviceAlreadyOnline = errors.New("device already online")
	ErrDeviceOffline       = errors.New("device offline")
	ErrSameDevice          = errors.New("controller and target are the same device")
	ErrControllerBusy      = errors.New("controller is busy")
	ErrTargetBusy          = errors.New("target is busy")
	ErrSessionNotFound     = errors.New("session not found")
)

type Device struct {
	ID        string    `json:"id"`
	Role      Role      `json:"role"`
	SessionID string    `json:"sessionId,omitempty"`
	Connected time.Time `json:"connected"`
	LastSeen  time.Time `json:"lastSeen"`
}

type Session struct {
	ID           string    `json:"id"`
	ControllerID string    `json:"controllerId"`
	TargetID     string    `json:"targetId"`
	Created      time.Time `json:"created"`
}

type Stats struct {
	OnlineDevices  int `json:"onlineDevices"`
	ActiveSessions int `json:"activeSessions"`
}

type Registry struct {
	mu       sync.RWMutex
	devices  map[string]*Device
	sessions map[string]Session
	now      func() time.Time
}

func NewRegistry() *Registry {
	return &Registry{
		devices:  make(map[string]*Device),
		sessions: make(map[string]Session),
		now:      time.Now,
	}
}

func (r *Registry) RegisterDevice(id string) error {
	id = normalizeDeviceID(id)
	if id == "" {
		return ErrInvalidDeviceID
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.devices[id]; exists {
		return ErrDeviceAlreadyOnline
	}

	now := r.now().UTC()
	r.devices[id] = &Device{
		ID:        id,
		Role:      RoleIdle,
		Connected: now,
		LastSeen:  now,
	}
	return nil
}

func (r *Registry) UnregisterDevice(id string) bool {
	_, _, removed := r.RemoveDevice(id)
	return removed
}

func (r *Registry) RemoveDevice(id string) (Session, bool, bool) {
	id = normalizeDeviceID(id)

	r.mu.Lock()
	defer r.mu.Unlock()

	device, exists := r.devices[id]
	if !exists {
		return Session{}, false, false
	}

	var ended Session
	var hadSession bool
	if device.SessionID != "" {
		ended, hadSession = r.closeSessionLocked(device.SessionID)
	}
	delete(r.devices, id)
	return ended, hadSession, true
}

func (r *Registry) TouchDevice(id string) error {
	id = normalizeDeviceID(id)

	r.mu.Lock()
	defer r.mu.Unlock()

	device, exists := r.devices[id]
	if !exists {
		return ErrDeviceOffline
	}
	device.LastSeen = r.now().UTC()
	return nil
}

func (r *Registry) OpenSession(controllerID, targetID string) (Session, error) {
	controllerID = normalizeDeviceID(controllerID)
	targetID = normalizeDeviceID(targetID)
	if controllerID == "" || targetID == "" {
		return Session{}, ErrInvalidDeviceID
	}
	if controllerID == targetID {
		return Session{}, ErrSameDevice
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	controller, exists := r.devices[controllerID]
	if !exists {
		return Session{}, ErrDeviceOffline
	}
	target, exists := r.devices[targetID]
	if !exists {
		return Session{}, ErrDeviceOffline
	}
	if controller.Role != RoleIdle {
		return Session{}, ErrControllerBusy
	}
	if target.Role != RoleIdle {
		return Session{}, ErrTargetBusy
	}

	sessionID, err := r.uniqueSessionIDLocked()
	if err != nil {
		return Session{}, err
	}

	now := r.now().UTC()
	s := Session{
		ID:           sessionID,
		ControllerID: controllerID,
		TargetID:     targetID,
		Created:      now,
	}
	r.sessions[s.ID] = s
	controller.Role = RoleControlling
	controller.SessionID = s.ID
	target.Role = RoleControlled
	target.SessionID = s.ID
	return s, nil
}

func (r *Registry) CloseSession(sessionID string) error {
	_, err := r.EndSession(sessionID)
	return err
}

func (r *Registry) EndSession(sessionID string) (Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ended, exists := r.closeSessionLocked(strings.TrimSpace(sessionID))
	if !exists {
		return Session{}, ErrSessionNotFound
	}
	return ended, nil
}

func (r *Registry) Session(sessionID string) (Session, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	value, exists := r.sessions[strings.TrimSpace(sessionID)]
	return value, exists
}

func (r *Registry) Device(id string) (Device, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	device, exists := r.devices[normalizeDeviceID(id)]
	if !exists {
		return Device{}, false
	}
	return *device, true
}

func (r *Registry) Stats() Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return Stats{
		OnlineDevices:  len(r.devices),
		ActiveSessions: len(r.sessions),
	}
}

func (r *Registry) closeSessionLocked(sessionID string) (Session, bool) {
	s, exists := r.sessions[sessionID]
	if !exists {
		return Session{}, false
	}

	if controller, online := r.devices[s.ControllerID]; online && controller.SessionID == sessionID {
		controller.Role = RoleIdle
		controller.SessionID = ""
	}
	if target, online := r.devices[s.TargetID]; online && target.SessionID == sessionID {
		target.Role = RoleIdle
		target.SessionID = ""
	}
	delete(r.sessions, sessionID)
	return s, true
}

func (r *Registry) uniqueSessionIDLocked() (string, error) {
	for {
		var raw [18]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		id := base64.RawURLEncoding.EncodeToString(raw[:])
		if _, exists := r.sessions[id]; !exists {
			return id, nil
		}
	}
}

func normalizeDeviceID(id string) string {
	return strings.TrimSpace(id)
}
