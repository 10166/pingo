// Package ui implements all user interfaces using MyGo Native UI (package ui + Metal GPU),
// including the pre-warmed 1x1 overlay shell, floating annotation toolbar, magnifier HUD,
// Pixel Pin windows (zoom/opacity/click-through/in-pin text selection), history panel,
// and preferences window.
//
// Ownership: Agent E (native-ui) ONLY.
// Strict Rule: Zero webview, WindowOptions.URL, HTML, or JS allowed.
package ui
