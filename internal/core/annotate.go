package core

// ToolType identifies an annotation tool in the screenshot/pin editor.
type ToolType uint8

const (
	ToolSelect ToolType = iota
	ToolRect
	ToolRoundRect
	ToolEllipse
	ToolLine
	ToolArrow
	ToolBrush
	ToolHighlighter
	ToolText
	ToolMosaic
	ToolBlur
	ToolStepNumber
)

// AnnotationStyle defines visual properties for a vector annotation item.
type AnnotationStyle struct {
	Color       ColorRGBA
	StrokeWidth float64
	FontSize    float64
	MosaicBlock int
	BlurRadius  float64
	Opacity     float64
}

// AnnotationItem represents a non-destructive vector annotation in region-local logical coords.
type AnnotationItem struct {
	ID      uint64
	Tool    ToolType
	Points  []LogicalPoint
	Bounds  LogicalRect
	Text    string
	StepNum int
	Style   AnnotationStyle
}

// ExportFormat identifies image serialization output formats.
type ExportFormat uint8

const (
	FormatPNG ExportFormat = iota
	FormatJPEG
	FormatWebP
)
