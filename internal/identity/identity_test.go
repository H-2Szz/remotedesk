package identity

import (
	"errors"
	"testing"
)

func TestRegistrationProofBindsDeviceIDToPublicKey(t *testing.T) {
	publicKey, privateKey, err := GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair() error = %v", err)
	}
	deviceID, err := DeviceID(publicKey)
	if err != nil {
		t.Fatalf("DeviceID() error = %v", err)
	}
	encodedPublicKey, _ := EncodePublicKey(publicKey)
	signature, err := SignRegistration(privateKey, "challenge", deviceID)
	if err != nil {
		t.Fatalf("SignRegistration() error = %v", err)
	}

	if _, err := VerifyRegistration(deviceID, encodedPublicKey, "challenge", signature); err != nil {
		t.Fatalf("VerifyRegistration() error = %v", err)
	}
	if _, err := VerifyRegistration(deviceID, encodedPublicKey, "other", signature); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("tampered challenge error = %v, want ErrInvalidSignature", err)
	}
}

func TestDeviceIDFormattingAndNormalization(t *testing.T) {
	publicKey, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair() error = %v", err)
	}
	deviceID, _ := DeviceID(publicKey)
	formatted, err := FormatDeviceID(deviceID)
	if err != nil {
		t.Fatalf("FormatDeviceID() error = %v", err)
	}
	normalized, err := NormalizeDeviceID("  " + formatted + "  ")
	if err != nil {
		t.Fatalf("NormalizeDeviceID() error = %v", err)
	}
	if normalized != deviceID {
		t.Fatalf("normalized = %q, want %q", normalized, deviceID)
	}
}

func TestSignalProofDetectsTampering(t *testing.T) {
	publicKey, privateKey, err := GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair() error = %v", err)
	}
	signature, err := SignSignal(privateKey, "session", "offer", 1, []byte(`{"sdp":"value"}`))
	if err != nil {
		t.Fatalf("SignSignal() error = %v", err)
	}
	if err := VerifySignal(publicKey, "session", "offer", 1, []byte(`{"sdp":"value"}`), signature); err != nil {
		t.Fatalf("VerifySignal() error = %v", err)
	}
	if err := VerifySignal(publicKey, "session", "offer", 1, []byte(`{"sdp":"changed"}`), signature); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("tampered signal error = %v, want ErrInvalidSignature", err)
	}
}
