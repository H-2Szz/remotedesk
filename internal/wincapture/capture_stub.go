//go:build !windows

package wincapture

import (
	"context"
	"errors"

	"remotedesk/internal/capture"
)

type Capturer struct{}

func New(int) (*Capturer, error) {
	return nil, errors.New("screen capture requires Windows")
}

func (c *Capturer) Dimensions() (int, int) {
	return 0, 0
}

func (c *Capturer) Capture() (capture.Frame, error) {
	return capture.Frame{}, errors.New("screen capture requires Windows")
}

func (c *Capturer) CaptureInto([]byte) (capture.Frame, error) {
	return capture.Frame{}, errors.New("screen capture requires Windows")
}

func (c *Capturer) Run(context.Context, int, func(capture.Frame) error) error {
	return errors.New("screen capture requires Windows")
}

func (c *Capturer) Close() error {
	return nil
}

func ScaledDimensions(sourceWidth, sourceHeight, verticalPixels int) (int, int, error) {
	return 0, 0, errors.New("screen capture requires Windows")
}
