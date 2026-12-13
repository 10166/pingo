package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/plugins/permissionflow"
)

// Resolve the running bundle, including renamed copies and installations
// outside /Applications. A development binary isn't an app to drag.
func runningAppBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	bundle := filepath.Dir(filepath.Dir(dir))
	if !strings.HasSuffix(bundle, ".app") || dir != filepath.Join(bundle, "Contents", "MacOS") {
		return ""
	}
	return bundle
}

func (c *AppController) showStartupPermissions() {
	status := c.perms.Status()
	cfg := c.loadConfig()
	// Screen access is required. Only suggest optional Accessibility once.
	if status.ScreenRecording && (status.Accessibility || cfg.PermissionGuideSeen) {
		return
	}
	if !cfg.PermissionGuideSeen {
		c.mu.Lock()
		c.cfg.PermissionGuideSeen = true
		c.mu.Unlock()
		if c.configStore != nil {
			// Never replace an unreadable preferences file with defaults on launch.
			saved, err := c.configStore.Load()
			if err == nil {
				saved.PermissionGuideSeen = true
				err = c.configStore.Save(saved)
			}
			if err != nil {
				log.Printf("pingo: saving permission guide preference: %v", err)
			}
		}
	}
	c.prefsWin.OpenPermissionGuide()
}

// Guide blocks while System Settings is open. Run it off the UI thread.
func (c *AppController) guidePermission(ctx context.Context, kind string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var permission permissionflow.Permission
	switch kind {
	case "screen":
		permission = permissionflow.ScreenRecording
	case "accessibility":
		permission = permissionflow.Accessibility
	default:
		return fmt.Errorf("unknown permission %q", kind)
	}
	if bundle := runningAppBundle(); bundle != "" {
		_, err := permissionflow.Guide(ctx, permission, permissionflow.GuideOptions{App: bundle, Name: "PinGo"})
		if err == nil || ctx.Err() != nil {
			return err
		}
		log.Printf("pingo: permission panel unavailable: %v", err)
	}
	// Keep the direct link for unpackaged builds or a failed panel.
	var err error
	runOnUI(func() {
		if ctx.Err() == nil {
			err = c.perms.OpenSettings(kind)
		}
	})
	return err
}
