package ocr

import (
	"math"
	"testing"

	"github.com/10166/pingo/internal/core"
)

func TestFormatBlocks_EnglishWrappedProse(t *testing.T) {
	blocks := []core.OCRBlock{
		{Text: "The quick brown fox", Box: core.NormalizedRect{X: 0.10, Y: 0.10, W: 0.50, H: 0.04}},
		{Text: "jumps over the lazy dog.", Box: core.NormalizedRect{X: 0.10, Y: 0.15, W: 0.52, H: 0.04}},
		{Text: "Second paragraph starts here", Box: core.NormalizedRect{X: 0.10, Y: 0.25, W: 0.55, H: 0.04}},
		{Text: "and wraps cleanly.", Box: core.NormalizedRect{X: 0.10, Y: 0.30, W: 0.35, H: 0.04}},
	}

	gotMerge := FormatBlocks(blocks, core.LayoutSmartMerge)
	wantMerge := "The quick brown fox jumps over the lazy dog.\n\nSecond paragraph starts here and wraps cleanly."
	if gotMerge != wantMerge {
		t.Fatalf("LayoutSmartMerge mismatch:\ngot:  %q\nwant: %q", gotMerge, wantMerge)
	}

	gotPreserve := FormatBlocks(blocks, core.LayoutPreserveLines)
	wantPreserve := "The quick brown fox\njumps over the lazy dog.\n\nSecond paragraph starts here\nand wraps cleanly."
	if gotPreserve != wantPreserve {
		t.Fatalf("LayoutPreserveLines mismatch:\ngot:  %q\nwant: %q", gotPreserve, wantPreserve)
	}
}

func TestFormatBlocks_CJKWrappedAndMixed(t *testing.T) {
	blocks := []core.OCRBlock{
		{Text: "这是一个支持智能段落合并", Box: core.NormalizedRect{X: 0.08, Y: 0.10, W: 0.60, H: 0.04}},
		{Text: "的离线识别引擎。", Box: core.NormalizedRect{X: 0.08, Y: 0.15, W: 0.40, H: 0.04}},
		{Text: "欢迎使用 PinGo", Box: core.NormalizedRect{X: 0.08, Y: 0.21, W: 0.45, H: 0.04}},
		{Text: "macOS 截图工具。", Box: core.NormalizedRect{X: 0.08, Y: 0.26, W: 0.48, H: 0.04}},
	}

	got := FormatBlocks(blocks, core.LayoutSmartMerge)
	want := "这是一个支持智能段落合并的离线识别引擎。\n欢迎使用 PinGo macOS 截图工具。"
	if got != want {
		t.Fatalf("CJK/mixed merge mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestFormatBlocks_CodeIndentationPreserved(t *testing.T) {
	blocks := []core.OCRBlock{
		{Text: "func greet() {", Box: core.NormalizedRect{X: 0.10, Y: 0.10, W: 0.28, H: 0.04}},
		{Text: "msg := \"hello\"", Box: core.NormalizedRect{X: 0.18, Y: 0.15, W: 0.28, H: 0.04}},
		{Text: "println(msg)", Box: core.NormalizedRect{X: 0.18, Y: 0.20, W: 0.24, H: 0.04}},
		{Text: "}", Box: core.NormalizedRect{X: 0.10, Y: 0.25, W: 0.02, H: 0.04}},
	}

	gotMerge := FormatBlocks(blocks, core.LayoutSmartMerge)
	want := "func greet() {\n    msg := \"hello\"\n    println(msg)\n}"
	if gotMerge != want {
		t.Fatalf("code indentation mismatch (SmartMerge):\ngot:  %q\nwant: %q", gotMerge, want)
	}

	gotPreserve := FormatBlocks(blocks, core.LayoutPreserveLines)
	if gotPreserve != want {
		t.Fatalf("code indentation mismatch (PreserveLines):\ngot:  %q\nwant: %q", gotPreserve, want)
	}
}

func TestFormatBlocks_HardColonAndListNotMerged(t *testing.T) {
	blocks := []core.OCRBlock{
		{Text: "Requirements:", Box: core.NormalizedRect{X: 0.10, Y: 0.10, W: 0.25, H: 0.04}},
		{Text: "- macOS 14.0+", Box: core.NormalizedRect{X: 0.10, Y: 0.15, W: 0.25, H: 0.04}},
		{Text: "- Pure Go", Box: core.NormalizedRect{X: 0.10, Y: 0.20, W: 0.20, H: 0.04}},
	}

	got := FormatBlocks(blocks, core.LayoutSmartMerge)
	want := "Requirements:\n- macOS 14.0+\n- Pure Go"
	if got != want {
		t.Fatalf("colon/list merge mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestFormatBlocks_MultiColumnAndHeader(t *testing.T) {
	blocks := []core.OCRBlock{
		// Full-width header
		{Text: "PinGo Release Notes", Box: core.NormalizedRect{X: 0.05, Y: 0.04, W: 0.85, H: 0.04}},
		// Left column
		{Text: "Left column line one", Box: core.NormalizedRect{X: 0.05, Y: 0.14, W: 0.36, H: 0.04}},
		{Text: "wraps to line two.", Box: core.NormalizedRect{X: 0.05, Y: 0.19, W: 0.34, H: 0.04}},
		// Right column (interleaved order in input slice!)
		{Text: "Right column line one", Box: core.NormalizedRect{X: 0.55, Y: 0.14, W: 0.36, H: 0.04}},
		{Text: "wraps to right two.", Box: core.NormalizedRect{X: 0.55, Y: 0.19, W: 0.34, H: 0.04}},
	}

	got := FormatBlocks(blocks, core.LayoutSmartMerge)
	want := "PinGo Release Notes\n\nLeft column line one wraps to line two.\n\nRight column line one wraps to right two."
	if got != want {
		t.Fatalf("multi-column mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestFormatBlocks_SameLineWideGapTableRow(t *testing.T) {
	blocks := []core.OCRBlock{
		{Text: "Version", Box: core.NormalizedRect{X: 0.05, Y: 0.10, W: 0.15, H: 0.04}},
		{Text: "1.0.0", Box: core.NormalizedRect{X: 0.55, Y: 0.10, W: 0.10, H: 0.04}},
	}

	got := FormatBlocks(blocks, core.LayoutSmartMerge)
	want := "Version\t1.0.0"
	if got != want {
		t.Fatalf("table row wide gap mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestBarcodeExtractionAndPreference(t *testing.T) {
	res := &core.OCRResult{
		Blocks: []core.OCRBlock{
			{Text: "Scan QR", Box: core.NormalizedRect{X: 0.1, Y: 0.8, W: 0.2, H: 0.04}},
		},
		Barcodes: []core.BarcodeResult{
			{Payload: "https://pingo.dev/docs", Symbology: "QR", Box: core.NormalizedRect{X: 0.1, Y: 0.5, W: 0.3, H: 0.3}},
			{Payload: "https://pingo.dev", Symbology: "QR", Box: core.NormalizedRect{X: 0.1, Y: 0.1, W: 0.3, H: 0.3}},
			{Payload: "https://pingo.dev", Symbology: "QR", Box: core.NormalizedRect{X: 0.5, Y: 0.1, W: 0.3, H: 0.3}},
		},
	}

	barcodes := ExtractBarcodes(res)
	if len(barcodes) != 3 {
		t.Fatalf("expected 3 barcodes, got %d", len(barcodes))
	}
	if barcodes[0].Payload != "https://pingo.dev" {
		t.Fatalf("expected top barcode first, got %q", barcodes[0].Payload)
	}

	preferred, isBarcode := PreferBarcodeOrText(res, core.LayoutSmartMerge)
	if !isBarcode {
		t.Fatal("expected barcode to be preferred when present")
	}
	wantPreferred := "https://pingo.dev\nhttps://pingo.dev/docs"
	if preferred != wantPreferred {
		t.Fatalf("preferred barcode mismatch:\ngot:  %q\nwant: %q", preferred, wantPreferred)
	}

	// FormatResult falls back to barcodes when text blocks are absent.
	onlyBarcode := &core.OCRResult{Barcodes: res.Barcodes}
	if got := FormatResult(onlyBarcode, core.LayoutSmartMerge); got != wantPreferred {
		t.Fatalf("FormatResult barcode fallback mismatch:\ngot:  %q\nwant: %q", got, wantPreferred)
	}
}

func TestPinTextSelector_SubLineAndMultiLineDrag(t *testing.T) {
	res := &core.OCRResult{
		Blocks: []core.OCRBlock{
			{Text: "HelloWorld", Box: core.NormalizedRect{X: 0.10, Y: 0.10, W: 0.50, H: 0.05}},
			{Text: "SecondLine", Box: core.NormalizedRect{X: 0.10, Y: 0.20, W: 0.50, H: 0.05}},
		},
	}
	sel := NewPinTextSelector(res)

	// HitTest
	blk, ok := sel.HitTest(0.20, 0.12)
	if !ok || blk.Text != "HelloWorld" {
		t.Fatalf("expected HitTest to hit HelloWorld, got ok=%v blk=%+v", ok, blk)
	}
	if _, ok := sel.HitTest(0.90, 0.90); ok {
		t.Fatal("expected HitTest outside blocks to miss")
	}

	// Sub-line selection: drag from mid-first block ("World" starts at index 5 -> X = 0.35) to end of first block.
	sub := sel.SelectRange(0.35, 0.12, 0.60, 0.12)
	if sub.Text != "World" {
		t.Fatalf("expected sub-line selection 'World', got %q", sub.Text)
	}
	if len(sub.Rects) != 1 {
		t.Fatalf("expected 1 highlight rect, got %d", len(sub.Rects))
	}
	if math.Abs(sub.Rects[0].X-0.35) > 0.01 || math.Abs(sub.Rects[0].W-0.25) > 0.01 {
		t.Fatalf("unexpected sub-box geometry: %+v", sub.Rects[0])
	}

	// Multi-line selection (including reverse drag from line 2 back to line 1!)
	multi := sel.SelectRange(0.40, 0.22, 0.35, 0.12)
	wantMulti := "World\nSecond"
	if multi.Text != wantMulti {
		t.Fatalf("expected reverse multi-line selection %q, got %q", wantMulti, multi.Text)
	}
	if len(multi.Rects) != 2 {
		t.Fatalf("expected 2 highlight rects for multi-line selection, got %d", len(multi.Rects))
	}

	// Drag completely outside blocks should yield empty selection.
	empty := sel.SelectRange(0.80, 0.80, 0.90, 0.90)
	if empty.Text != "" || len(empty.Rects) != 0 {
		t.Fatalf("expected empty selection outside text, got %+v", empty)
	}
}

func TestPinTextSelector_CJKSubRangeAndSelectAll(t *testing.T) {
	res := &core.OCRResult{
		Blocks: []core.OCRBlock{
			{Text: "你好世界", Box: core.NormalizedRect{X: 0.10, Y: 0.10, W: 0.40, H: 0.05}},
			{Text: "PinGo", Box: core.NormalizedRect{X: 0.52, Y: 0.10, W: 0.25, H: 0.05}},
		},
	}
	sel := NewPinTextSelector(res)
	if !sel.HasText() {
		t.Fatal("expected HasText() true")
	}

	// Select from middle of "你好世界" (X=0.30 -> "世界") across to "Pin" (X=0.67).
	got := sel.SelectRange(0.30, 0.12, 0.67, 0.12)
	if got.Text != "世界 Pin" {
		t.Fatalf("expected '世界 Pin', got %q", got.Text)
	}

	all := sel.SelectAll()
	if all.Text != "你好世界 PinGo" {
		t.Fatalf("SelectAll mismatch: %q", all.Text)
	}
}
