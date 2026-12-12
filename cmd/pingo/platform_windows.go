//go:build windows

package main

import "github.com/10166/pingo/internal/platform"

// newPlatform returns stub bridges until the Windows platform layer is assembled.
func newPlatform() (*platform.Platform, error) {
	return platform.NewStub(), nil
}

// configurePlatformApp is a no-op: Windows has no Dock or activation policy.
func configurePlatformApp() {}

// trayIcon returns the tray image. Windows does not recolor template images.
func trayIcon() (png []byte, isTemplate bool) {
	return trayTemplatePNG, false
}

// supportsAppMenu reports whether the desktop has an application-wide menu bar.
// On Windows every action lives in the tray menu instead.
func supportsAppMenu() bool {
	return false
}
