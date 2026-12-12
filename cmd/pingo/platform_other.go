//go:build !darwin && !windows

package main

import "github.com/10166/pingo/internal/platform"

// newPlatform returns stub bridges: no native platform layer exists on this OS.
func newPlatform() (*platform.Platform, error) {
	return platform.NewStub(), nil
}

// configurePlatformApp is a no-op on platforms without a Dock or activation policy.
func configurePlatformApp() {}

// trayIcon returns no image, which leaves the app without a tray icon.
func trayIcon() (png []byte, isTemplate bool) {
	return nil, false
}

// supportsAppMenu reports whether the desktop has an application-wide menu bar.
func supportsAppMenu() bool {
	return false
}
