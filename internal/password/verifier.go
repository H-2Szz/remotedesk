package password

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	defaultTime    uint32 = 3
	defaultMemory  uint32 = 64 * 1024
	defaultThreads uint8  = 4
	defaultKeyLen  uint32 = 32
	saltLength            = 16
)

var (
	ErrPasswordTooShort = errors.New("password must contain at least 8 characters")
	ErrPasswordTooLong  = errors.New("password must contain at most 128 characters")
	ErrInvalidEncoding  = errors.New("invalid password verifier encoding")
)

func ValidateNewPassword(value string) error {
	if !utf8.ValidString(value) {
		return ErrInvalidEncoding
	}
	length := utf8.RuneCountInString(value)
	if length < 8 {
		return ErrPasswordTooShort
	}
	if length > 128 {
		return ErrPasswordTooLong
	}
	return nil
}

func Hash(value string) (string, error) {
	if err := ValidateNewPassword(value); err != nil {
		return "", err
	}
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	derived := argon2.IDKey([]byte(value), salt, defaultTime, defaultMemory, defaultThreads, defaultKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		defaultMemory,
		defaultTime,
		defaultThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(derived),
	), nil
}

func Verify(encoded, candidate string) (bool, error) {
	parameters, salt, expected, err := parse(encoded)
	if err != nil {
		return false, err
	}
	if !utf8.ValidString(candidate) || len(candidate) > 1024 {
		return false, nil
	}
	actual := argon2.IDKey(
		[]byte(candidate),
		salt,
		parameters.time,
		parameters.memory,
		parameters.threads,
		uint32(len(expected)),
	)
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}

type params struct {
	memory  uint32
	time    uint32
	threads uint8
}

type ProofChallenge struct {
	Version int    `json:"version"`
	Nonce   string `json:"nonce"`
	Salt    string `json:"salt"`
	Memory  uint32 `json:"memory"`
	Time    uint32 `json:"time"`
	Threads uint8  `json:"threads"`
}

func NewProofChallenge(encodedVerifier string) (ProofChallenge, error) {
	parameters, salt, _, err := parse(encodedVerifier)
	if err != nil {
		return ProofChallenge{}, err
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return ProofChallenge{}, err
	}
	return ProofChallenge{
		Version: 1,
		Nonce:   base64.RawURLEncoding.EncodeToString(nonce),
		Salt:    base64.RawStdEncoding.EncodeToString(salt),
		Memory:  parameters.memory,
		Time:    parameters.time,
		Threads: parameters.threads,
	}, nil
}

func CreateProof(candidate string, challenge ProofChallenge, binding string) (string, error) {
	salt, err := validateProofChallenge(challenge, binding)
	if err != nil {
		return "", err
	}
	if !utf8.ValidString(candidate) || len(candidate) > 1024 {
		return "", errors.New("invalid password candidate")
	}
	key := argon2.IDKey([]byte(candidate), salt, challenge.Time, challenge.Memory, challenge.Threads, defaultKeyLen)
	defer clear(key)
	proof := proofBytes(key, challenge.Nonce, binding)
	return base64.RawURLEncoding.EncodeToString(proof), nil
}

func VerifyProof(encodedVerifier string, challenge ProofChallenge, binding, encodedProof string) (bool, error) {
	parameters, storedSalt, storedKey, err := parse(encodedVerifier)
	if err != nil {
		return false, err
	}
	challengeSalt, err := validateProofChallenge(challenge, binding)
	if err != nil {
		return false, err
	}
	if challenge.Memory != parameters.memory || challenge.Time != parameters.time || challenge.Threads != parameters.threads || !hmac.Equal(challengeSalt, storedSalt) {
		return false, ErrInvalidEncoding
	}
	providedProof, err := base64.RawURLEncoding.DecodeString(encodedProof)
	if err != nil || len(providedProof) != sha256.Size {
		return false, ErrInvalidEncoding
	}
	expectedProof := proofBytes(storedKey, challenge.Nonce, binding)
	return hmac.Equal(providedProof, expectedProof), nil
}

func validateProofChallenge(challenge ProofChallenge, binding string) ([]byte, error) {
	if challenge.Version != 1 || binding == "" || len(binding) > 512 {
		return nil, ErrInvalidEncoding
	}
	nonce, err := base64.RawURLEncoding.DecodeString(challenge.Nonce)
	if err != nil || len(nonce) != 32 {
		return nil, ErrInvalidEncoding
	}
	if challenge.Memory < 8*1024 || challenge.Memory > 256*1024 || challenge.Time < 1 || challenge.Time > 10 || challenge.Threads < 1 || challenge.Threads > 16 {
		return nil, ErrInvalidEncoding
	}
	salt, err := base64.RawStdEncoding.DecodeString(challenge.Salt)
	if err != nil || len(salt) < 16 || len(salt) > 64 {
		return nil, ErrInvalidEncoding
	}
	return salt, nil
}

func proofBytes(key []byte, nonce, binding string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("remotedesk-password-proof-v1\n"))
	mac.Write([]byte(nonce))
	mac.Write([]byte("\n"))
	mac.Write([]byte(binding))
	return mac.Sum(nil)
}

func parse(encoded string) (params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return params{}, nil, nil, ErrInvalidEncoding
	}
	values := strings.Split(parts[3], ",")
	if len(values) != 3 {
		return params{}, nil, nil, ErrInvalidEncoding
	}
	memory, err := parseUintParameter(values[0], "m=", 8*1024, 256*1024, 32)
	if err != nil {
		return params{}, nil, nil, err
	}
	timeCost, err := parseUintParameter(values[1], "t=", 1, 10, 32)
	if err != nil {
		return params{}, nil, nil, err
	}
	threads, err := parseUintParameter(values[2], "p=", 1, 16, 8)
	if err != nil {
		return params{}, nil, nil, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 16 || len(salt) > 64 {
		return params{}, nil, nil, ErrInvalidEncoding
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) != int(defaultKeyLen) {
		return params{}, nil, nil, ErrInvalidEncoding
	}
	return params{memory: uint32(memory), time: uint32(timeCost), threads: uint8(threads)}, salt, key, nil
}

func parseUintParameter(value, prefix string, minimum, maximum uint64, bitSize int) (uint64, error) {
	if !strings.HasPrefix(value, prefix) {
		return 0, ErrInvalidEncoding
	}
	parsed, err := strconv.ParseUint(strings.TrimPrefix(value, prefix), 10, bitSize)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, ErrInvalidEncoding
	}
	return parsed, nil
}
