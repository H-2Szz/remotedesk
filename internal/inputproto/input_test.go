package inputproto

import "testing"

func TestInputEventsRoundTrip(t *testing.T) {
	tests := []struct {
		name   string
		encode func() ([]byte, error)
		kind   Kind
	}{
		{name: "move", encode: func() ([]byte, error) { return EncodeMouseMove(MouseMove{X: 123, Y: 456}) }, kind: KindMouseMove},
		{name: "button", encode: func() ([]byte, error) {
			return EncodeMouseButton(MouseButtonEvent{Button: MouseButtonLeft, Pressed: true})
		}, kind: KindMouseButton},
		{name: "wheel", encode: func() ([]byte, error) { return EncodeMouseWheel(MouseWheel{Delta: -120}) }, kind: KindMouseWheel},
		{name: "key", encode: func() ([]byte, error) { return EncodeKey(Key{ScanCode: 30, Pressed: true}) }, kind: KindKey},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := test.encode()
			if err != nil {
				t.Fatalf("encode error = %v", err)
			}
			event, err := Decode(encoded)
			if err != nil {
				t.Fatalf("Decode() error = %v", err)
			}
			if event.Kind != test.kind {
				t.Fatalf("Kind = %q, want %q", event.Kind, test.kind)
			}
		})
	}
}

func TestRejectsInvalidInputValues(t *testing.T) {
	if _, err := EncodeMouseButton(MouseButtonEvent{Button: "unknown"}); err == nil {
		t.Fatal("EncodeMouseButton(unknown) error = nil")
	}
	if _, err := EncodeMouseWheel(MouseWheel{Delta: 5000}); err == nil {
		t.Fatal("EncodeMouseWheel(5000) error = nil")
	}
	if _, err := EncodeKey(Key{}); err == nil {
		t.Fatal("EncodeKey(zero) error = nil")
	}
}
