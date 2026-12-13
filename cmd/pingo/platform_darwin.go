//go:build darwin

package main

import (
	"context"
	_ "embed"
	"os"

	"github.com/10166/pingo/internal/macos"
	"github.com/10166/pingo/internal/platform"
	"github.com/egoist/mygo"
)

//go:embed permissionflow-NOTICE.md
var permissionFlowNotice string

func init() {
	thirdPartyNotices = permissionFlowNotice
	if len(os.Args) == 2 && os.Args[1] == macos.VisionWorkerArg {
		workerMain = macos.RunVisionWorker
	}
}

// newPlatform initializes the ScreenCaptureKit / Vision / Accessibility bridges.
func newPlatform() (*platform.Platform, error) {
	p, err := macos.NewPlatform()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	mygo.App.OnQuit(cancel)
	p.OCR = macos.NewVisionWorker(ctx)
	return p, nil
}

// configurePlatformApp keeps PinGo a menu-bar accessory with zero Dock icon.
func configurePlatformApp() {
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	// The idle tray has no windows after the capture renderer is released.
	mygo.App.OnWindowAllClosed(func() {})
}

// trayIcon returns the menu-bar template image, which macOS recolors per appearance.
func trayIcon() (png []byte, isTemplate bool) {
	return trayTemplatePNG, true
}

// supportsAppMenu reports whether the desktop has an application-wide menu bar.
func supportsAppMenu() bool {
	return true
}
