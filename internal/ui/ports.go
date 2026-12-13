package ui

import (
	"context"
	"image"

	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo/ui"
)

// MagnifierSample holds the 11x11 pixel grid and color readout under the cursor.
type MagnifierSample struct {
	Center    core.LogicalPoint
	GridSize  int // Typically 11
	Pixels    []core.ColorRGBA
	CenterCol core.ColorRGBA
}

// ColorFormat identifies the active color readout format in the magnifier HUD.
type ColorFormat uint8

const (
	ColorFormatHex ColorFormat = iota
	ColorFormatRGB
	ColorFormatHSL
)

// FormatColor returns the formatted color string according to fmtMode.
func FormatColor(c core.ColorRGBA, fmtMode ColorFormat) string {
	switch fmtMode {
	case ColorFormatRGB:
		return c.RGBString()
	case ColorFormatHSL:
		return c.HSLString()
	default:
		return c.Hex()
	}
}

// AnnotationDocPort decouples the UI from the concrete internal/annotate document engine.
type AnnotationDocPort interface {
	ActiveTool() core.ToolType
	SetActiveTool(tool core.ToolType)
	Style() core.AnnotationStyle
	SetStyle(style core.AnnotationStyle)
	Items() []core.AnnotationItem
	AddItem(item core.AnnotationItem) uint64
	UpdateItem(item core.AnnotationItem) bool
	MoveItem(id uint64, dx, dy float64) bool
	HitTest(pt core.LogicalPoint) (uint64, bool)
	SelectedID() uint64
	SelectItem(id uint64)
	Undo() bool
	Redo() bool
	CanUndo() bool
	CanRedo() bool
	NextStepNum() int
	Clear()
}

// OverlayIntent identifies the launch workflow intent for an overlay capture session.
type OverlayIntent uint8

const (
	IntentStandard OverlayIntent = iota
	IntentQuickOCR
	IntentScroll
)

// OverlayActions defines callbacks triggered by user actions in the screenshot overlay & toolbar.
type OverlayActions struct {
	PreparingOCR      *ui.Signal[bool]
	OnCopy            func(rect core.LogicalRect, items []core.AnnotationItem)
	OnSave            func(rect core.LogicalRect, items []core.AnnotationItem)
	OnPin             func(rect core.LogicalRect, items []core.AnnotationItem)
	OnOCR             func(ctx context.Context, rect core.LogicalRect, items []core.AnnotationItem) (*core.OCRResult, error)
	OnQuickOCRText    func(text string)
	OnFormatOCR       func(res *core.OCRResult, mode core.TextLayoutMode) string
	OnCopyText        func(text string)
	OnCopyColor       func(text string)
	OnStartScroll     func(rect core.LogicalRect)
	OnCancel          func()
	OnDelayCapture    func(seconds int)
	OnRepeatLast      func()
	OnInspectWindows  func() []core.WindowInfo
	OnInspectElements func(pt core.LogicalPoint) []core.UIElementInfo
	OnSampleMagnifier func(pt core.LogicalPoint) *MagnifierSample
}

// PinActions defines callbacks triggered by a floating Pixel Pin window.
type PinActions struct {
	PreparingOCR  *ui.Signal[bool]
	OnCopyImage   func(spec core.PinSpec)
	OnSaveImage   func(spec core.PinSpec)
	OnOCR         func(ctx context.Context, spec core.PinSpec) (*core.OCRResult, error)
	OnSelectText  func(res *core.OCRResult, start, end core.LogicalPoint, size core.LogicalSize) ([]core.NormalizedRect, string)
	OnCopyText    func(text string)
	OnReannotate  func(spec core.PinSpec)
	OnClosed      func(id string)
	OnStateChange func(spec core.PinSpec)
}

// ScrollActions defines callbacks triggered by the scrolling capture HUD.
type ScrollActions struct {
	OnPause  func()
	OnResume func()
	OnDone   func()
	OnCancel func()
}

// HistoryActions defines callbacks used by the low-memory history window.
type HistoryActions struct {
	List          func() ([]core.HistoryEntry, error)
	LoadThumbnail func(id string) (*image.NRGBA, error)
	LoadFull      func(id string) (*image.NRGBA, error)
	OnCopyEntry   func(id string)
	OnPinEntry    func(id string)
	Delete        func(id string) error
	Clear         func() error
}

// PrefsActions defines callbacks used by the native preferences window.
type PrefsActions struct {
	OCRLanguages         func() ([]string, error)
	LoadConfig           func() core.Config
	SaveConfig           func(cfg core.Config) error
	CheckHotkeyConflicts func(hk core.HotkeyConfig) []string
	CheckPermissions     func() core.PermissionStatus
	GuidePermission      func(context.Context, string) error
	AppBundle            string
	Restart              func() error
	IsLoginItemEnabled   func() (bool, error)
	SetLoginItemEnabled  func(enabled bool) error
	ChooseSaveDir        func(current string) (string, error)
	OnAppearanceChange   func(mode core.AppearanceMode)
	CheckUpdates         func() (*core.UpdateInfo, error)
	InstallUpdate        func(version string, progress func(int)) error
	OpenURL              func(url string) error
	AppVersion           string
}
