package core

import "strings"

// NormalizeHotkeyFor canonicalizes the aliases accepted by MyGo.
func NormalizeHotkeyFor(goos, acc string) string {
	alt, super := "Option", "Cmd"
	if goos == "windows" {
		alt, super = "Alt", "Win"
	}

	acc = strings.TrimSpace(acc)
	if acc == "" {
		return ""
	}
	parts := strings.Split(acc, "+")
	mods := map[string]bool{}
	var key string

	for _, raw := range parts {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "ctrl", "control", "⌃":
			mods["Control"] = true
		case "opt", "option", "alt", "⌥":
			mods[alt] = true
		case "shift", "⇧":
			mods["Shift"] = true
		case "cmd", "command", "super", "meta", "win", "⌘":
			mods[super] = true
		default:
			key = normalizeKeyToken(tok)
		}
	}

	var ordered []string
	for _, m := range []string{"Control", alt, "Shift", super} {
		if mods[m] {
			ordered = append(ordered, m)
		}
	}
	if key != "" {
		ordered = append(ordered, key)
	}
	return strings.Join(ordered, "+")
}

func normalizeKeyToken(tok string) string {
	switch strings.ToLower(tok) {
	case "space", "spacebar":
		return "Space"
	case "tab":
		return "Tab"
	case "esc", "escape":
		return "Esc"
	case "return", "enter":
		return "Return"
	case "delete", "del", "backspace":
		return "Delete"
	case "up":
		return "Up"
	case "down":
		return "Down"
	case "left":
		return "Left"
	case "right":
		return "Right"
	default:
		if len(tok) == 1 {
			return strings.ToUpper(tok)
		}
		return strings.ToUpper(tok[:1]) + strings.ToLower(tok[1:])
	}
}

// WindowsShortcutDescription takes a normalized accelerator.
func WindowsShortcutDescription(acc string) string {
	switch acc {
	case "Alt+F4":
		return "Close window"
	case "Alt+Tab", "Alt+Shift+Tab", "Win+Tab":
		return "Task switcher"
	case "Alt+Space":
		return "Window menu"
	case "Control+Esc", "Win":
		return "Start"
	case "Control+Shift+Esc":
		return "Task Manager"
	case "Control+Alt+Delete":
		return "Windows Security"
	case "Shift+Win+S":
		return "Snipping Tool"
	case "Win+L":
		return "Lock"
	case "Win+E":
		return "File Explorer"
	case "Win+R":
		return "Run"
	case "Win+D":
		return "Desktop"
	case "Win+V":
		return "Clipboard history"
	case "Win+I":
		return "Settings"
	case "Win+S":
		return "Search"
	case "Win+P":
		return "Project"
	case "F12":
		return "Debugger"
	}
	return ""
}
