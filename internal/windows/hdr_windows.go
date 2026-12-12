//go:build windows

package windows

import (
	"fmt"
	"math"
	"sync"
	"syscall"
	"unsafe"
)

// Match the DXGI output name to its active display target (wingdi.h).
// DISPLAYCONFIG_SDR_WHITE_LEVEL is relative to 80 nits, in thousandths.
func whiteLevel(name string) (uint32, error) {
	type endpoint struct {
		adapter [2]uint32
		id      uint32
	}
	type path struct {
		source     endpoint
		sourceRest [2]uint32
		target     endpoint
		targetRest [9]uint32
		flags      uint32
	}
	type header struct {
		kind, size uint32
		endpoint
	}
	var count, modes uint32
	const active = 2
	if r, _, _ := user.NewProc("GetDisplayConfigBufferSizes").Call(active, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&modes))); r != 0 || count == 0 || modes == 0 {
		return 0, fmt.Errorf("display configuration: %d", r)
	}
	paths := make([]path, count)
	data := make([][8]uint64, modes)
	if r, _, _ := user.NewProc("QueryDisplayConfig").Call(active, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&paths[0])), uintptr(unsafe.Pointer(&modes)), uintptr(unsafe.Pointer(&data[0])), 0); r != 0 {
		return 0, syscall.Errno(r)
	}
	get := user.NewProc("DisplayConfigGetDeviceInfo")
	for _, p := range paths[:count] {
		var src struct {
			header
			name [32]uint16
		}
		src.header = header{1, uint32(unsafe.Sizeof(src)), p.source}
		if r, _, _ := get.Call(uintptr(unsafe.Pointer(&src))); r != 0 || syscall.UTF16ToString(src.name[:]) != name {
			continue
		}
		var level struct {
			header
			white uint32
		}
		level.header = header{11, uint32(unsafe.Sizeof(level)), p.target}
		if r, _, _ := get.Call(uintptr(unsafe.Pointer(&level))); r == 0 && level.white > 0 {
			return level.white, nil
		}
	}
	return 0, fmt.Errorf("no SDR white level for %s", name)
}

// Positive half floats map to sRGB. Negative values clip to black, values
// above desktop white to white. Subnormals round to zero at SDR white.
func srgbTable(white uint32) *[65536]byte {
	lut := new([65536]byte)
	for v := 1024; v < 0x7c00; v++ {
		linear := math.Ldexp(1+float64(v&1023)/1024, (v>>10)-15) * 1000 / float64(white)
		switch {
		case linear >= 1:
			lut[v] = 255
		case linear <= 0.0031308:
			lut[v] = byte(math.Round(255 * 12.92 * linear))
		default:
			lut[v] = byte(math.Round(255 * (1.055*math.Pow(linear, 1/2.4) - 0.055)))
		}
	}
	return lut
}

func (g *gpuReader) copyHDR(data *byte, stride, w, h int) ([]byte, error) {
	white, err := whiteLevel(g.name)
	if err != nil {
		return nil, err
	}
	if g.white != white {
		g.lut = srgbTable(white)
		g.white = white
	}
	lut := g.lut
	pix := make([]byte, w*h*4)
	src := unsafe.Slice((*uint16)(unsafe.Pointer(data)), stride/2*h)
	var wg sync.WaitGroup
	for k := range 8 {
		wg.Go(func() {
			for y := k * h / 8; y < (k+1)*h/8; y++ {
				off := y * stride / 2
				row := src[off : off+w*4]
				dst := pix[y*w*4 : (y+1)*w*4]
				for x := 0; x < len(row); x += 4 {
					dst[x], dst[x+1], dst[x+2], dst[x+3] = lut[row[x]], lut[row[x+1]], lut[row[x+2]], 255
				}
			}
		})
	}
	wg.Wait()
	return pix, nil
}
