//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

// DXGI and D3D11 vtable slots follow dxgi1_5.h and d3d11.h.
var createDevice = syscall.NewLazyDLL("d3d11.dll").NewProc("D3D11CreateDevice")

type gpuReader struct {
	device, immediate, adapter *object
	name                       string
	white                      uint32
	lut                        *[65536]byte
}

func (g *gpuReader) close() {
	g.adapter.release()
	g.immediate.release()
	g.device.release()
	*g = gpuReader{}
}

func (g *gpuReader) init() error {
	if g.device != nil {
		return nil
	}
	var dev, immediate *object
	// Hardware renderer, D3D11_SDK_VERSION.
	hr, _, _ := createDevice.Call(0, 1, 0, 0x20, 0, 0, 7, uintptr(unsafe.Pointer(&dev)), 0, uintptr(unsafe.Pointer(&immediate)))
	if err := hresult(hr, "D3D11CreateDevice"); err != nil {
		return err
	}
	g.device, g.immediate = dev, immediate
	dx, err := dev.query("54ec77fa-1377-44e6-8c32-88fd5f44c84c")
	if err != nil {
		g.close()
		return err
	}
	defer dx.release()
	g.adapter, err = dx.get(7)
	if err != nil {
		g.close()
	}
	return err
}

func (g *gpuReader) duplicate(m monitor) (*object, error) {
	for index := uintptr(0); ; index++ {
		output, err := g.adapter.get(7, index)
		if err != nil {
			return nil, err
		}
		var d struct {
			name               [32]uint16
			bounds             rect
			attached, rotation uint32
			handle             uintptr
		}
		err = output.call(7, uintptr(unsafe.Pointer(&d)))
		if err != nil || d.bounds.image() != m.pixels || d.rotation != 1 {
			output.release()
			continue
		}
		g.name = syscall.UTF16ToString(d.name[:])
		o, err := output.query("80A07424-AB52-42EB-833C-0C42FD282D98")
		output.release()
		if err != nil {
			return nil, err
		}
		defer o.release()
		formats := [2]uint32{87, 10}
		return o.get(26, uintptr(unsafe.Pointer(g.device)), 0, 2, uintptr(unsafe.Pointer(&formats[0])))
	}
}

func (g *gpuReader) read(ctx context.Context, m monitor) ([]byte, error) {
	defer perMonitor()()
	if err := g.init(); err != nil {
		return nil, err
	}
	dup, err := g.duplicate(m)
	if err != nil {
		return nil, fmt.Errorf("duplicate: %w", err)
	}
	defer dup.release()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A pointer-only notification has no desktop pixels yet. Wait for
	// a real LastPresentTime before attempting the staging copy.
	var info [8]uint64
	var resource *object
	deadline := time.Now().Add(22 * time.Millisecond)
	for time.Now().Before(deadline) {
		resource, err = dup.get(8, uintptr(max(1, time.Until(deadline).Milliseconds())), uintptr(unsafe.Pointer(&info[0])))
		if err != nil || info[0] != 0 {
			break
		}
		resource.release()
		_ = dup.call(14)
		resource = nil
	}
	if resource == nil && err == nil {
		return nil, errors.New("no desktop frame")
	}
	if err != nil {
		return nil, fmt.Errorf("acquire: %w", err)
	}
	defer dup.call(14)
	defer resource.release()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	texture, err := resource.query("6f15aaf2-d208-4e89-9ab4-489535d34f9c")
	if err != nil {
		return nil, err
	}
	defer texture.release()
	var desc struct{ width, height, mips, array, format, count, quality, usage, bind, cpu, misc uint32 }
	// ID3D11Texture2D::GetDesc and CopySubresourceRegion return void.
	syscall.SyscallN(texture.vt[10], uintptr(unsafe.Pointer(texture)), uintptr(unsafe.Pointer(&desc)))
	if int(desc.width) != m.pixels.Dx() || int(desc.height) != m.pixels.Dy() || (desc.format != 10 && desc.format != 87) {
		return nil, fmt.Errorf("unexpected desktop texture %+v %v", desc, m.pixels)
	}
	desc.usage, desc.bind, desc.cpu, desc.misc = 3, 0, 0x20000, 0
	// A 4K FP16 staging texture leaves ~63 MiB in the driver's cache.
	// Queue the next 64 rows before mapping this one. Both textures
	// reference the same acquired desktop frame, even during animation.
	height := desc.height
	desc.height = min(height, 64)
	var stages [2]*object
	for i := range stages {
		stages[i], err = g.device.get(5, uintptr(unsafe.Pointer(&desc)), 0)
		if err != nil {
			return nil, err
		}
		defer stages[i].release()
	}
	im := g.immediate
	w := int(desc.width)
	pix := make([]byte, w*int(height)*4)
	if desc.format == 10 {
		white, err := whiteLevel(g.name)
		if err != nil {
			return nil, err
		}
		if g.white != white {
			g.lut = srgbTable(white)
			g.white = white
		}
	}
	copyRows := func(stage *object, y uint32) {
		box := [6]uint32{0, y, 0, desc.width, min(height, y+desc.height), 1}
		syscall.SyscallN(im.vt[46], uintptr(unsafe.Pointer(im)), uintptr(unsafe.Pointer(stage)), 0, 0, 0, 0, uintptr(unsafe.Pointer(texture)), 0, uintptr(unsafe.Pointer(&box)))
	}
	copyRows(stages[0], 0)
	for y := uint32(0); y < height; y += desc.height {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(height, y+desc.height)
		i := (y / desc.height) % 2
		stage := stages[i]
		if end < height {
			copyRows(stages[1-i], end)
		}
		var mapped struct {
			data          *byte
			stride, depth uint32
		}
		if err := im.call(14, uintptr(unsafe.Pointer(stage)), 0, 1, 0, uintptr(unsafe.Pointer(&mapped))); err != nil {
			return nil, err
		}
		dst := pix[int(y)*w*4 : int(end)*w*4]
		if desc.format == 10 && mapped.stride >= desc.width*8 {
			g.copyHDR(dst, mapped.data, int(mapped.stride), w, int(end-y))
		} else if desc.format == 87 && mapped.stride == desc.width*4 {
			convertDesktop(dst, mapped.data, len(dst)/4, true)
		} else {
			err = errors.New("padded GPU rows")
		}
		syscall.SyscallN(im.vt[15], uintptr(unsafe.Pointer(im)), uintptr(unsafe.Pointer(stage)), 0)
		if err != nil {
			return nil, err
		}
	}
	return pix, nil
}
