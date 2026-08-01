//go:build windows

package securestore

import (
	"bytes"
	"testing"
)

func TestUserDPAPIRoundTrip(t *testing.T) {
	protector := NewUserProtector()
	plaintext := []byte{0, 1, 2, 3, 0, 255, 42}
	ciphertext, err := protector.Protect(plaintext)
	if err != nil {
		t.Fatalf("Protect() error = %v", err)
	}
	if bytes.Equal(ciphertext, plaintext) {
		t.Fatal("ciphertext must differ from plaintext")
	}
	recovered, err := protector.Unprotect(ciphertext)
	if err != nil {
		t.Fatalf("Unprotect() error = %v", err)
	}
	if !bytes.Equal(recovered, plaintext) {
		t.Fatalf("recovered = %v, want %v", recovered, plaintext)
	}
}
