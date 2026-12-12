package ui

import (
	"fmt"
	"math"
	"strings"
	"sync"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// PrefsState holds mutable preference form state for the native Settings window.
type PrefsState struct {
	Config         core.Config
	Conflicts      []string
	Permissions    core.PermissionStatus
	RecordingField string // "", "capture", "pin", "ocr", "scroll", "toggle_pins", "clear_ct"
	FormatChoice   string
	MaxEntriesText string
	StatusMessage  string
	Actions        PrefsActions
}

// NewPrefsState constructs a PrefsState initialized from PrefsActions.
func NewPrefsState(actions PrefsActions) *PrefsState {
	cfg := core.DefaultConfig()
	if actions.LoadConfig != nil {
		cfg = actions.LoadConfig()
	}
	var perms core.PermissionStatus
	if actions.CheckPermissions != nil {
		perms = actions.CheckPermissions()
	}
	if actions.IsLoginItemEnabled != nil {
		if enabled, err := actions.IsLoginItemEnabled(); err == nil {
			cfg.LaunchAtLogin = enabled
		}
	}
	st := &PrefsState{
		Config:         cfg,
		Permissions:    perms,
		FormatChoice:   formatToLabel(cfg.Export.Format),
		MaxEntriesText: fmt.Sprintf("%d", cfg.History.MaxEntries),
		Actions:        actions,
	}
	st.RefreshConflicts()
	return st
}

// RefreshConflicts runs hotkey conflict checks against Config.Hotkeys.
func (st *PrefsState) RefreshConflicts() {
	if st.Actions.CheckHotkeyConflicts != nil {
		st.Conflicts = st.Actions.CheckHotkeyConflicts(st.Config.Hotkeys)
		return
	}
	st.Conflicts = detectBasicHotkeyConflicts(st.Config.Hotkeys)
}

// PrefsWindowController manages the native Preferences window.
type PrefsWindowController struct {
	mu    sync.Mutex
	win   *mygo.Window
	state *PrefsState
}

// NewPrefsWindowController creates a PrefsWindowController.
func NewPrefsWindowController(actions PrefsActions) *PrefsWindowController {
	return &PrefsWindowController{
		state: NewPrefsState(actions),
	}
}

// State returns the underlying PrefsState.
func (pc *PrefsWindowController) State() *PrefsState {
	return pc.state
}

// Open refreshes permissions/config and shows the Preferences window.
func (pc *PrefsWindowController) Open() {
	pc.mu.Lock()
	st := pc.state
	win := pc.win
	pc.mu.Unlock()

	if st.Actions.CheckPermissions != nil {
		st.Permissions = st.Actions.CheckPermissions()
	}
	if st.Actions.LoadConfig != nil {
		st.Config = st.Actions.LoadConfig()
		st.FormatChoice = formatToLabel(st.Config.Export.Format)
		st.MaxEntriesText = fmt.Sprintf("%d", st.Config.History.MaxEntries)
	}
	st.RefreshConflicts()

	if win == nil || win.IsDestroyed() {
		if !mygo.App.IsReady() {
			return
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:  "PinGo 偏好设置",
			Width:  660,
			Height: 640,
			Content: ui.View(func(c *ui.Context) {
				c.SetTheme(PinGoDarkTheme())
				PrefsView(c, st, func() {
					pc.Hide()
				})
			}),
		})
		win.OnClose(func(e *mygo.CloseEvent) {
			e.PreventDefault()
			pc.Hide()
		})
		pc.mu.Lock()
		pc.win = win
		pc.mu.Unlock()
	}
	win.Show()
	win.Focus()
	win.Invalidate()
}

// Hide hides the Preferences window.
func (pc *PrefsWindowController) Hide() {
	pc.mu.Lock()
	win := pc.win
	pc.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Hide()
	}
}

// PrefsView renders the native macOS Preferences window content.
func PrefsView(c *ui.Context, st *PrefsState, onClose func()) {
	if st == nil {
		return
	}

	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if st.RecordingField != "" {
			st.RecordingField = ""
			c.Invalidate()
			return
		}
		if onClose != nil {
			onClose()
		}
	})

	root := ui.Column(c).
		Fill().
		Background(ui.RGB(20, 22, 28)).
		HandleInput(func(ev ui.InputEvent) bool {
			if st.RecordingField == "" || ev.Kind != ui.InputKeyDown {
				return false
			}
			if ev.Key == ui.KeyEscape {
				st.RecordingField = ""
				c.Invalidate()
				return true
			}
			if acc, ok := formatAccelerator(ev.Mods, ev.Key); ok {
				setRecordedHotkey(&st.Config.Hotkeys, st.RecordingField, acc)
				st.RecordingField = ""
				st.RefreshConflicts()
				c.Invalidate()
				return true
			}
			return false
		})

	root.Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Padding(18).Gap(16).Children(func() {
			// Title Bar
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "PinGo 偏好设置").FontSize(18).FontWeight(700).TextColor(ThemeTokens.TextPrimary)
					ui.Text(c, "纯原生 MyGo Native UI · 零 WebView 开销").FontSize(11.5).TextColor(ThemeTokens.TextMuted)
				})
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "恢复默认").OnClick(func() {
						st.Config = core.DefaultConfig()
						st.FormatChoice = formatToLabel(st.Config.Export.Format)
						st.MaxEntriesText = fmt.Sprintf("%d", st.Config.History.MaxEntries)
						st.RefreshConflicts()
						st.StatusMessage = "已恢复默认设置"
						c.Invalidate()
					}).Clicked() {
					}
					if ui.PrimaryButton(c, "保存设置").OnClick(func() {
						st.Config.Export.Format = labelToFormat(st.FormatChoice)
						if st.Actions.SetLoginItemEnabled != nil {
							_ = st.Actions.SetLoginItemEnabled(st.Config.LaunchAtLogin)
						}
						if st.Actions.SaveConfig != nil {
							if err := st.Actions.SaveConfig(st.Config); err != nil {
								st.StatusMessage = "保存失败: " + err.Error()
							} else {
								st.StatusMessage = "配置已保存"
								c.Toast("偏好设置已保存")
							}
						} else {
							st.StatusMessage = "配置已更新"
						}
						c.Invalidate()
					}).Clicked() {
					}
				})
			})

			if st.StatusMessage != "" {
				ui.Box(c).
					Padding(6, 10).
					Radius(6).
					Background(ThemeTokens.AccentSoft).
					Border(1, ThemeTokens.Accent).
					Children(func() {
						ui.Text(c, st.StatusMessage).FontSize(11.5).TextColor(ThemeTokens.TextPrimary)
					})
			}

			// Section 1: Permissions Diagnostics
			prefsSection(c, "系统权限自检与引导", func() {
				permissionRow(c, "屏幕录制 (Screen Recording)", "用于 ScreenCaptureKit 零拷贝冻屏捕获", st.Permissions.ScreenRecording, func() {
					if st.Actions.RequestScreenRecording != nil {
						st.Permissions.ScreenRecording = st.Actions.RequestScreenRecording()
					}
					if st.Actions.OpenPermissionSettings != nil {
						_ = st.Actions.OpenPermissionSettings("screen")
					}
					c.Invalidate()
				})
				permissionRow(c, "辅助功能 (Accessibility)", "用于窗口内部按钮/输入框 UI 控件级智能吸附（未授权自动降级）", st.Permissions.Accessibility, func() {
					if st.Actions.OpenPermissionSettings != nil {
						_ = st.Actions.OpenPermissionSettings("accessibility")
					}
				})
				if ui.Button(c, "重新检测权限状态").OnClick(func() {
					if st.Actions.CheckPermissions != nil {
						st.Permissions = st.Actions.CheckPermissions()
						c.Invalidate()
					}
				}).Clicked() {
				}
			})

			// Section 2: Hotkeys & Conflict Detection
			prefsSection(c, "全局快捷键", func() {
				if len(st.Conflicts) > 0 {
					ui.Column(c).
						Padding(8, 10).
						Gap(2).
						Radius(8).
						Background(ui.RGBA(245, 158, 11, 0.16)).
						Border(1, ThemeTokens.Warning).
						Children(func() {
							ui.Text(c, "检测到快捷键冲突：").FontSize(11.5).FontWeight(600).TextColor(ThemeTokens.Warning)
							for _, msg := range st.Conflicts {
								ui.Text(c, "• "+msg).FontSize(11).TextColor(ThemeTokens.TextPrimary)
							}
						})
				}
				hotkeyRow(c, st, "智能截图", "capture", st.Config.Hotkeys.Capture)
				hotkeyRow(c, st, "悬浮贴图 (选区 / 剪贴板)", "pin", st.Config.Hotkeys.PinClipboard)
				hotkeyRow(c, st, "极速截图 OCR", "ocr", st.Config.Hotkeys.QuickOCR)
				hotkeyRow(c, st, "滚动长截图", "scroll", st.Config.Hotkeys.ScrollCapture)
				hotkeyRow(c, st, "显示/隐藏全部贴图", "toggle_pins", st.Config.Hotkeys.TogglePins)
				hotkeyRow(c, st, "解除全部贴图鼠标穿透", "clear_ct", st.Config.Hotkeys.ClearClickThrough)
			})

			// Section 3: Export Settings
			prefsSection(c, "导出与存储规则", func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).FillWidth().Children(func() {
					ui.Text(c, "保存目录").Width(110).FontSize(12.5).TextColor(ThemeTokens.TextSecondary)
					ui.TextInput(c, &st.Config.Export.SaveDir).Grow(1)
					if ui.Button(c, "选择...").OnClick(func() {
						if st.Actions.ChooseSaveDir != nil {
							if dir, err := st.Actions.ChooseSaveDir(st.Config.Export.SaveDir); err == nil && dir != "" {
								st.Config.Export.SaveDir = dir
								c.Invalidate()
							}
						}
					}).Clicked() {
					}
				})

				ui.Row(c).AlignItems(ui.Center).Gap(8).FillWidth().Children(func() {
					ui.Text(c, "命名模板").Width(110).FontSize(12.5).TextColor(ThemeTokens.TextSecondary)
					ui.TextInput(c, &st.Config.Export.NameTemplate).Grow(1)
				})
				ui.Text(c, "支持变量: {date} {time} {app}").FontSize(10.5).TextColor(ThemeTokens.TextMuted)

				ui.Row(c).AlignItems(ui.Center).Gap(8).FillWidth().Children(func() {
					ui.Text(c, "导出格式").Width(110).FontSize(12.5).TextColor(ThemeTokens.TextSecondary)
					if ui.Select(c, &st.FormatChoice, []string{"PNG", "JPEG", "WebP"}).Changed() {
						st.Config.Export.Format = labelToFormat(st.FormatChoice)
						c.Invalidate()
					}
				})

				if st.FormatChoice == "JPEG" {
					q := float64(st.Config.Export.JPEGQuality)
					if q < 1 {
						q = 90
					}
					ui.Row(c).AlignItems(ui.Center).Gap(8).FillWidth().Children(func() {
						ui.Text(c, "JPEG 质量").Width(110).FontSize(12.5).TextColor(ThemeTokens.TextSecondary)
						if ui.Slider(c, &q, 10, 100).Grow(1).Changed() {
							st.Config.Export.JPEGQuality = int(math.Round(q))
							c.Invalidate()
						}
						ui.Textf(c, "%d%%", st.Config.Export.JPEGQuality).Width(42).FontSize(12).TextColor(ThemeTokens.TextPrimary)
					})
				}

				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).FillWidth().Children(func() {
					ui.Text(c, "Retina 2x 原生分辨率导出").FontSize(12.5).TextColor(ThemeTokens.TextPrimary)
					ui.Switch(c, &st.Config.Export.RetinaScale)
				})
				ui.Checkbox(c, &st.Config.AutoCopyOnDone, "完成截图或标注后自动写入剪贴板")
			})

			// Section 4: General & History
			prefsSection(c, "通用与历史缓存", func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).FillWidth().Children(func() {
					ui.Column(c).Gap(2).Children(func() {
						ui.Text(c, "开机自动启动 (SMAppService)").FontSize(12.5).TextColor(ThemeTokens.TextPrimary)
						ui.Text(c, "常驻菜单栏待机，响应速度 < 16 ms").FontSize(10.5).TextColor(ThemeTokens.TextMuted)
					})
					ui.Switch(c, &st.Config.LaunchAtLogin)
				})

				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).FillWidth().Children(func() {
					ui.Checkbox(c, &st.Config.History.Enabled, "启用低内存 LRU 磁盘历史记录")
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "保留上限:").FontSize(12).TextColor(ThemeTokens.TextSecondary)
						ui.Textf(c, "%d 条", st.Config.History.MaxEntries).FontSize(12).FontWeight(600).TextColor(ThemeTokens.TextPrimary)
						if ui.Button(c, "-").OnClick(func() {
							if st.Config.History.MaxEntries > 5 {
								st.Config.History.MaxEntries -= 5
								c.Invalidate()
							}
						}).Clicked() {
						}
						if ui.Button(c, "+").OnClick(func() {
							if st.Config.History.MaxEntries < 200 {
								st.Config.History.MaxEntries += 5
								c.Invalidate()
							}
						}).Clicked() {
						}
					})
				})
			})
		})
	})
}

func prefsSection(c *ui.Context, title string, content func()) {
	ui.Column(c).
		FillWidth().
		Padding(14).
		Gap(10).
		Radius(10).
		Background(ThemeTokens.SurfaceCard).
		Border(1, ThemeTokens.BorderSubtle).
		Children(func() {
			ui.Text(c, title).FontSize(13.5).FontWeight(700).TextColor(ThemeTokens.TextPrimary)
			content()
		})
}

func permissionRow(c *ui.Context, name, desc string, granted bool, onOpen func()) {
	statusText := "未授权"
	dotCol := ThemeTokens.Warning
	if granted {
		statusText = "已授权"
		dotCol = ThemeTokens.Success
	}
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).FillWidth().Children(func() {
		ui.Column(c).Gap(2).Grow(1).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(8).Height(8).Radius(4).Background(dotCol)
				ui.Text(c, name).FontSize(12.5).FontWeight(600).TextColor(ThemeTokens.TextPrimary)
				ui.Text(c, statusText).FontSize(11).TextColor(dotCol)
			})
			ui.Text(c, desc).FontSize(11).TextColor(ThemeTokens.TextMuted)
		})
		if !granted {
			ui.Button(c, "前往授权").OnClick(onOpen)
		}
	})
}

func hotkeyRow(c *ui.Context, st *PrefsState, label, field, current string) {
	recording := st.RecordingField == field
	btnText := current
	if btnText == "" {
		btnText = "未设置"
	}
	if recording {
		btnText = "请按下组合键 (Esc 取消)..."
	}
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).FillWidth().Children(func() {
		ui.Text(c, label).FontSize(12.5).TextColor(ThemeTokens.TextPrimary)
		btn := ui.ButtonBase(c).
			Padding(5, 12).
			Radius(6).
			Background(func() ui.Color {
				if recording {
					return ThemeTokens.AccentSoft
				}
				return ThemeTokens.SurfaceElevated
			}()).
			Border(1, func() ui.Color {
				if recording {
					return ThemeTokens.Accent
				}
				return ThemeTokens.BorderBright
			}()).
			OnClick(func() {
				if st.RecordingField == field {
					st.RecordingField = ""
				} else {
					st.RecordingField = field
				}
				c.Invalidate()
			})
		btn.Children(func() {
			ui.Text(c, btnText).FontSize(11.5).FontWeight(600).TextColor(ThemeTokens.TextPrimary)
		})
	})
}

func setRecordedHotkey(hk *core.HotkeyConfig, field, val string) {
	switch field {
	case "capture":
		hk.Capture = val
	case "pin":
		hk.PinClipboard = val
	case "ocr":
		hk.QuickOCR = val
	case "scroll":
		hk.ScrollCapture = val
	case "toggle_pins":
		hk.TogglePins = val
	case "clear_ct":
		hk.ClearClickThrough = val
	}
}

func formatAccelerator(mods ui.Modifiers, key ui.Key) (string, bool) {
	if key == ui.KeyUnknown {
		return "", false
	}
	var parts []string
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Control")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Option")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "Command")
	}
	keyName := uiKeyName(key)
	if keyName == "" {
		return "", false
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+"), true
}

func uiKeyName(k ui.Key) string {
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA)))
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0)))
	}
	switch k {
	case ui.KeySpace:
		return "Space"
	case ui.KeyF1:
		return "F1"
	case ui.KeyF2:
		return "F2"
	case ui.KeyF3:
		return "F3"
	case ui.KeyF4:
		return "F4"
	case ui.KeyF5:
		return "F5"
	case ui.KeyF6:
		return "F6"
	case ui.KeyF7:
		return "F7"
	case ui.KeyF8:
		return "F8"
	case ui.KeyF9:
		return "F9"
	case ui.KeyF10:
		return "F10"
	case ui.KeyF11:
		return "F11"
	case ui.KeyF12:
		return "F12"
	}
	return ""
}

func detectBasicHotkeyConflicts(hk core.HotkeyConfig) []string {
	seen := make(map[string]string)
	entries := []struct{ name, val string }{
		{"智能截图", hk.Capture},
		{"剪贴板贴图", hk.PinClipboard},
		{"极速 OCR", hk.QuickOCR},
		{"滚动长截图", hk.ScrollCapture},
		{"显示/隐藏贴图", hk.TogglePins},
		{"解除鼠标穿透", hk.ClearClickThrough},
	}
	var out []string
	for _, e := range entries {
		norm := strings.ToLower(strings.TrimSpace(e.val))
		if norm == "" {
			continue
		}
		if prev, ok := seen[norm]; ok {
			out = append(out, fmt.Sprintf("%s 与 %s 使用了相同快捷键 (%s)", prev, e.name, e.val))
		} else {
			seen[norm] = e.name
		}
		switch norm {
		case "cmd+shift+3", "command+shift+3", "cmd+shift+4", "command+shift+4", "cmd+shift+5", "command+shift+5", "cmd+q", "command+q":
			out = append(out, fmt.Sprintf("%s (%s) 与 macOS 系统快捷键冲突", e.name, e.val))
		}
	}
	return out
}

func formatToLabel(f core.ExportFormat) string {
	switch f {
	case core.FormatJPEG:
		return "JPEG"
	case core.FormatWebP:
		return "WebP"
	default:
		return "PNG"
	}
}

func labelToFormat(s string) core.ExportFormat {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "JPEG", "JPG":
		return core.FormatJPEG
	case "WEBP":
		return core.FormatWebP
	default:
		return core.FormatPNG
	}
}
