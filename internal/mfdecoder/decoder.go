package mfdecoder

import (
	"errors"
	"time"
)

type Config struct {
	Width  int
	Height int
	FPS    int
}

type Frame struct {
	Width    int
	Height   int
	Stride   int
	NV12     []byte
	Duration time.Duration
}

func (c Config) Validate() error {
	if c.Width <= 0 || c.Height <= 0 || c.Width%2 != 0 || c.Height%2 != 0 {
		return errors.New("decoder dimensions must be positive and even")
	}
	if c.FPS != 15 && c.FPS != 30 {
		return errors.New("decoder frame rate must be 15 or 30 FPS")
	}
	return nil
}

func (f Frame) Valid() bool {
	return f.Width > 0 && f.Height > 0 && f.Stride >= f.Width && f.Stride%2 == 0 && len(f.NV12) >= f.Stride*f.Height*3/2
}

func inferNV12Stride(size, height int) int {
	if size <= 0 || height <= 0 || (size*2)%(height*3) != 0 {
		return 0
	}
	stride := size * 2 / (height * 3)
	if stride%2 != 0 {
		return 0
	}
	return stride
}
