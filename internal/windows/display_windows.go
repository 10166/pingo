//go:build windows

package windows

import (
	"context"
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"github.com/10166/pingo/internal/core"
)

type desktop struct {
	gpuMu    sync.Mutex
	gpu      gpuReader
	closed   bool
	mu       sync.RWMutex
	monitors []monitor
}

var enumMonitor = syscall.NewCallback(func(h, dc, bounds uintptr, out *[]monitor) uintptr {
	var info struct {
		size         uint32
		bounds, work rect
		flags        uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := procGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return 0
	}
	var x, y uint32
	if hr, _, _ := monitorDPI.Call(h, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); hr != 0 || x == 0 {
		x = 96
	}
	*out = append(*out, monitor{DisplayInfo: core.DisplayInfo{ID: core.DisplayID(h), IsPrimary: info.flags&1 != 0}, pixels: info.bounds.image(), work: info.work.image(), dpi: int(x)})
	return 1
})

func (d *desktop) RefreshDisplays(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer perMonitor()()
	var ms []monitor
	if ok, _, err := procEnumDisplayMonitors.Call(0, 0, enumMonitor, uintptr(unsafe.Pointer(&ms))); ok == 0 || len(ms) == 0 {
		return fmt.Errorf("EnumDisplayMonitors: %w", err)
	}
	layout(ms)
	d.mu.Lock()
	d.monitors = ms
	d.mu.Unlock()
	return nil
}

func (d *desktop) Warmup(ctx context.Context) error {
	if err := d.RefreshDisplays(ctx); err != nil {
		return err
	}
	d.gpuMu.Lock()
	defer d.gpuMu.Unlock()
	if !d.closed {
		_ = d.gpu.init()
	}
	return nil
}

func (d *desktop) snapshot() []monitor {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.monitors
}

func (d *desktop) Displays() []core.DisplayInfo {
	ms := d.snapshot()
	out := make([]core.DisplayInfo, len(ms))
	for i, m := range ms {
		out[i] = m.DisplayInfo
	}
	return out
}

// ReleaseIdle drops D3D's staging allocations after a capture burst.
func (d *desktop) ReleaseIdle() {
	d.gpuMu.Lock()
	d.gpu.close()
	if !d.closed {
		_ = d.gpu.init()
	}
	d.gpuMu.Unlock()
}

func (d *desktop) Close() error {
	d.gpuMu.Lock()
	d.closed = true
	d.gpu.close()
	d.gpuMu.Unlock()
	d.mu.Lock()
	d.monitors = nil
	d.mu.Unlock()
	return nil
}
