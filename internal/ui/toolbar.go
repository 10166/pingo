package ui

import (
	"fmt"
	"math"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo/ui"
)

// ToolbarPlacement describes where the floating annotation toolbar docked.
type ToolbarPlacement uint8

const (
	ToolbarBelow ToolbarPlacement = iota
	ToolbarAbove
	ToolbarInside
)

// ToolbarLayout holds the computed toolbar position and placement mode.
type ToolbarLayout struct {
	Rect      core.LogicalRect
	Placement ToolbarPlacement
	FlipPopUp bool // True when style popover should open upward instead of downward
}

// ComputeToolbarLayout computes the smart-avoidance toolbar position for a selection rectangle.
func ComputeToolbarLayout(sel, screen core.LogicalRect, toolbarW, toolbarH float64) ToolbarLayout {
	const gap = 10.0
	const margin = 8.0

	if toolbarW <= 0 {
		toolbarW = 700
	}
	if toolbarH <= 0 {
		toolbarH = 44
	}

	x := sel.X + (sel.W-toolbarW)/2
	if x < screen.X+margin {
		x = screen.X + margin
	}
	if x+toolbarW > screen.Right()-margin {
		x = math.Max(screen.X+margin, screen.Right()-margin-toolbarW)
	}

	// Prefer below selection.
	belowY := sel.Bottom() + gap
	if belowY+toolbarH <= screen.Bottom()-margin {
		return ToolbarLayout{
			Rect:      core.LogicalRect{X: x, Y: belowY, W: toolbarW, H: toolbarH},
			Placement: ToolbarBelow,
			FlipPopUp: belowY+toolbarH+70 > screen.Bottom()-margin,
		}
	}

	// Flip above selection if bottom lacks room.
	aboveY := sel.Y - gap - toolbarH
	if aboveY >= screen.Y+margin {
		return ToolbarLayout{
			Rect:      core.LogicalRect{X: x, Y: aboveY, W: toolbarW, H: toolbarH},
			Placement: ToolbarAbove,
			FlipPopUp: true,
		}
	}

	// Fallback: dock inside the bottom of the selection.
	insideY := sel.Bottom() - margin - toolbarH
	if insideY < sel.Y+margin {
		insideY = sel.Y + margin
	}
	insideY = clampFloat(insideY, screen.Y+margin, maxFloat(screen.Y+margin, screen.Bottom()-margin-toolbarH))
	return ToolbarLayout{
		Rect:      core.LogicalRect{X: x, Y: insideY, W: toolbarW, H: toolbarH},
		Placement: ToolbarInside,
		FlipPopUp: true,
	}
}

// ToolbarView renders the smart-avoidance floating annotation toolbar and optional style bar.
func ToolbarView(c *ui.Context, st *OverlayState, actions OverlayActions) {
	if st == nil || !st.HasSelection {
		return
	}

	winW, winH := c.Size()
	if winW <= 0 {
		winW = float32(st.Display.Bounds.W)
	}
	if winH <= 0 {
		winH = float32(st.Display.Bounds.H)
	}
	if winW <= 0 {
		winW = 1440
	}
	if winH <= 0 {
		winH = 900
	}

	const toolbarW = 700.0
	const toolbarH = 44.0
	screen := core.LogicalRect{W: float64(winW), H: float64(winH)}
	layout := ComputeToolbarLayout(st.Selection, screen, minFloat(toolbarW, float64(winW)-16), toolbarH)
	st.ToolbarRect = layout.Rect

	activeTool := core.ToolSelect
	style := DefaultAnnotationStyle()
	canUndo, canRedo := false, false
	if st.Doc != nil {
		activeTool = st.Doc.ActiveTool()
		style = st.Doc.Style()
		canUndo = st.Doc.CanUndo()
		canRedo = st.Doc.CanRedo()
	}

	bar := ui.Row(c).
		Absolute().
		Left(float32(layout.Rect.X)).
		Top(float32(layout.Rect.Y)).
		Height(float32(layout.Rect.H)).
		Padding(4, 8).
		Gap(2).
		AlignItems(ui.Center).
		Radius(11).
		Background(ThemeTokens.SurfaceGlass).
		Border(1, ThemeTokens.BorderBright).
		Shadow(0, 8, 22, 0, ThemeTokens.ShadowColor).
		ZIndex(20)

	bar.Children(func() {
		// 12 Annotation Tools
		for _, meta := range AllTools {
			tm := meta
			selected := activeTool == tm.Tool
			bg := ui.Color{}
			fg := ThemeTokens.TextSecondary
			if selected {
				bg = ThemeTokens.Accent
				fg = ui.RGB(255, 255, 255)
			}
			btn := ui.ButtonBase(c).
				Width(26).
				Height(28).
				Shrink(0).
				Radius(6).
				Background(bg).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Tooltip(tm.Tooltip)
			if !selected && btn.Hovered() {
				btn.Background(ThemeTokens.SurfaceHover)
			}
			btn.OnClick(func() {
				if st.Doc != nil {
					st.Doc.SetActiveTool(tm.Tool)
					if tm.Tool != core.ToolSelect {
						st.ShowStylePopover = true
					}
					c.Invalidate()
				}
			})
			btn.Children(func() {
				ui.Text(c, tm.Glyph).FontSize(13).FontWeight(600).TextColor(fg)
			})
		}

		// Divider
		ui.Box(c).Width(1).Height(22).Shrink(0).MarginX(3).Background(ThemeTokens.BorderSubtle)

		// Style swatch trigger
		ui.ButtonBase(c).
			Width(24).
			Height(24).
			Shrink(0).
			Radius(12).
			Background(ToUIColor(style.Color)).
			Border(2, ThemeTokens.BorderBright).
			Tooltip("颜色与粗细").
			OnClick(func() {
				st.ShowStylePopover = !st.ShowStylePopover
				c.Invalidate()
			})

		// Undo / Redo
		toolbarIconButton(c, "↶", "撤销 (Cmd+Z)", !canUndo, func() {
			if st.Doc != nil && st.Doc.Undo() {
				c.Invalidate()
			}
		})
		toolbarIconButton(c, "↷", "重做 (Cmd+Shift+Z)", !canRedo, func() {
			if st.Doc != nil && st.Doc.Redo() {
				c.Invalidate()
			}
		})

		// Divider
		ui.Box(c).Width(1).Height(22).Shrink(0).MarginX(3).Background(ThemeTokens.BorderSubtle)

		// OCR, Scroll, Pin, Save, Cancel, Copy
		toolbarActionPill(c, "OCR", "识别文字与二维码 (Cmd+O)", false, func() {
			triggerOverlayOCR(c, st)
		})
		toolbarActionPill(c, "长图", "滚动长截图", false, func() {
			if actions.OnStartScroll != nil {
				actions.OnStartScroll(st.Selection)
			}
		})
		toolbarActionPill(c, "贴图", "生成悬浮贴图 (⌃2)", false, func() {
			if actions.OnPin != nil {
				actions.OnPin(st.Selection, st.annotationItems())
			}
		})
		toolbarActionPill(c, "保存", "保存文件 (Cmd+S)", false, func() {
			if actions.OnSave != nil {
				actions.OnSave(st.Selection, st.annotationItems())
			}
		})
		toolbarIconButton(c, "✕", "取消 (Esc)", false, func() {
			if actions.OnCancel != nil {
				actions.OnCancel()
			}
		})
		toolbarActionPill(c, "复制", "复制图像 (Return)", true, func() {
			if actions.OnCopy != nil {
				actions.OnCopy(st.Selection, st.annotationItems())
			}
		})
	})

	// Secondary Style Bar (colors, stroke width, font size, blur/mosaic radius)
	if st.ShowStylePopover && st.Doc != nil {
		popW := float32(430)
		popH := float32(40)
		popX := clampFloat32(float32(layout.Rect.X), 8, maxFloat32(8, winW-popW-8))
		popY := float32(layout.Rect.Bottom() + 6)
		if layout.FlipPopUp {
			popY = float32(layout.Rect.Y) - popH - 6
		}
		popY = clampFloat32(popY, 8, maxFloat32(8, winH-popH-8))

		ui.Row(c).
			Absolute().
			Left(popX).
			Top(popY).
			Width(popW).
			Height(popH).
			Padding(4, 10).
			Gap(6).
			AlignItems(ui.Center).
			Radius(9).
			Background(ThemeTokens.SurfaceElevated).
			Border(1, ThemeTokens.BorderBright).
			Shadow(0, 6, 16, 0, ThemeTokens.ShadowColor).
			ZIndex(22).
			Children(func() {
				// 8 Preset Colors
				for _, col := range AnnotationColorPalette {
					swatchCol := col
					isCurrent := style.Color == swatchCol
					borderCol := ThemeTokens.BorderSubtle
					bw := float32(1)
					if isCurrent {
						borderCol = ui.RGB(255, 255, 255)
						bw = 2
					}
					ui.ButtonBase(c).
						Width(18).
						Height(18).
						Radius(9).
						Background(ToUIColor(swatchCol)).
						Border(bw, borderCol).
						OnClick(func() {
							s := st.Doc.Style()
							s.Color = swatchCol
							st.Doc.SetStyle(s)
							c.Invalidate()
						})
				}

				ui.Box(c).Width(1).Height(20).MarginX(2).Background(ThemeTokens.BorderSubtle)

				// Stroke width / Font size / Blur strength control
				switch activeTool {
				case core.ToolText:
					for _, fs := range []float64{14, 18, 24, 32} {
						size := fs
						active := math.Abs(style.FontSize-size) < 0.5
						toolbarActionPill(c, fmt.Sprintf("%dpt", int(size)), "字号", active, func() {
							s := st.Doc.Style()
							s.FontSize = size
							st.Doc.SetStyle(s)
							c.Invalidate()
						})
					}
				case core.ToolMosaic, core.ToolBlur:
					for _, level := range []struct {
						label  string
						block  int
						radius float64
					}{
						{"弱", 8, 6},
						{"中", 14, 12},
						{"强", 22, 20},
					} {
						lv := level
						active := (activeTool == core.ToolMosaic && style.MosaicBlock == lv.block) ||
							(activeTool == core.ToolBlur && math.Abs(style.BlurRadius-lv.radius) < 1)
						toolbarActionPill(c, lv.label, "遮挡强度", active, func() {
							s := st.Doc.Style()
							s.MosaicBlock = lv.block
							s.BlurRadius = lv.radius
							st.Doc.SetStyle(s)
							c.Invalidate()
						})
					}
				default:
					for _, sw := range []float64{2, 4, 7, 10} {
						wVal := sw
						active := math.Abs(style.StrokeWidth-wVal) < 0.5
						btn := ui.ButtonBase(c).
							Width(24).
							Height(24).
							Radius(6).
							Background(func() ui.Color {
								if active {
									return ThemeTokens.AccentSoft
								}
								return ui.Color{}
							}()).
							AlignItems(ui.Center).
							Justify(ui.Center).
							OnClick(func() {
								s := st.Doc.Style()
								s.StrokeWidth = wVal
								st.Doc.SetStyle(s)
								c.Invalidate()
							})
						btn.Children(func() {
							dot := float32(wVal) + 3
							if dot > 13 {
								dot = 13
							}
							ui.Box(c).Width(dot).Height(dot).Radius(dot / 2).Background(ThemeTokens.TextPrimary)
						})
					}
				}
			})
	}
}

func toolbarIconButton(c *ui.Context, glyph, tip string, disabled bool, onClick func()) {
	fg := ThemeTokens.TextPrimary
	if disabled {
		fg = ThemeTokens.TextMuted
	}
	btn := ui.ButtonBase(c).
		Width(26).
		Height(28).
		Shrink(0).
		Radius(6).
		Disabled(disabled).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Tooltip(tip)
	if !disabled && btn.Hovered() {
		btn.Background(ThemeTokens.SurfaceHover)
	}
	btn.OnClick(onClick)
	btn.Children(func() {
		ui.Text(c, glyph).FontSize(14).TextColor(fg)
	})
}

func toolbarActionPill(c *ui.Context, label, tip string, primary bool, onClick func()) {
	bg := ThemeTokens.SurfaceCard
	hoverBg := ThemeTokens.SurfaceHover
	fg := ThemeTokens.TextPrimary
	if primary {
		bg = ThemeTokens.Accent
		hoverBg = ui.RGB(79, 146, 252)
		fg = ui.RGB(255, 255, 255)
	}
	btn := ui.ButtonBase(c).
		Height(28).
		Shrink(0).
		Padding(0, 9).
		Radius(6).
		Background(bg).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Tooltip(tip)
	if btn.Hovered() {
		btn.Background(hoverBg)
	}
	btn.OnClick(onClick)
	btn.Children(func() {
		ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
	})
}

// InlineTextEditorView renders the IME-aware inline text input at the clicked annotation position.
func InlineTextEditorView(c *ui.Context, st *OverlayState) {
	if st == nil || !st.EditingText {
		return
	}
	style := DefaultAnnotationStyle()
	if st.Doc != nil {
		style = st.Doc.Style()
	}
	x := float32(st.Selection.X + st.TextAnchor.X)
	y := float32(st.Selection.Y + st.TextAnchor.Y)
	fs := float32(style.FontSize)
	if fs <= 0 {
		fs = 16
	}

	commit := func() {
		if st.TextDraft != "" && st.Doc != nil {
			item := core.AnnotationItem{
				Tool:   core.ToolText,
				Points: []core.LogicalPoint{st.TextAnchor},
				Bounds: core.LogicalRect{
					X: st.TextAnchor.X,
					Y: st.TextAnchor.Y,
					W: math.Max(40, float64(len([]rune(st.TextDraft)))*style.FontSize*0.65),
					H: style.FontSize * 1.4,
				},
				Text:  st.TextDraft,
				Style: style,
			}
			st.Doc.AddItem(item)
		}
		st.EditingText = false
		st.TextDraft = ""
		c.Invalidate()
	}

	ui.Row(c).
		Absolute().
		Left(x).
		Top(y).
		Gap(4).
		Padding(4, 6).
		Radius(6).
		Background(ThemeTokens.SurfaceElevated).
		Border(1.5, ThemeTokens.Accent).
		AlignItems(ui.Center).
		Children(func() {
			in := ui.TextInput(c, &st.TextDraft).
				AutoFocus().
				MinWidth(140).
				FontSize(fs).
				TextColor(ToUIColor(style.Color)).
				Placeholder("输入文字 (支持中文输入法)...")
			if in.Submitted() {
				commit()
			}
			toolbarActionPill(c, "确定", "提交文字", true, commit)
		})
}
