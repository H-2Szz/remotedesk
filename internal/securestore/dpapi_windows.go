//go:build windows

package securestore

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type UserDPAPI struct{}

func NewUserProtector() Protector {
	return UserDPAPI{}
}

func (UserDPAPI) Protect(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("cannot protect empty data")
	}
	description, err := windows.UTF16PtrFromString("RemoteDesk local state")
	if err != nil {
		return nil, err
	}
	input := dataBlob(plaintext)
	var output windows.DataBlob
	if err := windows.CryptProtectData(
		&input,
		description,
		nil,
		0,
		nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN,
		&output,
	); err != nil {
		return nil, err
	}
	runtime.KeepAlive(plaintext)
	return copyAndFree(output)
}

func (UserDPAPI) Unprotect(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) == 0 {
		return nil, errors.New("cannot unprotect empty data")
	}
	input := dataBlob(ciphertext)
	var output windows.DataBlob
	if err := windows.CryptUnprotectData(
		&input,
		nil,
		nil,
		0,
		nil,
		windows.CRYPTPROTECT_UI_FORBIDDEN,
		&output,
	); err != nil {
		return nil, err
	}
	runtime.KeepAlive(ciphertext)
	return copyAndFree(output)
}

func dataBlob(data []byte) windows.DataBlob {
	return windows.DataBlob{
		Size: uint32(len(data)),
		Data: &data[0],
	}
}

func copyAndFree(blob windows.DataBlob) ([]byte, error) {
	if blob.Data == nil || blob.Size == 0 {
		return nil, errors.New("DPAPI returned empty data")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(blob.Data)))
	result := make([]byte, int(blob.Size))
	copy(result, unsafe.Slice(blob.Data, int(blob.Size)))
	return result, nil
}
