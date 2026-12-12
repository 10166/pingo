package ui

import (
	"image/color"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo/ui"
)

// ThemeTokens holds PinGo's native dark glassmorphic macOS visual tokens.
var ThemeTokens = struct {
	BackdropMask       ui.Color
	SurfaceGlass       ui.Color
	SurfaceElevated    ui.Color
	SurfaceCard        ui.Color
	SurfaceHover       ui.Color
	SurfaceActive      ui.Color
	BorderSubtle       ui.Color
	BorderBright       ui.Color
	Accent             ui.Color
	AccentSoft         ui.Color
	SnapBorder         ui.Color
	SnapFill           ui.Color
	SelectionBorder    ui.Color
	HandleFill         ui.Color
	HandleStroke       ui.Color
	TextPrimary        ui.Color
	TextSecondary      ui.Color
	TextMuted          ui.Color
	Success            ui.Color
	Warning            ui.Color
	Danger             ui.Color
	OCRHighlight       ui.Color
	OCRHighlightBorder ui.Color
	ShadowColor        ui.Color
}{
	BackdropMask:       ui.RGBA(8, 10, 14, 0.56),
	SurfaceGlass:       ui.RGBA(24, 26, 32, 0.90),
	SurfaceElevated:    ui.RGBA(34, 37, 46, 0.96),
	SurfaceCard:        ui.RGBA(42, 46, 58, 0.88),
	SurfaceHover:       ui.RGBA(255, 255, 255, 0.11),
	SurfaceActive:      ui.RGBA(59, 130, 246, 0.28),
	BorderSubtle:       ui.RGBA(255, 255, 255, 0.14),
	BorderBright:       ui.RGBA(255, 255, 255, 0.28),
	Accent:             ui.RGB(59, 130, 246),
	AccentSoft:         ui.RGBA(59, 130, 246, 0.22),
	SnapBorder:         ui.RGB(56, 189, 248),
	SnapFill:           ui.RGBA(56, 189, 248, 0.08),
	SelectionBorder:    ui.RGB(96, 165, 250),
	HandleFill:         ui.RGB(255, 255, 255),
	HandleStroke:       ui.RGB(37, 99, 235),
	TextPrimary:        ui.RGB(244, 246, 250),
	TextSecondary:      ui.RGB(184, 192, 206),
	TextMuted:          ui.RGB(130, 140, 158),
	Success:            ui.RGB(34, 197, 94),
	Warning:            ui.RGB(245, 158, 11),
	Danger:             ui.RGB(239, 68, 68),
	OCRHighlight:       ui.RGBA(59, 130, 246, 0.32),
	OCRHighlightBorder: ui.RGBA(96, 165, 250, 0.85),
	ShadowColor:        ui.RGBA(0, 0, 0, 0.45),
}

// AnnotationColorPalette defines preset annotation swatch colors.
var AnnotationColorPalette = []core.ColorRGBA{
	{R: 239, G: 68, B: 68, A: 255},   // Red
	{R: 249, G: 115, B: 22, A: 255},  // Orange
	{R: 250, G: 204, B: 21, A: 255},  // Yellow
	{R: 34, G: 197, B: 94, A: 255},   // Green
	{R: 59, G: 130, B: 246, A: 255},  // Blue
	{R: 168, G: 85, B: 247, A: 255},  // Purple
	{R: 255, G: 255, B: 255, A: 255}, // White
	{R: 17, G: 24, B: 39, A: 255},    // Charcoal
}

// ToolMeta describes display metadata for each core.ToolType.
type ToolMeta struct {
	Tool     core.ToolType
	Glyph    string
	Label    string
	Tooltip  string
	Shortcut string
}

// AllTools lists all 12 annotation tools in toolbar order.
var AllTools = []ToolMeta{
	{Tool: core.ToolSelect, Glyph: "↖", Label: "选择", Tooltip: "选择 / 移动标注", Shortcut: "V"},
	{Tool: core.ToolRect, Glyph: "□", Label: "矩形", Tooltip: "矩形 (按住 Shift 正方形)", Shortcut: "R"},
	{Tool: core.ToolRoundRect, Glyph: "▢", Label: "圆角", Tooltip: "圆角矩形", Shortcut: "U"},
	{Tool: core.ToolEllipse, Glyph: "○", Label: "椭圆", Tooltip: "椭圆 (按住 Shift 正圆)", Shortcut: "E"},
	{Tool: core.ToolLine, Glyph: "╱", Label: "直线", Tooltip: "直线", Shortcut: "L"},
	{Tool: core.ToolArrow, Glyph: "↗", Label: "箭头", Tooltip: "箭头", Shortcut: "A"},
	{Tool: core.ToolBrush, Glyph: "✎", Label: "画笔", Tooltip: "自由画笔", Shortcut: "B"},
	{Tool: core.ToolHighlighter, Glyph: "🖍", Label: "荧光", Tooltip: "半透明荧光笔", Shortcut: "H"},
	{Tool: core.ToolText, Glyph: "T", Label: "文字", Tooltip: "文字标注 (支持中文 IME)", Shortcut: "T"},
	{Tool: core.ToolMosaic, Glyph: "▦", Label: "马赛克", Tooltip: "像素马赛克", Shortcut: "M"},
	{Tool: core.ToolBlur, Glyph: "◌", Label: "模糊", Tooltip: "高斯模糊", Shortcut: "G"},
	{Tool: core.ToolStepNumber, Glyph: "①", Label: "序号", Tooltip: "递增步骤序号", Shortcut: "N"},
}

// DefaultAnnotationStyle returns the default vector annotation style.
func DefaultAnnotationStyle() core.AnnotationStyle {
	return core.AnnotationStyle{
		Color:       core.ColorRGBA{R: 239, G: 68, B: 68, A: 255},
		StrokeWidth: 3.0,
		FontSize:    16.0,
		MosaicBlock: 12,
		BlurRadius:  10.0,
		Opacity:     1.0,
	}
}

// ToUIColor converts core.ColorRGBA to ui.Color.
func ToUIColor(c core.ColorRGBA) ui.Color {
	return ui.RGBA(c.R, c.G, c.B, float32(c.A)/255.0)
}

// ToStdColor converts core.ColorRGBA to image/color.NRGBA.
func ToStdColor(c core.ColorRGBA) color.NRGBA {
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

// PinGoDarkTheme returns a configured ui.Theme aligned with PinGo's native dark glass aesthetic.
func PinGoDarkTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Accent = ThemeTokens.Accent
	return t
}

// DrawGlassPanel paints a dark translucent glass container with shadow and hairline border.
func DrawGlassPanel(p *ui.Painter, r ui.Rect, radius float32) {
	p.Shadow(r, radius, 0, 8, 20, 0, ThemeTokens.ShadowColor)
	p.Fill(r, ThemeTokens.SurfaceGlass, radius)
	p.Stroke(r, ThemeTokens.BorderSubtle, radius, 1)
}

// DrawPillBadge paints a compact floating pill label and returns its bounds.
func DrawPillBadge(p *ui.Painter, x, y float32, text string, bg, fg ui.Color) ui.Rect {
	w := float32(len([]rune(text)))*7.2 + 16
	if w < 44 {
		w = 44
	}
	h := float32(22)
	r := ui.Rect{X: x, Y: y, W: w, H: h}
	p.Fill(r, bg, 6)
	p.Stroke(r, ThemeTokens.BorderSubtle, 6, 1)
	p.Text(x+8, y+4, text, 11.5, fg)
	return r
}
