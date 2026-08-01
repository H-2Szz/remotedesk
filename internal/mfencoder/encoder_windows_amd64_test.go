//go:build windows && amd64

package mfencoder

import (
	"context"
	"os"
	"testing"
	"time"
	"unsafe"

	"remotedesk/internal/capture"
	"remotedesk/internal/video"
	"remotedesk/internal/wincapture"
)

func TestOutputDataBufferLayout(t *testing.T) {
	if got := unsafeSizeofOutputDataBuffer(); got != 32 {
		t.Fatalf("MFT_OUTPUT_DATA_BUFFER size = %d, want 32", got)
	}
}

func unsafeSizeofOutputDataBuffer() uintptr {
	return unsafe.Sizeof(mftOutputDataBuffer{})
}

func TestMediaFoundationH264Smoke(t *testing.T) {
	if os.Getenv("REMOTEDESK_ENCODER_SMOKE") != "1" {
		t.Skip("set REMOTEDESK_ENCODER_SMOKE=1 to capture and encode desktop frames")
	}
	capturer, err := wincapture.New(480)
	if err != nil {
		t.Fatal(err)
	}
	defer capturer.Close()
	width, height := capturer.Dimensions()
	encoder, err := New(Config{Width: width, Height: height, FPS: 30, Bitrate: DefaultBitrate(height)})
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()

	var nv12 []byte
	encodedSamples := 0
	encodedBytes := 0
	inputFrames := 0
	for i := 0; i < 30 && encodedSamples == 0; i++ {
		inputFrames++
		frame, err := capturer.Capture()
		if err != nil {
			t.Fatal(err)
		}
		nv12, err = video.BGRAtoNV12(nv12, frame)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		samples, err := encoder.Encode(ctx, nv12)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		for _, sample := range samples {
			if !hasAnnexBStartCode(sample.Data) {
				t.Fatalf("encoded sample is not Annex-B: first bytes %v", sample.Data[:min(8, len(sample.Data))])
			}
			encodedSamples++
			encodedBytes += len(sample.Data)
		}
	}
	if encodedSamples == 0 || encodedBytes == 0 {
		t.Fatal("encoder produced no H.264 data after 30 input frames")
	}
	t.Logf("first H.264 output after %d input frame(s): %d sample(s), %d bytes", inputFrames, encodedSamples, encodedBytes)
}

func BenchmarkCaptureConvertEncode720p(b *testing.B) {
	benchmarkCaptureConvertEncode(b, 720)
}

func BenchmarkCaptureConvertEncode1080p(b *testing.B) {
	benchmarkCaptureConvertEncode(b, 1080)
}

func BenchmarkPipelinedCaptureConvertEncode720p(b *testing.B) {
	benchmarkPipelinedCaptureConvertEncode(b, 720)
}

func BenchmarkPipelinedCaptureConvertEncode1080p(b *testing.B) {
	benchmarkPipelinedCaptureConvertEncode(b, 1080)
}

func benchmarkCaptureConvertEncode(b *testing.B, verticalPixels int) {
	b.Helper()
	if os.Getenv("REMOTEDESK_ENCODER_SMOKE") != "1" {
		b.Skip("set REMOTEDESK_ENCODER_SMOKE=1 to benchmark the desktop video pipeline")
	}
	capturer, err := wincapture.New(verticalPixels)
	if err != nil {
		b.Fatal(err)
	}
	defer capturer.Close()
	width, height := capturer.Dimensions()
	encoder, err := New(Config{Width: width, Height: height, FPS: 30, Bitrate: DefaultBitrate(height)})
	if err != nil {
		b.Fatal(err)
	}
	defer encoder.Close()
	var pixels, nv12 []byte
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		frame, err := capturer.CaptureInto(pixels)
		if err != nil {
			b.Fatal(err)
		}
		pixels = frame.BGRA
		nv12, err = video.BGRAtoNV12(nv12, frame)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := encoder.Encode(context.Background(), nv12); err != nil {
			b.Fatal(err)
		}
	}
}

func benchmarkPipelinedCaptureConvertEncode(b *testing.B, verticalPixels int) {
	b.Helper()
	if os.Getenv("REMOTEDESK_ENCODER_SMOKE") != "1" {
		b.Skip("set REMOTEDESK_ENCODER_SMOKE=1 to benchmark the desktop video pipeline")
	}
	capturer, err := wincapture.New(verticalPixels)
	if err != nil {
		b.Fatal(err)
	}
	defer capturer.Close()
	width, height := capturer.Dimensions()
	encoder, err := New(Config{Width: width, Height: height, FPS: 30, Bitrate: DefaultBitrate(height)})
	if err != nil {
		b.Fatal(err)
	}
	defer encoder.Close()
	type capturedResult struct {
		frame capture.Frame
		err   error
	}
	frames := make(chan capturedResult, 2)
	buffers := make(chan []byte, 3)
	for range 3 {
		buffers <- nil
	}
	b.ReportAllocs()
	b.ResetTimer()
	go func() {
		defer close(frames)
		for range b.N {
			buffer := <-buffers
			frame, captureErr := capturer.CaptureInto(buffer)
			frames <- capturedResult{frame: frame, err: captureErr}
			if captureErr != nil {
				return
			}
		}
	}()
	var nv12 []byte
	for captured := range frames {
		if captured.err != nil {
			b.Fatal(captured.err)
		}
		nv12, err = video.BGRAtoNV12(nv12, captured.frame)
		buffers <- captured.frame.BGRA
		if err != nil {
			b.Fatal(err)
		}
		if _, err := encoder.Encode(context.Background(), nv12); err != nil {
			b.Fatal(err)
		}
	}
}
