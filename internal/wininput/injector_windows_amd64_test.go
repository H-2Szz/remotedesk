//go:build windows && amd64

package wininput

import (
	"testing"
	"unsafe"

	"remotedesk/internal/inputproto"
)

func TestWindowsInputStructureLayout(t *testing.T) {
	if got := unsafe.Sizeof(nativeInput{}); got != 40 {
		t.Fatalf("INPUT size = %d, want 40", got)
	}
	if got := unsafe.Sizeof(nativeMouseInput{}); got != 32 {
		t.Fatalf("MOUSEINPUT size = %d, want 32", got)
	}
	if got := unsafe.Sizeof(nativeKeyboardInput{}); got != 24 {
		t.Fatalf("KEYBDINPUT size = %d, want 24", got)
	}
}

func TestBuildsMouseAndKeyboardInputWithoutInjecting(t *testing.T) {
	mouse := mouseNative(nativeMouseInput{DX: 123, DY: 456, Flags: mouseEventMove | mouseEventAbsolute})
	if mouse.Type != inputMouse {
		t.Fatalf("mouse Type = %d, want %d", mouse.Type, inputMouse)
	}
	keyboard := keyboardNative(nativeKeyboardInput{ScanCode: 30, Flags: keyEventScanCode})
	if keyboard.Type != inputKeyboard {
		t.Fatalf("keyboard Type = %d, want %d", keyboard.Type, inputKeyboard)
	}
	flags, data, err := mouseButtonFlags(inputproto.MouseButtonEvent{Button: inputproto.MouseButtonX2, Pressed: true})
	if err != nil || flags != mouseEventXDown || data != 2 {
		t.Fatalf("mouseButtonFlags(X2) = %#x, %d, %v", flags, data, err)
	}
}
