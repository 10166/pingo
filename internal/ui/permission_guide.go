package ui

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// The welcome screen reuses the preferences window. Opening preferences
// normally again restores its sidebar, including the same permission controls.
func (pc *PrefsWindowController) OpenPermissionGuide() { pc.OpenTab(prefsTabGuide) }

func (pc *PrefsWindowController) HidePermissionGuide() {
	if pc.state.ActiveTab == prefsTabGuide {
		pc.Hide()
	}
}

func (pc *PrefsWindowController) StopPermissionGuide() { pc.state.stopPermissionGuide() }

func (st *PrefsState) stopPermissionGuide() {
	if st.guideCancel != nil {
		st.guideCancel()
		st.guideCancel = nil
	}
}

func (st *PrefsState) refreshPermissions() {
	if st.Actions.CheckPermissions != nil {
		st.Permissions = st.Actions.CheckPermissions()
		if st.Permissions.ScreenRecording {
			st.screenOpened = false
		}
		if st.Permissions.ScreenRecording && st.Permissions.Accessibility {
			st.permissionError = ""
		}
		st.Touch()
	}
}

func (st *PrefsState) guidePermission(c *ui.Context, kind string) {
	st.stopPermissionGuide()
	st.permissionError = ""
	if kind == "screen" {
		st.screenOpened = true
	}
	st.Touch()
	if st.Actions.GuidePermission == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.guideCancel = cancel
	go func() {
		err := st.Actions.GuidePermission(ctx, kind)
		if ctx.Err() != nil {
			return
		}
		c.Post(func() {
			if ctx.Err() != nil {
				return // a different pane or a closed window
			}
			st.stopPermissionGuide()
			if err != nil {
				st.permissionError = "无法打开系统设置，请在「隐私与安全性」中手动开启。"
			}
			st.refreshPermissions()
		})
	}()
}

func permissionWelcome(st *PrefsState, close func()) {
	c := ui.Current()
	pal := makePrefsPalette(c.Theme, func() bool { return false })
	ui.Shortcut(0, ui.KeyEscape, close)
	ui.Shortcut(PrimaryMod(), ui.KeyW, close)
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.Canvas)).Children(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(48)).DragWindow()
		ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill), style.Padding(0, 54, 26, 54)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(20)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					permissionAppIcon(st.Actions.AppBundle, 68, pal)
					ui.Text("欢迎使用 PinGo").Style(style.FontSize(23), style.FontWeight(700), style.TextColor(pal.TextPrimary))
					ui.Text(func() string {
						st.ver.Get()
						if st.Permissions.ScreenRecording {
							if shortcut := st.Config.Hotkeys.Capture; shortcut != "" {
								return "已可截图，按 " + shortcut + " 开始，按 Esc 取消。"
							}
							return "已可截图，点击菜单栏中的 PinGo 图标开始。"
						}
						return "先允许 PinGo 录制屏幕，即可使用截图和文字识别。"
					}).Style(style.FontSize(13), style.TextColor(pal.TextSecondary))
				})
				permissionControls(st, pal, close)
			})
		})
	})
}

// The native panel under System Settings is the primary drag source.
// Keep the app itself draggable here too, for side-by-side windows.
func permissionAppIcon(bundle string, size float32, pal prefsThemePalette) {
	icon := ui.Box().Style(style.Width(size), style.Height(size), style.Align(style.Center), style.Justify(style.Center))
	var bitmap *ui.Bitmap
	if bundle != "" {
		if files, err := transfer.FileData(bundle); err == nil {
			icon.DragData(files).Tooltip("拖到系统设置的权限列表").Style(style.Cursor(style.CursorGrab))
		}
		if mygo.App.IsReady() {
			if data, err := mygo.Shell.FileIcon(bundle, int(size*2)); err == nil {
				bitmap, _ = ui.DecodeBitmap(data)
			}
		}
	}
	icon.Children(func() {
		if bitmap != nil {
			ui.Image(bitmap).Fit(ui.Contain).Style(style.Width(size), style.Height(size))
		} else {
			ui.Icon(loadPrefsIcons().logo).Style(style.Width(size*0.75), style.Height(size*0.75), style.TextColor(pal.Accent))
		}
	})
}

func permissionControls(st *PrefsState, pal prefsThemePalette, close func()) {
	c := ui.Current()
	screen := func() bool { st.ver.Get(); return st.Permissions.ScreenRecording }
	ax := func() bool { st.ver.Get(); return st.Permissions.Accessibility }
	prefsGroup(pal, "", func() {
		permissionRowModern(pal, "屏幕录制 · 必需", "允许 PinGo 截取屏幕画面。", true, screen, func() {
			st.guidePermission(c, "screen")
		})
		prefsDivider(pal)
		permissionRowModern(pal, "辅助功能 · 可选", "截图时自动吸附按钮和输入框。不开启也能截图。", false, ax, func() {
			st.guidePermission(c, "accessibility")
		})
	})
	ui.Show(func() bool { return !screen() || !ax() }, func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(12), style.Radius(10), style.Background(pal.AccentSoft), style.Align(style.Center)).Children(func() {
			if close == nil {
				permissionAppIcon(st.Actions.AppBundle, 42, pal)
			} else {
				ui.Icon(loadPrefsIcons().permissions).Style(style.Width(22), style.Height(22), style.TextColor(pal.Accent))
			}
			ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
				ui.Text("在系统设置中打开 PinGo 的开关").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.TextPrimary))
				hint := "列表里没有 PinGo？把设置窗口下方的 PinGo 图标拖进列表，再打开开关。"
				if st.Actions.AppBundle == "" {
					hint = "如果从终端运行，请为启动 PinGo 的终端应用授权。"
				}
				ui.Text(hint).Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
			})
		})
	})
	ui.Show(func() bool { st.ver.Get(); return st.permissionError != "" || st.screenOpened && !screen() }, func() {
		ui.Text(func() string {
			st.ver.Get()
			if st.permissionError != "" {
				return st.permissionError
			}
			return "已开启屏幕录制但仍显示未授权？请重启 PinGo 使权限生效。"
		}).Style(style.FontSize(12), style.TextColor(pal.Warning))
	})
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Button("重新检测权限").Key("recheck_perms").OnClick(func() {
			st.permissionError = ""
			st.refreshPermissions()
		})
		ui.Box().Style(style.Grow(1))
		ui.Show(func() bool { st.ver.Get(); return st.screenOpened && !screen() && st.Actions.Restart != nil }, func() {
			ui.Button("重启 PinGo").OnClick(func() {
				if err := st.Actions.Restart(); err != nil {
					st.permissionError = err.Error()
					st.Touch()
				}
			})
		})
		if close != nil {
			ui.Show(screen, func() {
				ui.PrimaryButton("开始使用").OnClick(close)
			}, func() {
				ui.Button("稍后设置").OnClick(close)
			})
		}
	})
}
