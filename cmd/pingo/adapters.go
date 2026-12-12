package main

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"strings"
	"sync"

	"github.com/10166/pingo/internal/annotate"
	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/ui"
	"github.com/egoist/mygo"
	_ "golang.org/x/image/webp"
)

// annotateDocAdapter bridges internal/annotate.Document to internal/ui.AnnotationDocPort.
type annotateDocAdapter struct {
	mu         sync.Mutex
	doc        *annotate.Document
	tool       core.ToolType
	style      core.AnnotationStyle
	selectedID uint64
}

func newAnnotateDocAdapter() *annotateDocAdapter {
	return &annotateDocAdapter{
		doc:   annotate.NewDocument(),
		tool:  core.ToolSelect,
		style: ui.DefaultAnnotationStyle(),
	}
}

func (a *annotateDocAdapter) Document() *annotate.Document {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.doc
}

func (a *annotateDocAdapter) ActiveTool() core.ToolType {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tool
}

func (a *annotateDocAdapter) SetActiveTool(tool core.ToolType) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tool = tool
}

func (a *annotateDocAdapter) Style() core.AnnotationStyle {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.style
}

func (a *annotateDocAdapter) SetStyle(style core.AnnotationStyle) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.style = style
}

func (a *annotateDocAdapter) Items() []core.AnnotationItem {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.Items()
}

func (a *annotateDocAdapter) AddItem(item core.AnnotationItem) uint64 {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	id := doc.AddItem(item)
	a.mu.Lock()
	a.selectedID = id
	a.mu.Unlock()
	return id
}

func (a *annotateDocAdapter) UpdateItem(item core.AnnotationItem) bool {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.ModifyItem(item)
}

func (a *annotateDocAdapter) MoveItem(id uint64, dx, dy float64) bool {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.MoveItem(id, dx, dy)
}

func (a *annotateDocAdapter) HitTest(pt core.LogicalPoint) (uint64, bool) {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.HitTest(pt)
}

func (a *annotateDocAdapter) SelectedID() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.selectedID
}

func (a *annotateDocAdapter) SelectItem(id uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.selectedID = id
}

func (a *annotateDocAdapter) Undo() bool {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.Undo()
}

func (a *annotateDocAdapter) Redo() bool {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.Redo()
}

func (a *annotateDocAdapter) CanUndo() bool {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.CanUndo()
}

func (a *annotateDocAdapter) CanRedo() bool {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.CanRedo()
}

func (a *annotateDocAdapter) NextStepNum() int {
	a.mu.Lock()
	doc := a.doc
	a.mu.Unlock()
	return doc.NextStepNum()
}

func (a *annotateDocAdapter) Clear() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.doc = annotate.NewDocument()
	a.selectedID = 0
}

// mygoClipboard implements core.ClipboardPort using mygo.Clipboard.
type mygoClipboard struct{}

func (mygoClipboard) ReadImage() (*image.NRGBA, error) {
	data := mygo.Clipboard.ReadImage()
	if len(data) == 0 {
		return nil, fmt.Errorf("clipboard has no image")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return toNRGBA(img), nil
}

func (mygoClipboard) WriteImage(img *image.NRGBA) error {
	if img == nil {
		return fmt.Errorf("nil image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return mygo.Clipboard.WriteImage(buf.Bytes())
}

func (mygoClipboard) ReadText() (string, error) {
	return mygo.Clipboard.ReadText(), nil
}

func (mygoClipboard) WriteText(text string) error {
	mygo.Clipboard.WriteText(text)
	return nil
}

func toNRGBA(src image.Image) *image.NRGBA {
	if src == nil {
		return nil
	}
	if nrgba, ok := src.(*image.NRGBA); ok {
		out := image.NewNRGBA(image.Rect(0, 0, nrgba.Bounds().Dx(), nrgba.Bounds().Dy()))
		copy(out.Pix, nrgba.Pix)
		return out
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// parseHexColor parses #RRGGBB or #RRGGBBAA text into a ColorRGBA for clipboard color pins.
func parseHexColor(s string) (core.ColorRGBA, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "#") {
		return core.ColorRGBA{}, false
	}
	hex := s[1:]
	if len(hex) != 6 && len(hex) != 8 {
		return core.ColorRGBA{}, false
	}
	var r, g, b, a uint8 = 0, 0, 0, 255
	var n int
	var err error
	if len(hex) == 6 {
		n, err = fmt.Sscanf(hex, "%02x%02x%02x", &r, &g, &b)
		if err != nil || n != 3 {
			return core.ColorRGBA{}, false
		}
	} else {
		n, err = fmt.Sscanf(hex, "%02x%02x%02x%02x", &r, &g, &b, &a)
		if err != nil || n != 4 {
			return core.ColorRGBA{}, false
		}
	}
	return core.ColorRGBA{R: r, G: g, B: b, A: a}, true
}

// transformPinImage applies rotation (0/90/180/270) and H/V flip to a Pin image on copy/save.
func transformPinImage(src *image.NRGBA, rotDeg int, flipH, flipV bool) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	rot := ((rotDeg % 360) + 360) % 360
	if rot == 0 && !flipH && !flipV {
		out := image.NewNRGBA(image.Rect(0, 0, w, h))
		copy(out.Pix, src.Pix)
		return out
	}
	outW, outH := w, h
	if rot == 90 || rot == 270 {
		outW, outH = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sx, sy := x, y
			if flipH {
				sx = w - 1 - sx
			}
			if flipV {
				sy = h - 1 - sy
			}
			var dx, dy int
			switch rot {
			case 90:
				dx = h - 1 - sy
				dy = sx
			case 180:
				dx = w - 1 - sx
				dy = h - 1 - sy
			case 270:
				dx = sy
				dy = w - 1 - sx
			default:
				dx = sx
				dy = sy
			}
			si := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			di := dst.PixOffset(dx, dy)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}
