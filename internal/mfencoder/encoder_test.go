package mfencoder

import (
	"bytes"
	"testing"
)

func TestNormalizeAnnexB(t *testing.T) {
	input := []byte{0, 0, 0, 1, 0x67, 1, 2}
	got, err := normalizeAnnexB(input)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("normalizeAnnexB() = %v; want %v", got, input)
	}
}

func TestNormalizeAVCC(t *testing.T) {
	input := []byte{0, 0, 0, 2, 0x67, 1, 0, 0, 0, 3, 0x68, 2, 3}
	want := []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 0, 1, 0x68, 2, 3}
	got, err := normalizeAnnexB(input)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("normalizeAnnexB() = %v; want %v", got, want)
	}
}

func TestNormalizeRawNAL(t *testing.T) {
	got, err := normalizeAnnexB([]byte{0x65, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0, 0, 0, 1, 0x65, 1, 2}
	if !bytes.Equal(got, want) {
		t.Fatalf("normalizeAnnexB() = %v; want %v", got, want)
	}
}

func TestConfigValidation(t *testing.T) {
	valid := Config{Width: 1280, Height: 720, FPS: 30, Bitrate: DefaultBitrate(720)}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	invalid := valid
	invalid.Width = 1279
	if err := invalid.Validate(); err == nil {
		t.Fatal("odd encoder width was accepted")
	}
}

func TestDefaultBitrate(t *testing.T) {
	tests := map[int]int{480: 1_500_000, 720: 3_500_000, 768: 3_833_333, 1080: 6_000_000}
	for height, want := range tests {
		if got := DefaultBitrate(height); got != want {
			t.Fatalf("DefaultBitrate(%d) = %d, want %d", height, got, want)
		}
	}
}
