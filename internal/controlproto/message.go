package controlproto

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"remotedesk/internal/password"
)

const MaxMessageBytes = 16 << 10

const (
	TypeAuthChallenge = "auth.challenge"
	TypeAuthProof     = "auth.proof"
	TypeAuthResult    = "auth.result"
	TypeMouseMove     = "input.mouse_move"
	TypeMouseButton   = "input.mouse_button"
	TypeMouseWheel    = "input.mouse_wheel"
	TypeKey           = "input.key"
	TypeVideoConfig   = "video.config"
)

type Envelope struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type AuthChallengePayload struct {
	Challenge password.ProofChallenge `json:"challenge"`
}

type AuthProofPayload struct {
	Proof string `json:"proof"`
}

type AuthResultPayload struct {
	Accepted      bool                     `json:"accepted"`
	RetryAfterMS  int64                    `json:"retryAfterMs,omitempty"`
	Disconnect    bool                     `json:"disconnect,omitempty"`
	NextChallenge *password.ProofChallenge `json:"nextChallenge,omitempty"`
}

func Encode(messageType string, payload any) ([]byte, error) {
	if messageType == "" {
		return nil, errors.New("control message type is required")
	}
	var raw json.RawMessage
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		raw = encoded
	}
	encoded, err := json.Marshal(Envelope{Type: messageType, Payload: raw})
	if err != nil {
		return nil, err
	}
	if len(encoded) > MaxMessageBytes {
		return nil, errors.New("control message is too large")
	}
	return encoded, nil
}

func Decode(data []byte) (Envelope, error) {
	if len(data) == 0 || len(data) > MaxMessageBytes {
		return Envelope{}, errors.New("invalid control message size")
	}
	var envelope Envelope
	if err := decodeStrict(data, &envelope); err != nil {
		return Envelope{}, err
	}
	if envelope.Type == "" {
		return Envelope{}, errors.New("control message type is required")
	}
	return envelope, nil
}

func DecodePayload(envelope Envelope, destination any) error {
	if len(envelope.Payload) == 0 {
		return errors.New("control message payload is required")
	}
	return decodeStrict(envelope.Payload, destination)
}

func decodeStrict(data []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("message contains multiple JSON values")
		}
		return err
	}
	return nil
}
