package session

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestOpenAndCloseSessionUpdatesBothRoles(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, "controller")
	mustRegister(t, r, "target")

	s, err := r.OpenSession("controller", "target")
	if err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}

	controller, _ := r.Device("controller")
	target, _ := r.Device("target")
	if controller.Role != RoleControlling || target.Role != RoleControlled {
		t.Fatalf("roles = %q/%q, want %q/%q", controller.Role, target.Role, RoleControlling, RoleControlled)
	}
	if controller.SessionID != s.ID || target.SessionID != s.ID {
		t.Fatal("both devices must reference the same session")
	}

	if err := r.CloseSession(s.ID); err != nil {
		t.Fatalf("CloseSession() error = %v", err)
	}
	controller, _ = r.Device("controller")
	target, _ = r.Device("target")
	if controller.Role != RoleIdle || target.Role != RoleIdle {
		t.Fatalf("roles after close = %q/%q, want idle/idle", controller.Role, target.Role)
	}
	if got := r.Stats().ActiveSessions; got != 0 {
		t.Fatalf("ActiveSessions = %d, want 0", got)
	}
}

func TestOnlyOneControllerCanAcquireTarget(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, "alice")
	mustRegister(t, r, "bob")
	mustRegister(t, r, "target")

	s, err := r.OpenSession("alice", "target")
	if err != nil {
		t.Fatalf("first OpenSession() error = %v", err)
	}
	if _, err := r.OpenSession("bob", "target"); !errors.Is(err, ErrTargetBusy) {
		t.Fatalf("second OpenSession() error = %v, want ErrTargetBusy", err)
	}
	if _, err := r.OpenSession("target", "bob"); !errors.Is(err, ErrControllerBusy) {
		t.Fatalf("controlled device opening a session error = %v, want ErrControllerBusy", err)
	}

	if err := r.CloseSession(s.ID); err != nil {
		t.Fatalf("CloseSession() error = %v", err)
	}
	if _, err := r.OpenSession("bob", "target"); err != nil {
		t.Fatalf("OpenSession() after release error = %v", err)
	}
}

func TestUnregisterReleasesPeer(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, "controller")
	mustRegister(t, r, "target")
	if _, err := r.OpenSession("controller", "target"); err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}

	if !r.UnregisterDevice("controller") {
		t.Fatal("UnregisterDevice() = false, want true")
	}
	target, ok := r.Device("target")
	if !ok {
		t.Fatal("target should remain online")
	}
	if target.Role != RoleIdle || target.SessionID != "" {
		t.Fatalf("target after peer disconnect = %+v, want idle with no session", target)
	}
	if got := r.Stats(); got.OnlineDevices != 1 || got.ActiveSessions != 0 {
		t.Fatalf("Stats() = %+v, want 1 device and 0 sessions", got)
	}
}

func TestConcurrentControllersProduceExactlyOneSession(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, "target")

	const controllers = 32
	for i := range controllers {
		mustRegister(t, r, fmt.Sprintf("controller-%d", i))
	}

	start := make(chan struct{})
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := range controllers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := r.OpenSession(fmt.Sprintf("controller-%d", i), "target")
			if err == nil {
				successes.Add(1)
				return
			}
			if !errors.Is(err, ErrTargetBusy) {
				t.Errorf("OpenSession() error = %v, want ErrTargetBusy", err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Fatalf("successful sessions = %d, want 1", got)
	}
	if got := r.Stats().ActiveSessions; got != 1 {
		t.Fatalf("ActiveSessions = %d, want 1", got)
	}
}

func TestRegistrationAndValidationErrors(t *testing.T) {
	r := NewRegistry()
	if err := r.RegisterDevice("   "); !errors.Is(err, ErrInvalidDeviceID) {
		t.Fatalf("RegisterDevice(blank) error = %v, want ErrInvalidDeviceID", err)
	}
	mustRegister(t, r, "same")
	if err := r.RegisterDevice(" same "); !errors.Is(err, ErrDeviceAlreadyOnline) {
		t.Fatalf("duplicate RegisterDevice() error = %v, want ErrDeviceAlreadyOnline", err)
	}
	if _, err := r.OpenSession("same", "same"); !errors.Is(err, ErrSameDevice) {
		t.Fatalf("OpenSession(same, same) error = %v, want ErrSameDevice", err)
	}
	if _, err := r.OpenSession("same", "offline"); !errors.Is(err, ErrDeviceOffline) {
		t.Fatalf("OpenSession(offline) error = %v, want ErrDeviceOffline", err)
	}
}

func mustRegister(t *testing.T, r *Registry, id string) {
	t.Helper()
	if err := r.RegisterDevice(id); err != nil {
		t.Fatalf("RegisterDevice(%q) error = %v", id, err)
	}
}
