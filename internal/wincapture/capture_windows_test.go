//go:build windows

package wincapture

import (
	"os"
	"testing"
	"unsafe"
)

func TestScaledDimensions(t *testing.T) {
	tests := []struct {
		sourceWidth  int
		sourceHeight int
		vertical     int
		wantWidth    int
		wantHeight   int
	}{
		{1920, 1080, 1080, 1920, 1080},
		{1920, 1080, 720, 1280, 720},
		{1920, 1080, 480, 854, 480},
		{2560, 1440, 720, 1280, 720},
		{1366, 768, 1080, 1366, 768},
	}
	for _, test := range tests {
		width, height, err := ScaledDimensions(test.sourceWidth, test.sourceHeight, test.vertical)
		if err != nil {
			t.Fatalf("ScaledDimensions() error = %v", err)
		}
		if width != test.wantWidth || height != test.wantHeight {
			t.Fatalf("ScaledDimensions(%dx%d, %d) = %dx%d", test.sourceWidth, test.sourceHeight, test.vertical, width, height)
		}
	}
}

func TestBitmapInfoHeaderLayout(t *testing.T) {
	if got := unsafe.Sizeof(bitmapInfoHeader{}); got != 40 {
		t.Fatalf("BITMAPINFOHEADER size = %d, want 40", got)
	}
}

func TestCaptureSmoke(t *testing.T) {
	if os.Getenv("REMOTEDESK_CAPTURE_SMOKE") != "1" {
		t.Skip("set REMOTEDESK_CAPTURE_SMOKE=1 to capture one frame")
	}
	capturer, err := New(480)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	defer capturer.Close()
	frame, err := capturer.Capture()
	if err != nil {
		t.Fatalf("Capture() error = %v", err)
	}
	if !frame.Valid() {
		t.Fatalf("captured frame is invalid: %+v", frame)
	}
	nonzero := false
	for _, value := range frame.BGRA {
		if value != 0 {
			nonzero = true
			break
		}
	}
	if !nonzero {
		t.Fatal("captured frame is entirely black")
	}
}

func BenchmarkCapture720p(b *testing.B) {
	if os.Getenv("REMOTEDESK_CAPTURE_SMOKE") != "1" {
		b.Skip("set REMOTEDESK_CAPTURE_SMOKE=1 to benchmark desktop capture")
	}
	capturer, err := New(720)
	if err != nil {
		b.Fatalf("New() error = %v", err)
	}
	defer capturer.Close()
	b.ResetTimer()
	for range b.N {
		frame, err := capturer.Capture()
		if err != nil {
			b.Fatalf("Capture() error = %v", err)
		}
		if !frame.Valid() {
			b.Fatal("captured frame is invalid")
		}
	}
}

func BenchmarkCaptureInto720p(b *testing.B) {
	if os.Getenv("REMOTEDESK_CAPTURE_SMOKE") != "1" {
		b.Skip("set REMOTEDESK_CAPTURE_SMOKE=1 to benchmark desktop capture")
	}
	capturer, err := New(720)
	if err != nil {
		b.Fatal(err)
	}
	defer capturer.Close()
	var pixels []byte
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		frame, err := capturer.CaptureInto(pixels)
		if err != nil {
			b.Fatal(err)
		}
		pixels = frame.BGRA
	}
}
