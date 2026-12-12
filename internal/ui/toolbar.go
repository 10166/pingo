package ui

import (
	"fmt"
	"math"

	"github.com/10166/pingo/internal/core"
	s "github.com/egoist/mygo/style"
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

// alwaysActive marks a pill that keeps the primary (accent) look.
var alwaysActive = func() bool { return true }

// Looks of the toolbar's buttons over their own while hovered, made once: the
// attributes of a state, as a Hover, are constants, so a look that depends on
// the state is switched on with When.
var (
	toolLookHover   = s.Hover(s.Background(ThemeTokens.SurfaceHover))
	toolLookCurrent = s.Of(s.Background(ThemeTokens.Accent), s.Hover(s.Background(ThemeTokens.Accent)))
	pillLookHover   = s.Hover(s.Background(ThemeTokens.SurfaceHover))
	pillLookActive  = s.Of(s.Background(ThemeTokens.Accent), s.Hover(s.Background(s.RGB(79, 146, 252))))
	noHover         = s.Hover()
)

// ToolbarView renders the smart-avoidance floating annotation toolbar and optional style bar.
// It is made while the toolbar is shown; every part follows the overlay state through
// the signals st.Touch bumps.
func ToolbarView(st *OverlayState, actions OverlayActions) {
	if st == nil {
		return
	}

	const toolbarW = 700.0
	const toolbarH = 44.0

	// The layout follows the selection and the window size; st.ToolbarRect mirrors it
	// for the canvas hit test.
	layout := ui.NewMemo(func() ToolbarLayout {
		st.ver.Get()
		w, h := overlayWinSize(st)
		screen := core.LogicalRect{W: float64(w), H: float64(h)}
		return ComputeToolbarLayout(st.Selection, screen, minFloat(toolbarW, float64(w)-16), toolbarH)
	})
	ui.Watch(layout.Get, func(l, _ ToolbarLayout) { st.ToolbarRect = l.Rect })

	bar := ui.Row().
		Style(
			s.Position(s.Absolute),
			s.Left(func() float32 { return float32(layout.Get().Rect.X) }),
			s.Top(func() float32 { return float32(layout.Get().Rect.Y) }),
			s.Height(toolbarH),
			s.Padding(4, 8), s.Gap(2), s.Align(s.Center), s.Radius(11),
			s.Background(ThemeTokens.SurfaceGlass),
			s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderBright),
			s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: 0, Color: ThemeTokens.ShadowColor}),
			s.ZIndex(20),
		)

	bar.Children(func() {
		// 12 Annotation Tools
		for _, meta := range AllTools {
			tm := meta
			isCurrent := func() bool {
				st.ver.Get()
				return st.activeTool() == tm.Tool
			}
			ui.ButtonBase().
				Style(
					s.Width(26), s.Height(28), s.NoShrink(true), s.Radius(6),
					s.Background(s.Transparent),
					toolLookHover,
					s.When(isCurrent, toolLookCurrent),
					s.Align(s.Center), s.Justify(s.Center),
				).
				Tooltip(tm.Tooltip).
				OnClick(func() {
					if st.Doc != nil {
						st.Doc.SetActiveTool(tm.Tool)
						if tm.Tool != core.ToolSelect {
							st.ShowStylePopover = true
						}
						st.Touch()
					}
				}).
				Children(func() {
					ui.Text(tm.Glyph).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(func() s.Color {
						if isCurrent() {
							return s.RGB(255, 255, 255)
						}
						return ThemeTokens.TextSecondary
					}))
				})
		}

		// Divider
		ui.Box().Style(s.Width(1), s.Height(22), s.NoShrink(true), s.Margin(0, 3, 0, 3), s.Background(ThemeTokens.BorderSubtle))

		// Style swatch trigger
		ui.ButtonBase().
			Style(
				s.Width(24), s.Height(24), s.NoShrink(true), s.Radius(12),
				s.Background(func() s.Color {
					st.ver.Get()
					if st.Doc == nil {
						return ToUIColor(DefaultAnnotationStyle().Color)
					}
					return ToUIColor(st.Doc.Style().Color)
				}),
				s.BorderWidth(2), s.BorderColor(ThemeTokens.BorderBright),
			).
			Tooltip("颜色与粗细").
			OnClick(func() {
				st.ShowStylePopover = !st.ShowStylePopover
				st.Touch()
			})

		// Undo / Redo
		toolbarIconButton("↶", platformText("撤销 (Cmd+Z)", "撤销 (Ctrl+Z)"), func() bool {
			st.ver.Get()
			return st.Doc == nil || !st.Doc.CanUndo()
		}, func() {
			if st.Doc != nil && st.Doc.Undo() {
				st.Touch()
			}
		})
		toolbarIconButton("↷", platformText("重做 (Cmd+Shift+Z)", "重做 (Ctrl+Shift+Z)"), func() bool {
			st.ver.Get()
			return st.Doc == nil || !st.Doc.CanRedo()
		}, func() {
			if st.Doc != nil && st.Doc.Redo() {
				st.Touch()
			}
		})

		// Divider
		ui.Box().Style(s.Width(1), s.Height(22), s.NoShrink(true), s.Margin(0, 3, 0, 3), s.Background(ThemeTokens.BorderSubtle))

		// OCR, Scroll, Pin, Save, Cancel, Copy
		toolbarActionPill("OCR", platformText("识别文字与二维码 (Cmd+O)", "识别文字与二维码 (Ctrl+O)"), nil, func() {
			triggerOverlayOCR(st)
		})
		toolbarActionPill("长图", "滚动长截图", nil, func() {
			if actions.OnStartScroll != nil {
				actions.OnStartScroll(st.Selection)
			}
		})
		toolbarActionPill("贴图", platformText("生成悬浮贴图 (⌃2)", "生成悬浮贴图 (Alt+2)"), nil, func() {
			if actions.OnPin != nil {
				actions.OnPin(st.Selection, st.annotationItems())
			}
		})
		toolbarActionPill("保存", platformText("保存文件 (Cmd+S)", "保存文件 (Ctrl+S)"), nil, func() {
			if actions.OnSave != nil {
				actions.OnSave(st.Selection, st.annotationItems())
			}
		})
		toolbarIconButton("✕", "取消 (Esc)", nil, func() {
			if actions.OnCancel != nil {
				actions.OnCancel()
			}
		})
		toolbarActionPill("复制", "复制图像 (Return)", alwaysActive, func() {
			if actions.OnCopy != nil {
				actions.OnCopy(st.Selection, st.annotationItems())
			}
		})
	})

	// Secondary Style Bar (colors, stroke width, font size, blur/mosaic radius).
	// It is made for one showing of the popover, so the palette is read once; the
	// chosen swatch and the per-tool options follow the document's style.
	ui.Show(func() bool {
		st.ver.Get()
		return st.ShowStylePopover && st.Doc != nil
	}, func() {
		const popW = float32(430)
		const popH = float32(40)
		popX := func() float32 {
			w, _ := overlayWinSize(st)
			return clampFloat32(float32(layout.Get().Rect.X), 8, maxFloat32(8, w-popW-8))
		}
		popY := func() float32 {
			_, h := overlayWinSize(st)
			l := layout.Get()
			y := float32(l.Rect.Bottom() + 6)
			if l.FlipPopUp {
				y = float32(l.Rect.Y) - popH - 6
			}
			return clampFloat32(y, 8, maxFloat32(8, h-popH-8))
		}

		ui.Row().
			Style(
				s.Position(s.Absolute),
				s.Left(popX), s.Top(popY), s.Width(popW), s.Height(popH),
				s.Padding(4, 10), s.Gap(6), s.Align(s.Center), s.Radius(9),
				s.Background(ThemeTokens.SurfaceElevated),
				s.BorderWidth(1), s.BorderColor(ThemeTokens.BorderBright),
				s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 16, Spread: 0, Color: ThemeTokens.ShadowColor}),
				s.ZIndex(22),
			).
			Children(func() {
				// 8 Preset Colors
				for _, col := range AnnotationColorPalette {
					swatchCol := col
					isCurrentColor := func() bool {
						st.ver.Get()
						return st.Doc != nil && st.Doc.Style().Color == swatchCol
					}
					ui.ButtonBase().
						Style(
							s.Width(18), s.Height(18), s.Radius(9), s.Background(ToUIColor(swatchCol)),
							s.BorderWidth(func() float32 {
								if isCurrentColor() {
									return 2
								}
								return 1
							}),
							s.BorderColor(func() s.Color {
								if isCurrentColor() {
									return s.RGB(255, 255, 255)
								}
								return ThemeTokens.BorderSubtle
							}),
						).
						OnClick(func() {
							if st.Doc == nil {
								return
							}
							style := st.Doc.Style()
							style.Color = swatchCol
							st.Doc.SetStyle(style)
							st.Touch()
						})
				}

				ui.Box().Style(s.Width(1), s.Height(20), s.Margin(0, 2, 0, 2), s.Background(ThemeTokens.BorderSubtle))

				// Stroke width / Font size / Blur strength control, chosen by the
				// active tool; the options are made again when that tool changes.
				ui.DynamicOn(func() core.ToolType {
					st.ver.Get()
					return st.activeTool()
				}, func(tool core.ToolType) {
					setStyle := func(change func(style *core.AnnotationStyle)) {
						if st.Doc == nil {
							return
						}
						style := st.Doc.Style()
						change(&style)
						st.Doc.SetStyle(style)
						st.Touch()
					}
					switch tool {
					case core.ToolText:
						for _, fs := range []float64{14, 18, 24, 32} {
							size := fs
							toolbarActionPill(fmt.Sprintf("%dpt", int(size)), "字号", func() bool {
								st.ver.Get()
								return st.Doc != nil && math.Abs(st.Doc.Style().FontSize-size) < 0.5
							}, func() {
								setStyle(func(style *core.AnnotationStyle) { style.FontSize = size })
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
							toolbarActionPill(lv.label, "遮挡强度", func() bool {
								st.ver.Get()
								if st.Doc == nil {
									return false
								}
								style := st.Doc.Style()
								return (tool == core.ToolMosaic && style.MosaicBlock == lv.block) ||
									(tool == core.ToolBlur && math.Abs(style.BlurRadius-lv.radius) < 1)
							}, func() {
								setStyle(func(style *core.AnnotationStyle) {
									style.MosaicBlock = lv.block
									style.BlurRadius = lv.radius
								})
							})
						}
					default:
						for _, sw := range []float64{2, 4, 7, 10} {
							wVal := sw
							isCurrentWidth := func() bool {
								st.ver.Get()
								return st.Doc != nil && math.Abs(st.Doc.Style().StrokeWidth-wVal) < 0.5
							}
							dot := float32(wVal) + 3
							if dot > 13 {
								dot = 13
							}
							ui.ButtonBase().
								Style(
									s.Width(24), s.Height(24), s.Radius(6),
									s.Background(func() s.Color {
										if isCurrentWidth() {
											return ThemeTokens.AccentSoft
										}
										return s.Transparent
									}),
									s.Align(s.Center), s.Justify(s.Center),
								).
								OnClick(func() {
									setStyle(func(style *core.AnnotationStyle) { style.StrokeWidth = wVal })
								}).
								Children(func() {
									ui.Box().Style(s.Width(dot), s.Height(dot), s.Radius(dot/2), s.Background(ThemeTokens.TextPrimary))
								})
						}
					}
				})
			})
	})
}

// toolbarIconButton is a square glyph button. disabled is followed; nil means never disabled.
func toolbarIconButton(glyph, tip string, disabled func() bool, onClick func()) {
	isDisabled := func() bool { return disabled != nil && disabled() }
	ui.ButtonBase().
		Style(
			s.Width(26), s.Height(28), s.NoShrink(true), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
			toolLookHover,
			s.When(isDisabled, noHover),
		).
		Tooltip(tip).
		Disabled(isDisabled).
		OnClick(onClick).
		Children(func() {
			ui.Text(glyph).Style(s.FontSize(14), s.TextColor(func() s.Color {
				if isDisabled() {
					return ThemeTokens.TextMuted
				}
				return ThemeTokens.TextPrimary
			}))
		})
}

// toolbarActionPill is a compact labelled button. active is followed and gives the
// primary (accent) look; nil means never active.
func toolbarActionPill[V ui.StringValue](label V, tip string, active func() bool, onClick func()) {
	isActive := func() bool { return active != nil && active() }
	ui.ButtonBase().
		Style(
			s.Height(28), s.NoShrink(true), s.Padding(0, 9), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
			s.Background(ThemeTokens.SurfaceCard),
			pillLookHover,
			s.When(isActive, pillLookActive),
		).
		Tooltip(tip).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(func() s.Color {
				if isActive() {
					return s.RGB(255, 255, 255)
				}
				return ThemeTokens.TextPrimary
			}), s.SingleLine(true))
		})
}

// InlineTextEditorView keeps the input aligned with the current draft.
func InlineTextEditorView(st *OverlayState) {
	if st == nil || !st.EditingText {
		return
	}
	// Recreate the focused input only when its placement or style changes.
	// The draft signal survives the change.
	type editorLayout struct {
		position core.LogicalPoint
		style    core.AnnotationStyle
	}
	ui.DynamicOn(func() editorLayout {
		st.ver.Get()
		pos := core.LogicalPoint{X: st.Selection.X + st.TextAnchor.X, Y: st.Selection.Y + st.TextAnchor.Y}
		style := DefaultAnnotationStyle()
		if st.Doc != nil {
			style = st.Doc.Style()
		}
		return editorLayout{pos, style}
	}, func(layout editorLayout) {
		inlineTextEditor(st, layout.position, layout.style)
	})
}

// inlineTextEditor renders the IME-aware input at the draft's screen position.
func inlineTextEditor(st *OverlayState, pos core.LogicalPoint, style core.AnnotationStyle) {
	x, y := float32(pos.X), float32(pos.Y)
	fs := float32(style.FontSize)
	if fs <= 0 {
		fs = 16
	}

	commit := func() {
		if draft := st.TextDraft.Peek(); draft != "" && st.Doc != nil {
			item := core.AnnotationItem{
				Tool:   core.ToolText,
				Points: []core.LogicalPoint{st.TextAnchor},
				Bounds: core.LogicalRect{
					X: st.TextAnchor.X,
					Y: st.TextAnchor.Y,
					W: math.Max(40, float64(len([]rune(draft)))*style.FontSize*0.65),
					H: style.FontSize * 1.4,
				},
				Text:  draft,
				Style: style,
			}
			st.Doc.AddItem(item)
		}
		st.EditingText = false
		st.TextDraft.Set("")
		st.Touch()
	}

	ui.Row().
		Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Gap(4), s.Padding(4, 6), s.Radius(6), s.Background(ThemeTokens.SurfaceElevated), s.BorderWidth(1.5), s.BorderColor(ThemeTokens.Accent), s.Align(s.Center)).
		Children(func() {
			ui.TextInput(st.TextDraft).
				Placeholder("输入文字 (支持中文输入法)...").
				OnSubmit(commit).
				// Escape cancels the edit before the field can take the key.
				OnKey(func(ev ui.KeyEvent) bool {
					if ev.Key == ui.KeyEscape {
						st.cancelTextEditing()
						return true
					}
					return false
				}).
				AutoFocus().
				Style(s.MinWidth(140), s.FontSize(fs), s.TextColor(ToUIColor(style.Color)))
			toolbarActionPill("确定", "提交文字", alwaysActive, commit)
		})
}
