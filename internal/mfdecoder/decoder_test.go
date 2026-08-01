package mfdecoder

import "testing"

func TestInferNV12Stride(t *testing.T) {
	if got := inferNV12Stride(1280*720*3/2, 720); got != 1280 {
		t.Fatalf("inferNV12Stride() = %d, want 1280", got)
	}
	if got := inferNV12Stride(1, 720); got != 0 {
		t.Fatalf("inferNV12Stride(invalid) = %d, want 0", got)
	}
}

func TestFrameValidation(t *testing.T) {
	frame := Frame{Width: 4, Height: 2, Stride: 6, NV12: make([]byte, 18)}
	if !frame.Valid() {
		t.Fatal("valid padded NV12 frame was rejected")
	}
}
