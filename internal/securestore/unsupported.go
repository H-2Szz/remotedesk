//go:build !windows

package securestore

import "errors"

type unsupportedProtector struct{}

func NewUserProtector() Protector {
	return unsupportedProtector{}
}

func (unsupportedProtector) Protect([]byte) ([]byte, error) {
	return nil, errors.New("local secret protection is only implemented on Windows")
}

func (unsupportedProtector) Unprotect([]byte) ([]byte, error) {
	return nil, errors.New("local secret protection is only implemented on Windows")
}
