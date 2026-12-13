package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/platform"
)

type onboardingInspector struct {
	core.WindowInspector
	status core.PermissionStatus
}

func (i *onboardingInspector) CheckPermissions() core.PermissionStatus { return i.status }

func TestPermissionGuideKeepsInvalidConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	const invalid = "{"
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	ctrl := NewAppController(nil, app.NewConfigStore(path), nil, nil)
	ctrl.showStartupPermissions()
	if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
		t.Fatalf("invalid configuration changed on launch, error = %v", err)
	}
}

func TestPermissionGuideStartup(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		seen, screen, ax, guide bool
	}{
		{"first launch", false, false, false, true},
		{"optional only on first launch", false, true, false, true},
		{"screen only after restart", true, true, false, false},
		{"both granted", false, true, true, false},
		{"screen revoked", true, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := app.NewConfigStore(filepath.Join(t.TempDir(), "config.json"))
			cfg := core.DefaultConfig()
			cfg.PermissionGuideSeen = tc.seen
			if err := store.Save(cfg); err != nil {
				t.Fatal(err)
			}
			plat := platform.NewStub()
			status := core.PermissionStatus{ScreenRecording: tc.screen, Accessibility: tc.ax}
			plat.Inspector = &onboardingInspector{WindowInspector: plat.Inspector, status: status}
			ctrl := NewAppController(plat, store, nil, nil)
			ctrl.showStartupPermissions()
			if st := ctrl.prefsWin.State(); (st.ActiveTab == "guide") != tc.guide || st.Permissions != status {
				t.Fatalf("startup tab %q, permissions %+v", st.ActiveTab, st.Permissions)
			}
			if saved, err := store.Load(); err != nil || saved.PermissionGuideSeen != (tc.seen || tc.guide) {
				t.Fatalf("persisted guide state = %t, error = %v", saved.PermissionGuideSeen, err)
			}
		})
	}
}
