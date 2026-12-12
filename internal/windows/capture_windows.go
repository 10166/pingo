//go:build windows

package windows

import (
	"context"
	"fmt"
	"image"
	"time"
	"unsafe"

	"github.com/10166/pingo/internal/core"
)

func (d *desktop) CaptureDisplay(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
	start := time.Now()
	f, err := d.capture(ctx, id, nil)
	ns := time.Since(start).Nanoseconds()
	return f, &core.CaptureTiming{HotkeyAt: start, SampleBufferReadyNs: ns, TotalFreezeNs: ns}, err
}

func (d *desktop) CaptureRect(ctx context.Context, id core.DisplayID, r core.LogicalRect) (*core.CapturedFrame, error) {
	return d.capture(ctx, id, &r)
}

func (d *desktop) capture(ctx context.Context, id core.DisplayID, region *core.LogicalRect) (*core.CapturedFrame, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, m := range d.snapshot() {
		if m.ID != id {
			continue
		}
		bounds := m.Bounds
		if region != nil {
			bounds = bounds.Intersect(*region)
		}
		r := m.physical(bounds).Intersect(m.pixels)
		if bounds.Empty() || r.Empty() {
			return nil, fmt.Errorf("empty capture on display %d", id)
		}
		pix, err := readPixels(r)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return &core.CapturedFrame{DisplayID: id, Bounds: bounds, Scale: m.Scale, Width: r.Dx(), Height: r.Dy(), BytesPerRow: r.Dx() * 4, Format: core.PixelFormatBGRA8, Pixels: pix}, nil
	}
	return nil, fmt.Errorf("unknown display %d", id)
}

func readPixels(r image.Rectangle) ([]byte, error) {
	defer perMonitor()()
	screen, _, err := procGetDC.Call(0)
	if screen == 0 {
		return nil, fmt.Errorf("GetDC: %w", err)
	}
	defer procReleaseDC.Call(0, screen)
	dc, _, err := procCreateCompatibleDC.Call(screen)
	if dc == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC: %w", err)
	}
	defer procDeleteDC.Call(dc)
	// Negative biHeight makes this a top-down 32-bit BI_RGB DIB.
	header := struct {
		size          uint32
		width, height int32
		planes, bits  uint16
		rest          [6]uint32
	}{size: 40, width: int32(r.Dx()), height: -int32(r.Dy()), planes: 1, bits: 32}
	var data *byte
	bmp, _, err := procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
	if bmp == 0 {
		return nil, fmt.Errorf("CreateDIBSection: %w", err)
	}
	defer procDeleteObject.Call(bmp)
	old, _, err := procSelectObject.Call(dc, bmp)
	if old == 0 {
		return nil, fmt.Errorf("SelectObject: %w", err)
	}
	defer procSelectObject.Call(dc, old)
	const copyLayered = 0x00cc0020 | 0x40000000 // SRCCOPY | CAPTUREBLT
	if ok, _, err := procBitBlt.Call(dc, 0, 0, uintptr(r.Dx()), uintptr(r.Dy()), screen, uintptr(r.Min.X), uintptr(r.Min.Y), copyLayered); ok == 0 {
		return nil, fmt.Errorf("BitBlt: %w", err)
	}
	procGdiFlush.Call()
	pix := append([]byte(nil), unsafe.Slice(data, r.Dx()*r.Dy()*4)...)
	for i := 3; i < len(pix); i += 4 {
		pix[i] = 255
	}
	return pix, nil
}
