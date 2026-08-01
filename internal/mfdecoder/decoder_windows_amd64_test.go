//go:build windows && amd64

package mfdecoder

import (
	"context"
	"os"
	"testing"
	"unsafe"

	"remotedesk/internal/mfencoder"
	"remotedesk/internal/video"
	"remotedesk/internal/wincapture"
)

func TestOutputDataBufferLayout(t *testing.T) {
	if got := unsafe.Sizeof(mftOutputDataBuffer{}); got != 32 {
		t.Fatalf("MFT_OUTPUT_DATA_BUFFER size = %d, want 32", got)
	}
}

func TestMediaFoundationH264RoundTripSmoke(t *testing.T) {
	if os.Getenv("REMOTEDESK_DECODER_SMOKE") != "1" {
		t.Skip("set REMOTEDESK_DECODER_SMOKE=1 to capture, encode, and decode desktop frames")
	}
	capturer, err := wincapture.New(480)
	if err != nil {
		t.Fatal(err)
	}
	defer capturer.Close()
	width, height := capturer.Dimensions()
	encoder, err := mfencoder.New(mfencoder.Config{Width: width, Height: height, FPS: 30, Bitrate: mfencoder.DefaultBitrate(height)})
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	decoder, err := New(Config{Width: width, Height: height, FPS: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer decoder.Close()

	var nv12, bgra []byte
	decodedFrames := 0
	for i := 0; i < 60 && decodedFrames == 0; i++ {
		captured, err := capturer.Capture()
		if err != nil {
			t.Fatal(err)
		}
		nv12, err = video.BGRAtoNV12(nv12, captured)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := encoder.Encode(context.Background(), nv12)
		if err != nil {
			t.Fatal(err)
		}
		for _, sample := range encoded {
			decoded, err := decoder.Decode(context.Background(), sample.Data, sample.Duration)
			if err != nil {
				t.Fatal(err)
			}
			for _, frame := range decoded {
				if !frame.Valid() {
					t.Fatal("decoder returned an invalid NV12 frame")
				}
				converted, err := video.NV12ToBGRA(bgra, frame.Width, frame.Height, frame.Stride, frame.NV12)
				if err != nil {
					t.Fatal(err)
				}
				bgra = converted.BGRA
				decodedFrames++
			}
		}
	}
	if decodedFrames == 0 {
		t.Fatal("decoder produced no frame after 60 inputs")
	}
	t.Logf("decoded %d frame(s) at %dx%d", decodedFrames, width, height)
}
