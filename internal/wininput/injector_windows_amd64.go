//go:build windows && amd64

package wininput

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"remotedesk/internal/inputproto"
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseEventMove        = 0x0001
	mouseEventLeftDown    = 0x0002
	mouseEventLeftUp      = 0x0004
	mouseEventRightDown   = 0x0008
	mouseEventRightUp     = 0x0010
	mouseEventMiddleDown  = 0x0020
	mouseEventMiddleUp    = 0x0040
	mouseEventXDown       = 0x0080
	mouseEventXUp         = 0x0100
	mouseEventWheel       = 0x0800
	mouseEventHWheel      = 0x1000
	mouseEventAbsolute    = 0x8000

	keyEventExtended = 0x0001
	keyEventKeyUp    = 0x0002
	keyEventScanCode = 0x0008
)

var sendInputProc = windows.NewLazySystemDLL("user32.dll").NewProc("SendInput")

type Injector struct{}

type nativeInput struct {
	Type uint32
	_    uint32
	Data [32]byte
}

type nativeMouseInput struct {
	DX        int32
	DY        int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
}

type nativeKeyboardInput struct {
	VirtualKey uint16
	ScanCode   uint16
	Flags      uint32
	Time       uint32
	_          uint32
	ExtraInfo  uintptr
}

func New() (*Injector, error) {
	if unsafe.Sizeof(nativeInput{}) != 40 || unsafe.Sizeof(nativeMouseInput{}) != 32 || unsafe.Sizeof(nativeKeyboardInput{}) != 24 {
		return nil, errors.New("unexpected Windows INPUT structure layout")
	}
	if err := sendInputProc.Find(); err != nil {
		return nil, err
	}
	return &Injector{}, nil
}

func (i *Injector) HandleMessage(data []byte) error {
	event, err := inputproto.Decode(data)
	if err != nil {
		return err
	}
	return i.Apply(event)
}

func (i *Injector) Apply(event inputproto.Event) error {
	var value nativeInput
	switch event.Kind {
	case inputproto.KindMouseMove:
		value = mouseNative(nativeMouseInput{
			DX:    int32(event.MouseMove.X),
			DY:    int32(event.MouseMove.Y),
			Flags: mouseEventMove | mouseEventAbsolute,
		})
	case inputproto.KindMouseButton:
		flags, mouseData, err := mouseButtonFlags(event.MouseButton)
		if err != nil {
			return err
		}
		value = mouseNative(nativeMouseInput{Flags: flags, MouseData: mouseData})
	case inputproto.KindMouseWheel:
		flags := uint32(mouseEventWheel)
		if event.MouseWheel.Horizontal {
			flags = mouseEventHWheel
		}
		value = mouseNative(nativeMouseInput{Flags: flags, MouseData: uint32(event.MouseWheel.Delta)})
	case inputproto.KindKey:
		flags := uint32(keyEventScanCode)
		if event.Key.Extended {
			flags |= keyEventExtended
		}
		if !event.Key.Pressed {
			flags |= keyEventKeyUp
		}
		value = keyboardNative(nativeKeyboardInput{ScanCode: event.Key.ScanCode, Flags: flags})
	default:
		return errors.New("unsupported input event")
	}
	return sendNativeInputs([]nativeInput{value})
}

func mouseNative(value nativeMouseInput) nativeInput {
	result := nativeInput{Type: inputMouse}
	*(*nativeMouseInput)(unsafe.Pointer(&result.Data[0])) = value
	return result
}

func keyboardNative(value nativeKeyboardInput) nativeInput {
	result := nativeInput{Type: inputKeyboard}
	*(*nativeKeyboardInput)(unsafe.Pointer(&result.Data[0])) = value
	return result
}

func mouseButtonFlags(event inputproto.MouseButtonEvent) (uint32, uint32, error) {
	switch event.Button {
	case inputproto.MouseButtonLeft:
		if event.Pressed {
			return mouseEventLeftDown, 0, nil
		}
		return mouseEventLeftUp, 0, nil
	case inputproto.MouseButtonRight:
		if event.Pressed {
			return mouseEventRightDown, 0, nil
		}
		return mouseEventRightUp, 0, nil
	case inputproto.MouseButtonMiddle:
		if event.Pressed {
			return mouseEventMiddleDown, 0, nil
		}
		return mouseEventMiddleUp, 0, nil
	case inputproto.MouseButtonX1, inputproto.MouseButtonX2:
		mouseData := uint32(1)
		if event.Button == inputproto.MouseButtonX2 {
			mouseData = 2
		}
		if event.Pressed {
			return mouseEventXDown, mouseData, nil
		}
		return mouseEventXUp, mouseData, nil
	default:
		return 0, 0, errors.New("unsupported mouse button")
	}
}

func sendNativeInputs(values []nativeInput) error {
	if len(values) == 0 {
		return nil
	}
	inserted, _, callErr := sendInputProc.Call(
		uintptr(len(values)),
		uintptr(unsafe.Pointer(&values[0])),
		unsafe.Sizeof(values[0]),
	)
	runtime.KeepAlive(values)
	if inserted != uintptr(len(values)) {
		if callErr != nil && callErr != windows.ERROR_SUCCESS {
			return callErr
		}
		return fmt.Errorf("SendInput inserted %d of %d events", inserted, len(values))
	}
	return nil
}
