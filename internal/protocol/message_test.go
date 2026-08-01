package protocol

import (
	"encoding/json"
	"testing"
)

func TestNewEnvelope(t *testing.T) {
	envelope, err := NewEnvelope(TypeSessionRequest, "request-1", "", SessionRequestPayload{TargetID: "ABCD"})
	if err != nil {
		t.Fatalf("NewEnvelope() error = %v", err)
	}
	if envelope.Type != TypeSessionRequest || envelope.RequestID != "request-1" {
		t.Fatalf("envelope = %+v", envelope)
	}
	var payload SessionRequestPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if payload.TargetID != "ABCD" {
		t.Fatalf("TargetID = %q, want ABCD", payload.TargetID)
	}
}
