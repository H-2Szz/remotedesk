//go:build !windows || !amd64

package wininput

import (
	"errors"

	"remotedesk/internal/inputproto"
)

type Injector struct{}

func New() (*Injector, error) {
	return nil, errors.New("Windows input injection requires Windows x64")
}

func (i *Injector) HandleMessage([]byte) error {
	return errors.New("Windows input injection requires Windows x64")
}

func (i *Injector) Apply(inputproto.Event) error {
	return errors.New("Windows input injection requires Windows x64")
}
