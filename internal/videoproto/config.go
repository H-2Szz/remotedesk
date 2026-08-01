package videoproto

import (
	"errors"

	"remotedesk/internal/controlproto"
)

type Config struct {
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	FPS         int    `json:"fps"`
	ColorMatrix string `json:"colorMatrix,omitempty"`
}

const (
	ColorMatrixBT601Limited = "bt601-limited"
	ColorMatrixBT709Limited = "bt709-limited"
)

func (c Config) Validate() error {
	if c.Width < 2 || c.Width > 7680 || c.Width%2 != 0 {
		return errors.New("video width must be even and between 2 and 7680")
	}
	if c.Height < 2 || c.Height > 4320 || c.Height%2 != 0 {
		return errors.New("video height must be even and between 2 and 4320")
	}
	if c.FPS != 15 && c.FPS != 30 {
		return errors.New("video frame rate must be 15 or 30 FPS")
	}
	if c.ColorMatrix != "" && c.ColorMatrix != ColorMatrixBT601Limited && c.ColorMatrix != ColorMatrixBT709Limited {
		return errors.New("video color matrix is unsupported")
	}
	return nil
}

func Encode(config Config) ([]byte, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return controlproto.Encode(controlproto.TypeVideoConfig, config)
}

func Decode(data []byte) (Config, error) {
	envelope, err := controlproto.Decode(data)
	if err != nil {
		return Config{}, err
	}
	if envelope.Type != controlproto.TypeVideoConfig {
		return Config{}, errors.New("control message is not a video configuration")
	}
	var config Config
	if err := controlproto.DecodePayload(envelope, &config); err != nil {
		return Config{}, err
	}
	if config.ColorMatrix == "" {
		// Clients before color-matrix signaling always encoded BT.601 limited.
		config.ColorMatrix = ColorMatrixBT601Limited
	}
	if err := config.Validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}
