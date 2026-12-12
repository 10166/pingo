package app

import (
	"errors"
	"fmt"

	"github.com/10166/pingo/internal/core"
)

// SnapCapability describes the active snapping tier based on macOS TCC permissions.
type SnapCapability uint8

const (
	// SnapNone indicates Screen Recording is denied, so capture cannot run.
	SnapNone SnapCapability = iota
	// SnapWindowOnly indicates Screen Recording is granted while Accessibility is denied;
	// PinGo gracefully degrades to CGWindowList window-level snapping without crashing.
	SnapWindowOnly
	// SnapWindowAndUI indicates both Screen Recording and Accessibility are granted.
	SnapWindowAndUI
)

// String returns a human-readable capability description.
func (c SnapCapability) String() string {
	switch c {
	case SnapNone:
		return "none"
	case SnapWindowOnly:
		return "window-only"
	case SnapWindowAndUI:
		return "window-and-ui"
	default:
		return "unknown"
	}
}

// PermissionCoordinator wraps core.WindowInspector permission checks and manages
// graceful degradation when Accessibility permission has not been granted.
type PermissionCoordinator struct {
	inspector core.WindowInspector
}

// NewPermissionCoordinator creates a PermissionCoordinator over inspector.
func NewPermissionCoordinator(inspector core.WindowInspector) *PermissionCoordinator {
	return &PermissionCoordinator{inspector: inspector}
}

// Status queries current macOS Screen Recording and Accessibility permissions.
func (p *PermissionCoordinator) Status() core.PermissionStatus {
	if p == nil || p.inspector == nil {
		return core.PermissionStatus{}
	}
	return p.inspector.CheckPermissions()
}

// CanCapture reports whether Screen Recording permission is granted.
func (p *PermissionCoordinator) CanCapture() bool {
	return p.Status().ScreenRecording
}

// CanSnapUIElements reports whether both Screen Recording and Accessibility
// permissions are granted for fine-grained AXUIElement snapping.
func (p *PermissionCoordinator) CanSnapUIElements() bool {
	st := p.Status()
	return st.ScreenRecording && st.Accessibility
}

// SnapCapability returns the effective snapping mode, gracefully degrading to
// SnapWindowOnly when Accessibility is denied.
func (p *PermissionCoordinator) SnapCapability() SnapCapability {
	st := p.Status()
	if !st.ScreenRecording {
		return SnapNone
	}
	if !st.Accessibility {
		return SnapWindowOnly
	}
	return SnapWindowAndUI
}

// RequestScreenRecording prompts macOS to show or register Screen Recording access.
func (p *PermissionCoordinator) RequestScreenRecording() bool {
	if p == nil || p.inspector == nil {
		return false
	}
	return p.inspector.RequestScreenRecording()
}

// OpenSettings opens macOS System Settings for "screen" or "accessibility" privacy.
func (p *PermissionCoordinator) OpenSettings(kind string) error {
	if p == nil || p.inspector == nil {
		return errors.New("window inspector is nil")
	}
	if kind != "screen" && kind != "accessibility" {
		return fmt.Errorf("unsupported permission settings kind %q", kind)
	}
	return p.inspector.OpenPermissionSettings(kind)
}

// DiagnosticSummary returns a concise human-readable permission diagnostic string.
func (p *PermissionCoordinator) DiagnosticSummary() string {
	st := p.Status()
	return fmt.Sprintf("ScreenRecording=%v, Accessibility=%v, SnapMode=%s",
		st.ScreenRecording, st.Accessibility, p.SnapCapability())
}
