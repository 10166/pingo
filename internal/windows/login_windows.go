//go:build windows

package windows

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	runPath      = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	loginName    = "PinGo"
)

type loginItem struct{}

func (loginItem) IsEnabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	value, _, err := k.GetStringValue(loginName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil || value == "" {
		return false, err
	}
	approved, err := registry.OpenKey(registry.CURRENT_USER, approvedPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer approved.Close()
	data, _, err := approved.GetBinaryValue(loginName)
	if errors.Is(err, registry.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return len(data) == 0 || data[0]&1 == 0, nil
}

func (loginItem) SetEnabled(enabled bool) error {
	if !enabled {
		return removeLoginValue(runPath)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue(loginName, `"`+exe+`"`); err != nil {
		return err
	}
	// Clear an earlier Task Manager disable only on explicit opt-in.
	return removeLoginValue(approvedPath)
}

func removeLoginValue(path string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		err = k.DeleteValue(loginName)
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}
