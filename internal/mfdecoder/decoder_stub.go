//go:build !windows || !amd64

package mfdecoder

import (
	"context"
	"errors"
	"time"
)

type Decoder struct{}

func New(Config) (*Decoder, error) {
	return nil, errors.New("Media Foundation H.264 decoding requires Windows amd64")
}

func (d *Decoder) Decode(context.Context, []byte, time.Duration) ([]Frame, error) {
	return nil, errors.New("Media Foundation H.264 decoding requires Windows amd64")
}

func (d *Decoder) Close() error { return nil }
