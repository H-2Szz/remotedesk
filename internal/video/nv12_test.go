package video

import (
	"bytes"
	"testing"
	"time"

	"remotedesk/internal/capture"
)

func TestNV12SizeRejectsOddDimensions(t *testing.T) {
	if _, err := NV12Size(3, 2); err == nil {
		t.Fatal("expected odd width to be rejected")
	}
	if got, err := NV12Size(4, 2); err != nil || got != 12 {
		t.Fatalf("NV12Size(4, 2) = %d, %v; want 12, nil", got, err)
	}
}

func TestBGRAtoNV12BlackAndWhite(t *testing.T) {
	// A 4x2 frame with row padding. Left block is black, right block white.
	frame := capture.Frame{
		Width:      4,
		Height:     2,
		Stride:     20,
		BGRA:       make([]byte, 40),
		CapturedAt: time.Now(),
	}
	for y := 0; y < 2; y++ {
		for x := 2; x < 4; x++ {
			offset := y*frame.Stride + x*4
			frame.BGRA[offset] = 255
			frame.BGRA[offset+1] = 255
			frame.BGRA[offset+2] = 255
			frame.BGRA[offset+3] = 255
		}
	}

	got, err := BGRAtoNV12(nil, frame)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		16, 16, 235, 235,
		16, 16, 235, 235,
		128, 128, 128, 128,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("BGRAtoNV12() = %v; want %v", got, want)
	}
}

func TestBGRAtoNV12ReusesDestination(t *testing.T) {
	frame := capture.Frame{Width: 2, Height: 2, Stride: 8, BGRA: make([]byte, 16)}
	destination := make([]byte, 0, 32)
	got, err := BGRAtoNV12(destination, frame)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 || cap(got) != cap(destination) {
		t.Fatalf("destination was not reused: len=%d cap=%d", len(got), cap(got))
	}
}

func TestBT709LimitedRedRoundTrip(t *testing.T) {
	bgra := []byte{
		0, 0, 255, 255, 0, 0, 255, 255,
		0, 0, 255, 255, 0, 0, 255, 255,
	}
	encoded, err := BGRAtoNV12WithMatrix(nil, capture.Frame{Width: 2, Height: 2, Stride: 8, BGRA: bgra}, ColorMatrixBT709Limited)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{63, 63, 63, 63, 102, 240}
	if !bytes.Equal(encoded, want) {
		t.Fatalf("BT.709 red NV12 = %v, want %v", encoded, want)
	}
	decoded, err := NV12ToBGRAWithMatrix(nil, 2, 2, 2, encoded, ColorMatrixBT709Limited)
	if err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(decoded.BGRA); offset += 4 {
		pixel := decoded.BGRA[offset : offset+4]
		if pixel[0] > 2 || pixel[1] > 2 || pixel[2] < 253 || pixel[3] != 255 {
			t.Fatalf("BT.709 red round trip pixel = %v", pixel)
		}
	}
}

func TestNV12ToBGRABlackAndWhiteWithPadding(t *testing.T) {
	// 4x2 visible pixels in an NV12 buffer whose rows have a six-byte stride.
	nv12 := []byte{
		16, 16, 235, 235, 99, 99,
		16, 16, 235, 235, 99, 99,
		128, 128, 128, 128, 99, 99,
	}
	frame, err := NV12ToBGRA(nil, 4, 2, 6, nv12)
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			pixel := frame.BGRA[(y*4+x)*4:]
			want := byte(0)
			if x >= 2 {
				want = 255
			}
			if pixel[0] != want || pixel[1] != want || pixel[2] != want || pixel[3] != 255 {
				t.Fatalf("pixel (%d,%d) = %v, want gray %d", x, y, pixel[:4], want)
			}
		}
	}
}

func BenchmarkBGRAtoNV12_720p(b *testing.B) {
	frame := capture.Frame{Width: 1280, Height: 720, Stride: 1280 * 4, BGRA: make([]byte, 1280*720*4)}
	destination := make([]byte, 0, 1280*720*3/2)
	b.SetBytes(int64(len(frame.BGRA)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var err error
		destination, err = BGRAtoNV12(destination, frame)
		if err != nil {
			b.Fatal(err)
		}
	}
}
