//go:build !windows || !amd64

package mfencoder

import (
	"context"
	"errors"
)

type Encoder struct{}

func New(Config) (*Encoder, error) {
	return nil, errors.New("Media Foundation H.264 encoding requires Windows amd64")
}

func (e *Encoder) Encode(context.Context, []byte) ([]Sample, error) {
	return nil, errors.New("Media Foundation H.264 encoding requires Windows amd64")
}

func (e *Encoder) Close() error {
	return nil
}
