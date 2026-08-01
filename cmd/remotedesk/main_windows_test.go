//go:build windows

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"remotedesk/internal/capture"
)

type fakeFrameCapturer struct{}

func (fakeFrameCapturer) CaptureInto(buffer []byte) (capture.Frame, error) {
	if cap(buffer) < 16 {
		buffer = make([]byte, 16)
	} else {
		buffer = buffer[:16]
	}
	return capture.Frame{Width: 2, Height: 2, Stride: 8, BGRA: buffer}, nil
}

func TestNormalizeServerURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "domain default", input: "remote.example.com", want: "wss://remote.example.com/v1/ws"},
		{name: "https converted", input: "https://remote.example.com", want: "wss://remote.example.com/v1/ws"},
		{name: "development websocket", input: "ws://127.0.0.1:8080/v1/ws", want: "ws://127.0.0.1:8080/v1/ws"},
		{name: "custom path", input: "wss://remote.example.com/socket", want: "wss://remote.example.com/socket"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normalizeServerURL(test.input)
			if err != nil {
				t.Fatalf("normalizeServerURL() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("normalizeServerURL() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestNormalizeServerURLRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "ftp://remote.example.com", "wss:///v1/ws", "wss://user:password@remote.example.com/v1/ws"} {
		if _, err := normalizeServerURL(value); err == nil {
			t.Fatalf("normalizeServerURL(%q) succeeded, want error", value)
		}
	}
}

func TestCaptureFramesReusesBuffersAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	available := make(chan []byte, 3)
	for range 3 {
		available <- nil
	}
	frames := make(chan capture.Frame, 2)
	result := make(chan error, 1)
	go captureFrames(ctx, fakeFrameCapturer{}, 30, available, frames, result)

	for range 3 {
		select {
		case frame := <-frames:
			if !frame.Valid() {
				t.Fatal("capture pipeline returned invalid frame")
			}
			available <- frame.BGRA
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for captured frame")
		}
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("capture result = %v, want context canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("capture producer did not stop after cancellation")
	}
}

func TestQueueLatestFrameDropsStaleFrame(t *testing.T) {
	ctx := context.Background()
	frames := make(chan capture.Frame, 1)
	available := make(chan []byte, 2)
	stale := capture.Frame{Width: 2, Height: 2, Stride: 8, BGRA: []byte{1}}
	latest := capture.Frame{Width: 2, Height: 2, Stride: 8, BGRA: []byte{2}}
	frames <- stale

	if !queueLatestFrame(ctx, frames, available, latest) {
		t.Fatal("queueLatestFrame() rejected a frame with an active context")
	}
	if got := <-frames; got.BGRA[0] != 2 {
		t.Fatalf("queued frame marker = %d, want latest marker 2", got.BGRA[0])
	}
	if got := <-available; got[0] != 1 {
		t.Fatalf("recycled frame marker = %d, want stale marker 1", got[0])
	}
}
