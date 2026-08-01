package videoproto

import (
	"testing"

	"remotedesk/internal/controlproto"
)

func TestConfigRoundTrip(t *testing.T) {
	want := Config{Width: 1280, Height: 720, FPS: 30, ColorMatrix: ColorMatrixBT709Limited}
	encoded, err := Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("Decode(Encode()) = %+v, want %+v", got, want)
	}
}

func TestLegacyConfigDefaultsToBT601(t *testing.T) {
	encoded, err := controlproto.Encode(controlproto.TypeVideoConfig, Config{Width: 1280, Height: 720, FPS: 30})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if got.ColorMatrix != ColorMatrixBT601Limited {
		t.Fatalf("legacy color matrix = %q, want %q", got.ColorMatrix, ColorMatrixBT601Limited)
	}
}

func TestConfigRejectsOddWidth(t *testing.T) {
	if _, err := Encode(Config{Width: 1279, Height: 720, FPS: 30}); err == nil {
		t.Fatal("odd width was accepted")
	}
}
