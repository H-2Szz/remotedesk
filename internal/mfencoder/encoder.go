package mfencoder

import (
	"errors"
	"time"
)

type Config struct {
	Width   int
	Height  int
	FPS     int
	Bitrate int
}

type Sample struct {
	Data     []byte
	Duration time.Duration
}

func (c Config) Validate() error {
	if c.Width <= 0 || c.Height <= 0 || c.Width%2 != 0 || c.Height%2 != 0 {
		return errors.New("encoder dimensions must be positive and even")
	}
	if c.FPS != 15 && c.FPS != 30 {
		return errors.New("encoder frame rate must be 15 or 30 FPS")
	}
	if c.Bitrate < 100_000 || c.Bitrate > 50_000_000 {
		return errors.New("encoder bitrate must be between 100 Kbit/s and 50 Mbit/s")
	}
	return nil
}

func DefaultBitrate(height int) int {
	switch {
	case height <= 480:
		return 1_500_000
	case height < 720:
		return 1_500_000 + (height-480)*2_000_000/240
	case height == 720:
		return 3_500_000
	case height < 1080:
		return 3_500_000 + (height-720)*2_500_000/360
	default:
		return 6_000_000
	}
}
