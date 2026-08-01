//go:build !windows

package viewer

import (
	"errors"

	"remotedesk/internal/capture"
)

type Config struct {
	Width   int
	Height  int
	Title   string
	OnInput func([]byte) error
}

type Viewer struct{}

func New(Config) (*Viewer, error) { return nil, errors.New("remote desktop viewer requires Windows") }
func (v *Viewer) Show(capture.Frame) error {
	return errors.New("remote desktop viewer requires Windows")
}
func (v *Viewer) ShowNV12(int, int, int, []byte) error {
	return errors.New("remote desktop viewer requires Windows")
}
func (v *Viewer) Done() <-chan struct{} { done := make(chan struct{}); close(done); return done }
func (v *Viewer) Errors() <-chan error  { return nil }
func (v *Viewer) Close() error          { return nil }
