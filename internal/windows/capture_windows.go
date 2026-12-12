//go:build windows

package windows

import (
	"context"
	"fmt"
	"image"
	"sync"
	"time"
	"unsafe"

	"github.com/10166/pingo/internal/core"
)

func (d *desktop) CaptureDisplay(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
	start := time.Now()
	f, err := d.capture(ctx, id, nil, false)
	ns := time.Since(start).Nanoseconds()
	return f, &core.CaptureTiming{HotkeyAt: start, SampleBufferReadyNs: ns, TotalFreezeNs: ns}, err
}

func (d *desktop) CaptureRect(ctx context.Context, id core.DisplayID, r core.LogicalRect) (*core.CapturedFrame, error) {
	return d.capture(ctx, id, &r, false)
}

// CaptureOverlay returns UI-ready RGBA from DXGI or the GDI fallback.
// The standard capture API continues to supply top-down BGRA.
func (d *desktop) CaptureOverlay(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
	start := time.Now()
	frame, err := d.capture(ctx, id, nil, true)
	elapsed := time.Since(start).Nanoseconds()
	return frame, &core.CaptureTiming{HotkeyAt: start, SampleBufferReadyNs: elapsed, TotalFreezeNs: elapsed}, err
}

func (d *desktop) capture(ctx context.Context, id core.DisplayID, region *core.LogicalRect, rgba bool) (*core.CapturedFrame, error) {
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
		format := core.PixelFormatBGRA8
		if rgba {
			format = core.PixelFormatRGBA8
		}
		var pix []byte
		// Only the active full-screen frame uses desktop duplication. Rotated,
		// remote, unavailable or secondary-adapter outputs fall back to GDI.
		if rgba && region == nil {
			// Serialize rapid retries so a cancelled frame cannot force a slower GDI capture.
			d.gpuMu.Lock()
			if !d.closed && ctx.Err() == nil {
				pix, _ = d.gpu.read(ctx, m)
				// ID3D11Device::GetDeviceRemovedReason. Rebuild after a driver
				// reset, while leaving unsupported outputs on the GDI path.
				if pix == nil && d.gpu.device != nil && d.gpu.device.call(39) != nil {
					d.gpu.close()
				}
			}
			d.gpuMu.Unlock()
		}
		var err error
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if pix == nil {
			pix, err = readPixels(r, rgba)
		}
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return &core.CapturedFrame{DisplayID: id, Bounds: bounds, Scale: m.Scale, Width: r.Dx(), Height: r.Dy(), BytesPerRow: r.Dx() * 4, Format: format, Pixels: pix}, nil
	}
	return nil, fmt.Errorf("unknown display %d", id)
}

func readPixels(r image.Rectangle, rgba bool) ([]byte, error) {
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
	return copyDesktop(data, r.Dx()*r.Dy(), rgba), nil
}
func copyDesktop(data *byte, n int, rgba bool) []byte {
	pix := make([]byte, n*4)
	convertDesktop(pix, data, n, rgba)
	return pix
}

func convertDesktop(pix []byte, data *byte, n int, rgba bool) {
	src := unsafe.Slice((*uint32)(unsafe.Pointer(data)), n)
	dst := unsafe.Slice((*uint32)(unsafe.Pointer(&pix[0])), n)
	// Disjoint stripes, joined before deselecting the DIB.
	stripes := min(8, 1+n/(512*1024))
	var wg sync.WaitGroup
	for i := range stripes {
		lo, hi := i*n/stripes, (i+1)*n/stripes
		convert := func() {
			if rgba {
				for j, v := range src[lo:hi] {
					dst[lo+j] = 0xff000000 | v&0xff00 | (v&0xff)<<16 | (v>>16)&0xff
				}
			} else {
				for j, v := range src[lo:hi] {
					dst[lo+j] = v | 0xff000000
				}
			}
		}
		if i+1 == stripes {
			convert()
		} else {
			wg.Go(convert)
		}
	}
	wg.Wait()
}
