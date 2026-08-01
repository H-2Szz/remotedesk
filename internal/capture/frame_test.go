package capture

import "testing"

func TestFrameValidation(t *testing.T) {
	valid := Frame{Width: 2, Height: 2, Stride: 8, BGRA: make([]byte, 16)}
	if !valid.Valid() {
		t.Fatal("valid frame was rejected")
	}
	valid.BGRA = valid.BGRA[:15]
	if valid.Valid() {
		t.Fatal("short frame was accepted")
	}
}
