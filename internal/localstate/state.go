package localstate

import (
	"crypto/ed25519"
	"errors"
	"net/url"

	"remotedesk/internal/identity"
	"remotedesk/internal/password"
)

const SchemaVersion = 1

type Resolution string

const (
	Resolution480p  Resolution = "480p"
	Resolution720p  Resolution = "720p"
	Resolution1080p Resolution = "1080p"
)

type Quality struct {
	Resolution Resolution `json:"resolution"`
	FPS        int        `json:"fps"`
}

type State struct {
	SchemaVersion     int     `json:"schemaVersion"`
	ServerURL         string  `json:"serverUrl"`
	PrivateKey        string  `json:"privateKey"`
	PasswordVerifier  string  `json:"passwordVerifier,omitempty"`
	Quality           Quality `json:"quality"`
	AcceptConnections bool    `json:"acceptConnections"`
	LastTargetID      string  `json:"lastTargetId,omitempty"`
}

func New(serverURL string) (State, error) {
	_, privateKey, err := identity.GenerateKeyPair()
	if err != nil {
		return State{}, err
	}
	privateKeyText, err := identity.EncodePrivateKey(privateKey)
	if err != nil {
		return State{}, err
	}
	state := State{
		SchemaVersion: SchemaVersion,
		ServerURL:     serverURL,
		PrivateKey:    privateKeyText,
		Quality: Quality{
			Resolution: Resolution720p,
			FPS:        30,
		},
		AcceptConnections: false,
	}
	if err := state.Validate(); err != nil {
		return State{}, err
	}
	return state, nil
}

func (s State) Validate() error {
	if s.SchemaVersion != SchemaVersion {
		return errors.New("unsupported local state schema")
	}
	parsedURL, err := url.Parse(s.ServerURL)
	if err != nil || (parsedURL.Scheme != "ws" && parsedURL.Scheme != "wss") || parsedURL.Host == "" {
		return errors.New("server URL must use ws or wss and include a host")
	}
	if _, _, err := s.Identity(); err != nil {
		return err
	}
	if s.Quality.Resolution != Resolution480p && s.Quality.Resolution != Resolution720p && s.Quality.Resolution != Resolution1080p {
		return errors.New("unsupported resolution")
	}
	if s.Quality.FPS != 15 && s.Quality.FPS != 30 {
		return errors.New("unsupported frame rate")
	}
	if s.LastTargetID != "" {
		if _, err := identity.NormalizeDeviceID(s.LastTargetID); err != nil {
			return errors.New("invalid last target device id")
		}
	}
	return nil
}

func (s State) Identity() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	privateKey, err := identity.DecodePrivateKey(s.PrivateKey)
	if err != nil {
		return nil, nil, err
	}
	publicKey, ok := privateKey.Public().(ed25519.PublicKey)
	if !ok {
		return nil, nil, errors.New("invalid Ed25519 private key")
	}
	return publicKey, privateKey, nil
}

func (s State) DeviceID() (string, error) {
	publicKey, _, err := s.Identity()
	if err != nil {
		return "", err
	}
	return identity.DeviceID(publicKey)
}

func (s *State) SetPassword(value string) error {
	verifier, err := password.Hash(value)
	if err != nil {
		return err
	}
	s.PasswordVerifier = verifier
	s.AcceptConnections = true
	return nil
}

func (s State) VerifyPassword(candidate string) (bool, error) {
	if s.PasswordVerifier == "" {
		return false, errors.New("remote access password is not configured")
	}
	return password.Verify(s.PasswordVerifier, candidate)
}
