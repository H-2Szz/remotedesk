package peer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"remotedesk/internal/session"
)

type routedSignal struct {
	from string
	kind string
	data json.RawMessage
}

func TestPeersEstablishP2PDataChannelAndExchangeControlMessage(t *testing.T) {
	signals := make(chan routedSignal, 128)
	controller, err := New(Config{
		SessionID: "test-session",
		Role:      session.RoleControlling,
		OnSignal: func(kind string, data json.RawMessage) {
			signals <- routedSignal{from: "controller", kind: kind, data: append(json.RawMessage(nil), data...)}
		},
	})
	if err != nil {
		t.Fatalf("New(controller) error = %v", err)
	}
	defer controller.Close()
	target, err := New(Config{
		SessionID: "test-session",
		Role:      session.RoleControlled,
		OnSignal: func(kind string, data json.RawMessage) {
			signals <- routedSignal{from: "target", kind: kind, data: append(json.RawMessage(nil), data...)}
		},
	})
	if err != nil {
		t.Fatalf("New(target) error = %v", err)
	}
	defer target.Close()

	routerContext, cancelRouter := context.WithCancel(context.Background())
	defer cancelRouter()
	routerDone := make(chan struct{})
	routeErrors := make(chan error, 1)
	go func() {
		defer close(routerDone)
		for {
			var signal routedSignal
			select {
			case <-routerContext.Done():
				return
			case signal = <-signals:
			}
			var routeErr error
			if signal.from == "controller" {
				routeErr = target.HandleSignal(signal.kind, signal.data)
			} else {
				routeErr = controller.HandleSignal(signal.kind, signal.data)
			}
			if routeErr != nil {
				select {
				case routeErrors <- routeErr:
				default:
				}
				return
			}
		}
	}()

	if err := controller.StartOffer(); err != nil {
		t.Fatalf("StartOffer() error = %v", err)
	}
	waitForReady(t, controller, routeErrors)
	waitForReady(t, target, routeErrors)
	path, err := controller.ConnectionPath()
	if err != nil {
		t.Fatalf("ConnectionPath() error = %v", err)
	}
	if !strings.HasPrefix(path, "direct") {
		t.Fatalf("ConnectionPath() = %q, want a direct loopback path", path)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	message := []byte(`{"type":"auth.test","value":"hello"}`)
	if err := controller.SendControl(ctx, message); err != nil {
		t.Fatalf("SendControl() error = %v", err)
	}
	received := waitForEvent(t, target, EventControlMessage, routeErrors)
	if string(received.Data) != string(message) {
		t.Fatalf("received data = %s, want %s", received.Data, message)
	}

	h264 := []byte{
		0, 0, 0, 1, 0x67, 0x42, 0xe0, 0x1f, 0x01,
		0, 0, 0, 1, 0x68, 0xce, 0x06, 0xe2,
		0, 0, 0, 1, 0x65, 0x88, 0x84, 0x01,
	}
	if err := target.WriteH264Sample(h264, time.Second/30); err != nil {
		t.Fatalf("WriteH264Sample() error = %v", err)
	}
	videoEvent := waitForEvent(t, controller, EventVideoTrack, routeErrors)
	packetResult := make(chan error, 1)
	go func() {
		packet, _, err := videoEvent.VideoTrack.ReadRTP()
		if err == nil && len(packet.Payload) == 0 {
			err = context.Canceled
		}
		packetResult <- err
	}()
	select {
	case err := <-packetResult:
		if err != nil {
			t.Fatalf("ReadRTP() error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for an H.264 RTP packet")
	}

	cancelRouter()
	select {
	case <-routerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("signal router did not stop")
	}
}

func TestPeerRejectsInvalidRole(t *testing.T) {
	_, err := New(Config{SessionID: "test", Role: session.RoleIdle, OnSignal: func(string, json.RawMessage) {}})
	if err == nil {
		t.Fatal("New(idle) error = nil, want invalid role")
	}
}

func waitForReady(t *testing.T, value *Peer, routeErrors <-chan error) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	connected := false
	dataChannelOpen := false
	for {
		if connected && dataChannelOpen {
			return
		}
		select {
		case event := <-value.Events():
			if event.Kind == EventError {
				t.Fatalf("peer event error = %v", event.Err)
			}
			if event.Kind == EventConnectionState && event.ConnectionState == webrtc.PeerConnectionStateConnected {
				connected = true
			}
			if event.Kind == EventDataChannelOpen {
				dataChannelOpen = true
			}
		case err := <-routeErrors:
			t.Fatalf("signal routing error = %v", err)
		case <-deadline.C:
			t.Fatalf("timed out waiting for ready state from %s", value)
		}
	}
}

func waitForEvent(t *testing.T, value *Peer, kind EventKind, routeErrors <-chan error) Event {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event := <-value.Events():
			if event.Kind == EventError {
				t.Fatalf("peer event error = %v", event.Err)
			}
			if event.Kind == kind {
				return event
			}
		case err := <-routeErrors:
			t.Fatalf("signal routing error = %v", err)
		case <-deadline.C:
			t.Fatalf("timed out waiting for event %s from %s", kind, value)
		}
	}
}
