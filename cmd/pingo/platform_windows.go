//go:build windows

package main

import (
	_ "embed"

	"github.com/10166/pingo/internal/platform"
	"github.com/10166/pingo/internal/windows"
)

func newPlatform() (*platform.Platform, error) {
	return windows.NewPlatform()
}

// configurePlatformApp is a no-op: Windows has no Dock or activation policy.
func configurePlatformApp() {}

//go:embed tray_windows.png
var trayWindowsPNG []byte

//go:embed gozxing-LICENSE.txt
var barcodeNotice string

func init() { thirdPartyNotices = barcodeNotice }

// trayIcon returns the tray image. Windows does not recolor template images.
func trayIcon() (png []byte, isTemplate bool) {
	return trayWindowsPNG, false
}

// supportsAppMenu reports whether the desktop has an application-wide menu bar.
// On Windows every action lives in the tray menu instead.
func supportsAppMenu() bool {
	return false
}
