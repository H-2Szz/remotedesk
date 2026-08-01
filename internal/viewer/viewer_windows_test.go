//go:build windows

package viewer

import (
	"os"
	"testing"
	"time"

	"remotedesk/internal/capture"
)

func TestFitRect(t *testing.T) {
	x, y, width, height := fitRect(1000, 1000, 1920, 1080)
	if x != 0 || y != 219 || width != 1000 || height != 562 {
		t.Fatalf("fitRect() = %d,%d %dx%d", x, y, width, height)
	}
}

func TestInitialWindowSizeWithinWorkArea(t *testing.T) {
	width, height := initialWindowSizeWithin(1280, 720, 1200, 650)
	if width != 1155 || height != 650 {
		t.Fatalf("initialWindowSizeWithin() = %dx%d", width, height)
	}

	width, height = initialWindowSizeWithin(640, 480, 1200, 650)
	if width != 640 || height != 480 {
		t.Fatalf("initialWindowSizeWithin() unexpectedly enlarged source to %dx%d", width, height)
	}

	width, height = initialWindowSizeWithin(1920, 1080, 2560, 1400)
	if width != 1920 || height != 1080 {
		t.Fatalf("initialWindowSizeWithin() reduced a 1080p source despite sufficient space: %dx%d", width, height)
	}
}

func TestViewerSmoke(t *testing.T) {
	if os.Getenv("REMOTEDESK_VIEWER_SMOKE") != "1" {
		t.Skip("set REMOTEDESK_VIEWER_SMOKE=1 to open a short-lived viewer window")
	}
	viewer, err := New(Config{Width: 640, Height: 480, Title: "RemoteDesk viewer smoke", OnInput: func([]byte) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	frame := capture.Frame{Width: 640, Height: 480, Stride: 640 * 4, BGRA: make([]byte, 640*480*4)}
	for y := 0; y < frame.Height; y++ {
		for x := 0; x < frame.Width; x++ {
			offset := (y*frame.Width + x) * 4
			frame.BGRA[offset] = byte(x * 255 / frame.Width)
			frame.BGRA[offset+1] = byte(y * 255 / frame.Height)
			frame.BGRA[offset+2] = 96
			frame.BGRA[offset+3] = 255
		}
	}
	if err := viewer.Show(frame); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if err := viewer.Close(); err != nil {
		t.Fatal(err)
	}
}
