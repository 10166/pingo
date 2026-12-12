package ui

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const isWindows = runtime.GOOS == "windows"

// PrimaryMod is the platform's standard editing modifier.
func PrimaryMod() ui.Modifiers {
	if runtime.GOOS == "darwin" {
		return ui.Cmd
	}
	return ui.Ctrl
}

func pinModifier() ui.Modifiers {
	if isWindows {
		return ui.Alt
	}
	return ui.Ctrl
}

func platformText(mac, win string) string {
	if isWindows {
		return win
	}
	return mac
}

func excludeFromCapture(w *mygo.Window) {
	if isWindows {
		w.SetContentProtection(true)
	}
}

// Keep windows reusable during normal interaction, but let a tray quit close them.
func hideOnClose(w *mygo.Window, hide func()) {
	off := w.OnClose(func(e *mygo.CloseEvent) { e.PreventDefault(); hide() })
	if isWindows {
		remove := mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { off() })
		w.OnClosed(remove)
	}
}
