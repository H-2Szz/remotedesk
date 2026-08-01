package localstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"remotedesk/internal/securestore"
)

const (
	fileMagic    = "RDS1"
	maxStateSize = 1 << 20
)

type Store struct {
	path      string
	protector securestore.Protector
	mu        sync.Mutex
}

func DefaultPath() (string, error) {
	configDirectory, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDirectory, "RemoteDesk", "state.bin"), nil
}

func NewStore(path string, protector securestore.Protector) (*Store, error) {
	if path == "" {
		return nil, errors.New("local state path is required")
	}
	if protector == nil {
		return nil, errors.New("local state protector is required")
	}
	return &Store{path: path, protector: protector}, nil
}

func (s *Store) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *Store) LoadOrCreate(serverURL string) (State, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, err := s.loadLocked()
	if err == nil {
		return state, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return State{}, false, err
	}
	state, err = New(serverURL)
	if err != nil {
		return State{}, false, err
	}
	if err := s.saveLocked(state); err != nil {
		return State{}, false, err
	}
	return state, true, nil
}

func (s *Store) Save(state State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(state)
}

func (s *Store) loadLocked() (State, error) {
	encoded, err := os.ReadFile(s.path)
	if err != nil {
		return State{}, err
	}
	if len(encoded) <= len(fileMagic) || len(encoded) > maxStateSize || !bytes.Equal(encoded[:len(fileMagic)], []byte(fileMagic)) {
		return State{}, errors.New("invalid local state file")
	}
	plaintext, err := s.protector.Unprotect(encoded[len(fileMagic):])
	if err != nil {
		return State{}, fmt.Errorf("unprotect local state: %w", err)
	}
	if len(plaintext) > maxStateSize {
		return State{}, errors.New("local state is too large")
	}
	var state State
	decoder := json.NewDecoder(bytes.NewReader(plaintext))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return State{}, fmt.Errorf("decode local state: %w", err)
	}
	if err := state.Validate(); err != nil {
		return State{}, fmt.Errorf("validate local state: %w", err)
	}
	return state, nil
}

func (s *Store) saveLocked(state State) error {
	if err := state.Validate(); err != nil {
		return err
	}
	plaintext, err := json.Marshal(state)
	if err != nil {
		return err
	}
	protected, err := s.protector.Protect(plaintext)
	if err != nil {
		return fmt.Errorf("protect local state: %w", err)
	}
	encoded := append([]byte(fileMagic), protected...)
	if len(encoded) > maxStateSize {
		return errors.New("local state is too large")
	}

	directory := filepath.Dir(s.path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(directory, ".state-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(encoded); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, s.path); err != nil {
		return err
	}
	return nil
}
