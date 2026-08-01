package remoteauth

import (
	"testing"
	"time"

	"remotedesk/internal/password"
)

func TestChallengeResponseAuthenticatesCorrectPassword(t *testing.T) {
	verifier, err := password.Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("password.Hash() error = %v", err)
	}
	binding := "session=test\ncontroller=AAAA2222BBBB3333\ntarget=CCCC4444DDDD5555"
	host, err := NewHost(verifier, binding)
	if err != nil {
		t.Fatalf("NewHost() error = %v", err)
	}
	challengeMessage, err := host.InitialMessage()
	if err != nil {
		t.Fatalf("InitialMessage() error = %v", err)
	}
	challenge, err := ParseChallengeMessage(challengeMessage)
	if err != nil {
		t.Fatalf("ParseChallengeMessage() error = %v", err)
	}
	proofMessage, err := BuildProofMessage(challenge, "correct horse battery staple", binding)
	if err != nil {
		t.Fatalf("BuildProofMessage() error = %v", err)
	}
	outcome, err := host.HandleProofMessage(proofMessage)
	if err != nil {
		t.Fatalf("HandleProofMessage() error = %v", err)
	}
	result, err := ParseResultMessage(outcome.Response)
	if err != nil {
		t.Fatalf("ParseResultMessage() error = %v", err)
	}
	if !outcome.Accepted || !result.Accepted || !host.Authenticated() {
		t.Fatalf("accepted = %v/%v, authenticated=%v", outcome.Accepted, result.Accepted, host.Authenticated())
	}
}

func TestWrongPasswordRotatesChallengeAndEnforcesDelay(t *testing.T) {
	verifier, err := password.Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("password.Hash() error = %v", err)
	}
	host, err := NewHost(verifier, "binding")
	if err != nil {
		t.Fatalf("NewHost() error = %v", err)
	}
	now := time.Unix(1000, 0)
	host.now = func() time.Time { return now }
	initial, _ := host.InitialMessage()
	challenge, _ := ParseChallengeMessage(initial)
	proof, err := BuildProofMessage(challenge, "wrong password", "binding")
	if err != nil {
		t.Fatalf("BuildProofMessage() error = %v", err)
	}
	outcome, err := host.HandleProofMessage(proof)
	if err != nil {
		t.Fatalf("HandleProofMessage() error = %v", err)
	}
	result, err := ParseResultMessage(outcome.Response)
	if err != nil {
		t.Fatalf("ParseResultMessage() error = %v", err)
	}
	if outcome.Accepted || result.Accepted || result.NextChallenge == nil || result.NextChallenge.Nonce == challenge.Nonce {
		t.Fatalf("unexpected rejection result = %+v", result)
	}

	nextProof, err := BuildProofMessage(*result.NextChallenge, "correct horse battery staple", "binding")
	if err != nil {
		t.Fatalf("BuildProofMessage(next) error = %v", err)
	}
	lockedOutcome, err := host.HandleProofMessage(nextProof)
	if err != nil {
		t.Fatalf("HandleProofMessage(locked) error = %v", err)
	}
	if lockedOutcome.Accepted || lockedOutcome.RetryAfter <= 0 {
		t.Fatalf("locked outcome = %+v", lockedOutcome)
	}
	now = now.Add(time.Second)
	accepted, err := host.HandleProofMessage(nextProof)
	if err != nil || !accepted.Accepted {
		t.Fatalf("HandleProofMessage(after delay) = %+v, %v", accepted, err)
	}
}
