package session

import "testing"

func TestRemoveDeviceReturnsEndedSession(t *testing.T) {
	r := NewRegistry()
	mustRegisterDetail(t, r, "controller")
	mustRegisterDetail(t, r, "target")
	opened, err := r.OpenSession("controller", "target")
	if err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}

	ended, hadSession, removed := r.RemoveDevice("target")
	if !removed || !hadSession {
		t.Fatalf("RemoveDevice() removed/hadSession = %v/%v, want true/true", removed, hadSession)
	}
	if ended.ID != opened.ID {
		t.Fatalf("ended session = %q, want %q", ended.ID, opened.ID)
	}
	controller, ok := r.Device("controller")
	if !ok || controller.Role != RoleIdle {
		t.Fatalf("controller after target removal = %+v, online=%v", controller, ok)
	}
}

func TestEndSessionReturnsParticipants(t *testing.T) {
	r := NewRegistry()
	mustRegisterDetail(t, r, "controller")
	mustRegisterDetail(t, r, "target")
	opened, err := r.OpenSession("controller", "target")
	if err != nil {
		t.Fatalf("OpenSession() error = %v", err)
	}
	ended, err := r.EndSession(opened.ID)
	if err != nil {
		t.Fatalf("EndSession() error = %v", err)
	}
	if ended.ControllerID != "controller" || ended.TargetID != "target" {
		t.Fatalf("ended session = %+v", ended)
	}
}

func mustRegisterDetail(t *testing.T, registry *Registry, deviceID string) {
	t.Helper()
	if err := registry.RegisterDevice(deviceID); err != nil {
		t.Fatalf("RegisterDevice(%q) error = %v", deviceID, err)
	}
}
