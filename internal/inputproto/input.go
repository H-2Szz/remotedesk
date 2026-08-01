package inputproto

import (
	"errors"

	"remotedesk/internal/controlproto"
)

type Kind string

const (
	KindMouseMove   Kind = "mouse_move"
	KindMouseButton Kind = "mouse_button"
	KindMouseWheel  Kind = "mouse_wheel"
	KindKey         Kind = "key"
)

type MouseButton string

const (
	MouseButtonLeft   MouseButton = "left"
	MouseButtonRight  MouseButton = "right"
	MouseButtonMiddle MouseButton = "middle"
	MouseButtonX1     MouseButton = "x1"
	MouseButtonX2     MouseButton = "x2"
)

type MouseMove struct {
	X uint16 `json:"x"`
	Y uint16 `json:"y"`
}

type MouseButtonEvent struct {
	Button  MouseButton `json:"button"`
	Pressed bool        `json:"pressed"`
}

type MouseWheel struct {
	Delta      int32 `json:"delta"`
	Horizontal bool  `json:"horizontal,omitempty"`
}

type Key struct {
	ScanCode uint16 `json:"scanCode"`
	Pressed  bool   `json:"pressed"`
	Extended bool   `json:"extended,omitempty"`
}

type Event struct {
	Kind        Kind
	MouseMove   MouseMove
	MouseButton MouseButtonEvent
	MouseWheel  MouseWheel
	Key         Key
}

func EncodeMouseMove(value MouseMove) ([]byte, error) {
	return controlproto.Encode(controlproto.TypeMouseMove, value)
}

func EncodeMouseButton(value MouseButtonEvent) ([]byte, error) {
	if !validMouseButton(value.Button) {
		return nil, errors.New("unsupported mouse button")
	}
	return controlproto.Encode(controlproto.TypeMouseButton, value)
}

func EncodeMouseWheel(value MouseWheel) ([]byte, error) {
	if value.Delta == 0 || value.Delta < -1200 || value.Delta > 1200 {
		return nil, errors.New("mouse wheel delta must be between -1200 and 1200 and non-zero")
	}
	return controlproto.Encode(controlproto.TypeMouseWheel, value)
}

func EncodeKey(value Key) ([]byte, error) {
	if value.ScanCode == 0 || value.ScanCode > 0xFF {
		return nil, errors.New("keyboard scan code must be between 1 and 255")
	}
	return controlproto.Encode(controlproto.TypeKey, value)
}

func Decode(data []byte) (Event, error) {
	envelope, err := controlproto.Decode(data)
	if err != nil {
		return Event{}, err
	}
	switch envelope.Type {
	case controlproto.TypeMouseMove:
		var payload MouseMove
		if err := controlproto.DecodePayload(envelope, &payload); err != nil {
			return Event{}, err
		}
		return Event{Kind: KindMouseMove, MouseMove: payload}, nil
	case controlproto.TypeMouseButton:
		var payload MouseButtonEvent
		if err := controlproto.DecodePayload(envelope, &payload); err != nil {
			return Event{}, err
		}
		if !validMouseButton(payload.Button) {
			return Event{}, errors.New("unsupported mouse button")
		}
		return Event{Kind: KindMouseButton, MouseButton: payload}, nil
	case controlproto.TypeMouseWheel:
		var payload MouseWheel
		if err := controlproto.DecodePayload(envelope, &payload); err != nil {
			return Event{}, err
		}
		if payload.Delta == 0 || payload.Delta < -1200 || payload.Delta > 1200 {
			return Event{}, errors.New("invalid mouse wheel delta")
		}
		return Event{Kind: KindMouseWheel, MouseWheel: payload}, nil
	case controlproto.TypeKey:
		var payload Key
		if err := controlproto.DecodePayload(envelope, &payload); err != nil {
			return Event{}, err
		}
		if payload.ScanCode == 0 || payload.ScanCode > 0xFF {
			return Event{}, errors.New("invalid keyboard scan code")
		}
		return Event{Kind: KindKey, Key: payload}, nil
	default:
		return Event{}, errors.New("control message is not an input event")
	}
}

func validMouseButton(value MouseButton) bool {
	switch value {
	case MouseButtonLeft, MouseButtonRight, MouseButtonMiddle, MouseButtonX1, MouseButtonX2:
		return true
	default:
		return false
	}
}
