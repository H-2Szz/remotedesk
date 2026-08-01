package password

import (
	"errors"
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	encoded, err := Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	matched, err := Verify(encoded, "correct horse battery staple")
	if err != nil || !matched {
		t.Fatalf("Verify(correct) = %v, %v; want true, nil", matched, err)
	}
	matched, err = Verify(encoded, "wrong password")
	if err != nil || matched {
		t.Fatalf("Verify(wrong) = %v, %v; want false, nil", matched, err)
	}
}

func TestPasswordPolicy(t *testing.T) {
	if _, err := Hash("short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("Hash(short) error = %v, want ErrPasswordTooShort", err)
	}
	if _, err := Hash(strings.Repeat("a", 129)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("Hash(long) error = %v, want ErrPasswordTooLong", err)
	}
}

func TestRejectsDangerousVerifierParameters(t *testing.T) {
	encoded, err := Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	encoded = strings.Replace(encoded, "m=65536", "m=999999999", 1)
	if _, err := Verify(encoded, "correct horse battery staple"); !errors.Is(err, ErrInvalidEncoding) {
		t.Fatalf("Verify(oversized memory) error = %v, want ErrInvalidEncoding", err)
	}
}

func TestChallengeProofAuthenticatesWithoutSendingPassword(t *testing.T) {
	encoded, err := Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	challenge, err := NewProofChallenge(encoded)
	if err != nil {
		t.Fatalf("NewProofChallenge() error = %v", err)
	}
	binding := "session|controller|target"
	proof, err := CreateProof("correct horse battery staple", challenge, binding)
	if err != nil {
		t.Fatalf("CreateProof() error = %v", err)
	}
	if strings.Contains(proof, "correct horse") {
		t.Fatal("proof contains password plaintext")
	}
	matched, err := VerifyProof(encoded, challenge, binding, proof)
	if err != nil || !matched {
		t.Fatalf("VerifyProof(correct) = %v, %v; want true, nil", matched, err)
	}
	matched, err = VerifyProof(encoded, challenge, "other-binding", proof)
	if err != nil || matched {
		t.Fatalf("VerifyProof(other binding) = %v, %v; want false, nil", matched, err)
	}
	wrongProof, err := CreateProof("wrong password", challenge, binding)
	if err != nil {
		t.Fatalf("CreateProof(wrong) error = %v", err)
	}
	matched, err = VerifyProof(encoded, challenge, binding, wrongProof)
	if err != nil || matched {
		t.Fatalf("VerifyProof(wrong) = %v, %v; want false, nil", matched, err)
	}
}
