package remoteauth

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"remotedesk/internal/controlproto"
	"remotedesk/internal/identity"
	"remotedesk/internal/password"
)

const maxFailures = 10

type Host struct {
	verifier string
	binding  string

	mu            sync.Mutex
	challenge     password.ProofChallenge
	failures      int
	lockedUntil   time.Time
	authenticated bool
	now           func() time.Time
}

type Outcome struct {
	Response   []byte
	Accepted   bool
	Disconnect bool
	RetryAfter time.Duration
}

func Binding(sessionID, controllerID, targetID string) (string, error) {
	if sessionID == "" || len(sessionID) > 128 {
		return "", errors.New("invalid authentication session id")
	}
	controller, err := identity.NormalizeDeviceID(controllerID)
	if err != nil {
		return "", err
	}
	target, err := identity.NormalizeDeviceID(targetID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("session=%s\ncontroller=%s\ntarget=%s", sessionID, controller, target), nil
}

func NewHost(verifier, binding string) (*Host, error) {
	challenge, err := password.NewProofChallenge(verifier)
	if err != nil {
		return nil, err
	}
	if binding == "" {
		return nil, errors.New("authentication binding is required")
	}
	return &Host{
		verifier:  verifier,
		binding:   binding,
		challenge: challenge,
		now:       time.Now,
	}, nil
}

func (h *Host) InitialMessage() ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return controlproto.Encode(controlproto.TypeAuthChallenge, controlproto.AuthChallengePayload{
		Challenge: h.challenge,
	})
}

func (h *Host) HandleProofMessage(message []byte) (Outcome, error) {
	envelope, err := controlproto.Decode(message)
	if err != nil {
		return Outcome{}, err
	}
	if envelope.Type != controlproto.TypeAuthProof {
		return Outcome{}, errors.New("expected authentication proof message")
	}
	var proof controlproto.AuthProofPayload
	if err := controlproto.DecodePayload(envelope, &proof); err != nil {
		return Outcome{}, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.authenticated {
		return Outcome{}, errors.New("session is already authenticated")
	}
	now := h.now()
	if now.Before(h.lockedUntil) {
		return h.rejectedOutcomeLocked(h.lockedUntil.Sub(now), h.failures >= maxFailures)
	}

	matched, verifyErr := password.VerifyProof(h.verifier, h.challenge, h.binding, proof.Proof)
	if verifyErr != nil && !errors.Is(verifyErr, password.ErrInvalidEncoding) {
		return Outcome{}, verifyErr
	}
	if matched {
		h.authenticated = true
		response, err := controlproto.Encode(controlproto.TypeAuthResult, controlproto.AuthResultPayload{Accepted: true})
		return Outcome{Response: response, Accepted: true}, err
	}

	h.failures++
	disconnect := h.failures >= maxFailures
	delay := retryDelay(h.failures)
	h.lockedUntil = now.Add(delay)
	nextChallenge, err := password.NewProofChallenge(h.verifier)
	if err != nil {
		return Outcome{}, err
	}
	h.challenge = nextChallenge
	return h.rejectedOutcomeLocked(delay, disconnect)
}

func (h *Host) Authenticated() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.authenticated
}

func BuildProofMessage(challenge password.ProofChallenge, candidatePassword, binding string) ([]byte, error) {
	proof, err := password.CreateProof(candidatePassword, challenge, binding)
	if err != nil {
		return nil, err
	}
	return controlproto.Encode(controlproto.TypeAuthProof, controlproto.AuthProofPayload{Proof: proof})
}

func ParseChallengeMessage(message []byte) (password.ProofChallenge, error) {
	envelope, err := controlproto.Decode(message)
	if err != nil {
		return password.ProofChallenge{}, err
	}
	if envelope.Type != controlproto.TypeAuthChallenge {
		return password.ProofChallenge{}, errors.New("expected authentication challenge message")
	}
	var payload controlproto.AuthChallengePayload
	if err := controlproto.DecodePayload(envelope, &payload); err != nil {
		return password.ProofChallenge{}, err
	}
	return payload.Challenge, nil
}

func ParseResultMessage(message []byte) (controlproto.AuthResultPayload, error) {
	envelope, err := controlproto.Decode(message)
	if err != nil {
		return controlproto.AuthResultPayload{}, err
	}
	if envelope.Type != controlproto.TypeAuthResult {
		return controlproto.AuthResultPayload{}, errors.New("expected authentication result message")
	}
	var payload controlproto.AuthResultPayload
	if err := controlproto.DecodePayload(envelope, &payload); err != nil {
		return controlproto.AuthResultPayload{}, err
	}
	return payload, nil
}

func (h *Host) rejectedOutcomeLocked(delay time.Duration, disconnect bool) (Outcome, error) {
	challenge := h.challenge
	payload := controlproto.AuthResultPayload{
		Accepted:      false,
		RetryAfterMS:  max(1, delay.Milliseconds()),
		Disconnect:    disconnect,
		NextChallenge: &challenge,
	}
	response, err := controlproto.Encode(controlproto.TypeAuthResult, payload)
	return Outcome{
		Response:   response,
		Disconnect: disconnect,
		RetryAfter: delay,
	}, err
}

func retryDelay(failures int) time.Duration {
	switch failures {
	case 1:
		return 500 * time.Millisecond
	case 2:
		return time.Second
	case 3:
		return 2 * time.Second
	case 4:
		return 5 * time.Second
	default:
		return 30 * time.Second
	}
}
