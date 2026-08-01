package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const canonicalDeviceIDLength = 16

var (
	ErrInvalidDeviceID  = errors.New("invalid device id")
	ErrInvalidPublicKey = errors.New("invalid public key")
	ErrIdentityMismatch = errors.New("device id does not match public key")
	ErrInvalidSignature = errors.New("invalid signature")
)

func GenerateKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

func DeviceID(publicKey ed25519.PublicKey) (string, error) {
	if len(publicKey) != ed25519.PublicKeySize {
		return "", ErrInvalidPublicKey
	}
	sum := sha256.Sum256(publicKey)
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:10]), nil
}

func NormalizeDeviceID(value string) (string, error) {
	var normalized strings.Builder
	for _, char := range strings.ToUpper(value) {
		if char == '-' || unicode.IsSpace(char) {
			continue
		}
		if (char < 'A' || char > 'Z') && (char < '2' || char > '7') {
			return "", ErrInvalidDeviceID
		}
		normalized.WriteRune(char)
	}

	id := normalized.String()
	if len(id) != canonicalDeviceIDLength {
		return "", ErrInvalidDeviceID
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(id)
	if err != nil || len(decoded) != 10 {
		return "", ErrInvalidDeviceID
	}
	return id, nil
}

func FormatDeviceID(value string) (string, error) {
	id, err := NormalizeDeviceID(value)
	if err != nil {
		return "", err
	}
	return id[0:4] + "-" + id[4:8] + "-" + id[8:12] + "-" + id[12:16], nil
}

func EncodePublicKey(publicKey ed25519.PublicKey) (string, error) {
	if len(publicKey) != ed25519.PublicKeySize {
		return "", ErrInvalidPublicKey
	}
	return base64.RawURLEncoding.EncodeToString(publicKey), nil
}

func DecodePublicKey(encoded string) (ed25519.PublicKey, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return nil, ErrInvalidPublicKey
	}
	return ed25519.PublicKey(decoded), nil
}

func EncodePrivateKey(privateKey ed25519.PrivateKey) (string, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return "", ErrInvalidPublicKey
	}
	return base64.RawURLEncoding.EncodeToString(privateKey), nil
}

func DecodePrivateKey(encoded string) (ed25519.PrivateKey, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) != ed25519.PrivateKeySize {
		return nil, ErrInvalidPublicKey
	}
	return ed25519.PrivateKey(decoded), nil
}

func SignRegistration(privateKey ed25519.PrivateKey, challenge, deviceID string) (string, error) {
	id, err := NormalizeDeviceID(deviceID)
	if err != nil {
		return "", err
	}
	if len(privateKey) != ed25519.PrivateKeySize {
		return "", ErrInvalidPublicKey
	}
	signature := ed25519.Sign(privateKey, registrationBytes(challenge, id))
	return base64.RawURLEncoding.EncodeToString(signature), nil
}

func VerifyRegistration(deviceID, encodedPublicKey, challenge, encodedSignature string) (ed25519.PublicKey, error) {
	id, err := NormalizeDeviceID(deviceID)
	if err != nil {
		return nil, err
	}
	publicKey, err := DecodePublicKey(encodedPublicKey)
	if err != nil {
		return nil, err
	}
	derivedID, err := DeviceID(publicKey)
	if err != nil {
		return nil, err
	}
	if derivedID != id {
		return nil, ErrIdentityMismatch
	}
	signature, err := decodeSignature(encodedSignature)
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(publicKey, registrationBytes(challenge, id), signature) {
		return nil, ErrInvalidSignature
	}
	return publicKey, nil
}

func SignSignal(privateKey ed25519.PrivateKey, sessionID, kind string, sequence uint64, data []byte) (string, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return "", ErrInvalidPublicKey
	}
	signature := ed25519.Sign(privateKey, signalBytes(sessionID, kind, sequence, data))
	return base64.RawURLEncoding.EncodeToString(signature), nil
}

func VerifySignal(publicKey ed25519.PublicKey, sessionID, kind string, sequence uint64, data []byte, encodedSignature string) error {
	if len(publicKey) != ed25519.PublicKeySize {
		return ErrInvalidPublicKey
	}
	signature, err := decodeSignature(encodedSignature)
	if err != nil {
		return err
	}
	if !ed25519.Verify(publicKey, signalBytes(sessionID, kind, sequence, data), signature) {
		return ErrInvalidSignature
	}
	return nil
}

func registrationBytes(challenge, deviceID string) []byte {
	return []byte("remotedesk-registration-v1\n" + challenge + "\n" + deviceID)
}

func signalBytes(sessionID, kind string, sequence uint64, data []byte) []byte {
	digest := sha256.Sum256(data)
	return []byte(fmt.Sprintf(
		"remotedesk-signal-v1\n%s\n%s\n%s\n%s",
		sessionID,
		kind,
		strconv.FormatUint(sequence, 10),
		base64.RawURLEncoding.EncodeToString(digest[:]),
	))
}

func decodeSignature(encoded string) ([]byte, error) {
	signature, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(signature) != ed25519.SignatureSize {
		return nil, ErrInvalidSignature
	}
	return signature, nil
}
