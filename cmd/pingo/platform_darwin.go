//go:build darwin

package main

import (
	"github.com/10166/pingo/internal/macos"
	"github.com/10166/pingo/internal/platform"
	"github.com/egoist/mygo"
)

// newPlatform initializes the ScreenCaptureKit / Vision / Accessibility bridges.
func newPlatform() (*platform.Platform, error) {
	return macos.NewPlatform()
}

// configurePlatformApp keeps PinGo a menu-bar accessory with zero Dock icon.
func configurePlatformApp() {
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
}

// trayIcon returns the menu-bar template image, which macOS recolors per appearance.
func trayIcon() (png []byte, isTemplate bool) {
	return trayTemplatePNG, true
}

// supportsAppMenu reports whether the desktop has an application-wide menu bar.
func supportsAppMenu() bool {
	return true
}
