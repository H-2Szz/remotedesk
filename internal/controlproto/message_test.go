package controlproto

import "testing"

func TestEncodeDecodeStrictly(t *testing.T) {
	encoded, err := Encode(TypeAuthProof, AuthProofPayload{Proof: "proof"})
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	envelope, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	var payload AuthProofPayload
	if err := DecodePayload(envelope, &payload); err != nil {
		t.Fatalf("DecodePayload() error = %v", err)
	}
	if payload.Proof != "proof" {
		t.Fatalf("Proof = %q, want proof", payload.Proof)
	}
	if _, err := Decode([]byte(`{"type":"auth.proof","unknown":true}`)); err == nil {
		t.Fatal("Decode(unknown field) error = nil")
	}
}
