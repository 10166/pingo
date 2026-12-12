package core

import "time"

// TextLayoutMode controls how OCR text blocks are joined into a copyable string.
type TextLayoutMode uint8

const (
	// LayoutSmartMerge merges wrapped lines within the same paragraph while keeping real line breaks.
	LayoutSmartMerge TextLayoutMode = iota
	// LayoutPreserveLines preserves each recognized text line on its own line.
	LayoutPreserveLines
)

// NormalizedRect uses 0..1 normalized coordinates with top-left origin and Y-down.
// internal/macos MUST convert Vision's bottom-left Y-up coordinates into this representation.
type NormalizedRect struct {
	X float64
	Y float64
	W float64
	H float64
}

// OCRBlock represents a single recognized text observation.
type OCRBlock struct {
	Text       string
	Confidence float32
	Box        NormalizedRect
}

// BarcodeResult represents a decoded QR code or 1D barcode.
type BarcodeResult struct {
	Payload   string
	Symbology string
	Box       NormalizedRect
}

// OCRResult aggregates recognized text blocks, barcodes, and timing telemetry.
type OCRResult struct {
	Blocks   []OCRBlock
	Barcodes []BarcodeResult
	FullText string
	Elapsed  time.Duration
}
