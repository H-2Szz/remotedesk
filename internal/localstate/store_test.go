package localstate

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type reversibleProtector struct{}

func (reversibleProtector) Protect(value []byte) ([]byte, error) {
	result := append([]byte(nil), value...)
	for index := range result {
		result[index] ^= 0xA5
	}
	return result, nil
}

func (reversibleProtector) Unprotect(value []byte) ([]byte, error) {
	return reversibleProtector{}.Protect(value)
}

func TestStoreCreatesAndPreservesIdentityAndSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.bin")
	store, err := NewStore(path, reversibleProtector{})
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	state, created, err := store.LoadOrCreate("ws://127.0.0.1:8080/v1/ws")
	if err != nil || !created {
		t.Fatalf("LoadOrCreate() = created %v, error %v; want true, nil", created, err)
	}
	deviceID, err := state.DeviceID()
	if err != nil {
		t.Fatalf("DeviceID() error = %v", err)
	}
	if err := state.SetPassword("correct horse battery staple"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	if !state.AcceptConnections {
		t.Fatal("SetPassword() did not enable incoming connections")
	}
	state.Quality = Quality{Resolution: Resolution1080p, FPS: 15}
	if err := store.Save(state); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	loaded, created, err := store.LoadOrCreate("wss://ignored.example/v1/ws")
	if err != nil || created {
		t.Fatalf("second LoadOrCreate() = created %v, error %v; want false, nil", created, err)
	}
	loadedDeviceID, _ := loaded.DeviceID()
	if loadedDeviceID != deviceID {
		t.Fatalf("loaded device ID = %q, want %q", loadedDeviceID, deviceID)
	}
	if loaded.Quality.Resolution != Resolution1080p || loaded.Quality.FPS != 15 {
		t.Fatalf("loaded quality = %+v", loaded.Quality)
	}
	matched, err := loaded.VerifyPassword("correct horse battery staple")
	if err != nil || !matched {
		t.Fatalf("VerifyPassword() = %v, %v; want true, nil", matched, err)
	}

	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if bytes.Contains(onDisk, []byte("correct horse battery staple")) || bytes.Contains(onDisk, []byte(loaded.PrivateKey)) {
		t.Fatal("state file contains sensitive plaintext")
	}
}

func TestStateValidationRejectsUnsupportedQuality(t *testing.T) {
	state, err := New("wss://server.example/v1/ws")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	state.Quality.FPS = 60
	if err := state.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want unsupported frame rate")
	}
}
