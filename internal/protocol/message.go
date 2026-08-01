package protocol

import (
	"encoding/json"
	"fmt"
)

const (
	Version     = 1
	Subprotocol = "remotedesk.signaling.v1"
)

const (
	TypeChallenge      = "challenge"
	TypeRegister       = "register"
	TypeRegistered     = "registered"
	TypePing           = "ping"
	TypePong           = "pong"
	TypeSessionRequest = "session.request"
	TypeSessionStarted = "session.started"
	TypeSessionClose   = "session.close"
	TypeSessionClosed  = "session.closed"
	TypeSignal         = "signal"
	TypeError          = "error"
)

const (
	SignalOffer  = "offer"
	SignalAnswer = "answer"
	SignalICE    = "ice"
)

type Envelope struct {
	Type      string          `json:"type"`
	RequestID string          `json:"requestId,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

type ChallengePayload struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Nonce           string `json:"nonce"`
	ExpiresAt       int64  `json:"expiresAt"`
}

type RegisterPayload struct {
	DeviceID      string `json:"deviceId"`
	PublicKey     string `json:"publicKey"`
	Challenge     string `json:"challenge"`
	Signature     string `json:"signature"`
	ClientVersion string `json:"clientVersion,omitempty"`
}

type RegisteredPayload struct {
	DeviceID   string      `json:"deviceId"`
	Role       string      `json:"role"`
	ICEServers []ICEServer `json:"iceServers,omitempty"`
}

type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

type PongPayload struct {
	ServerTime int64 `json:"serverTime"`
}

type SessionRequestPayload struct {
	TargetID string `json:"targetId"`
}

type SessionStartedPayload struct {
	PeerID        string `json:"peerId"`
	PeerPublicKey string `json:"peerPublicKey"`
	Role          string `json:"role"`
}

type SessionClosePayload struct {
	Reason string `json:"reason,omitempty"`
}

type SessionClosedPayload struct {
	Reason string `json:"reason"`
}

type SignalPayload struct {
	From      string          `json:"from,omitempty"`
	Kind      string          `json:"kind"`
	Sequence  uint64          `json:"sequence"`
	Data      json.RawMessage `json:"data"`
	Signature string          `json:"signature"`
}

type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func NewEnvelope(messageType, requestID, sessionID string, payload any) (Envelope, error) {
	if messageType == "" {
		return Envelope{}, fmt.Errorf("message type is required")
	}

	var raw json.RawMessage
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return Envelope{}, err
		}
		raw = encoded
	}

	return Envelope{
		Type:      messageType,
		RequestID: requestID,
		SessionID: sessionID,
		Payload:   raw,
	}, nil
}
