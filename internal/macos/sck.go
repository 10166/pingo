//go:build darwin

package macos

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/10166/pingo/internal/core"
)

const (
	// kCVPixelFormatType_32BGRA = 'BGRA' = 0x42475241
	cvPixelFormat32BGRA uint32 = 0x42475241
	// kCVPixelBufferLock_ReadOnly = 1
	cvPixelBufferLockReadOnly uint64 = 1
	// kCGDisplayBeginConfigurationFlag = 1 << 0
	cgDisplayBeginConfigFlag uint32 = 1 << 0
)

var (
	reconfigOnce     sync.Once
	reconfigCallback uintptr
	reconfigMu       sync.Mutex
	reconfigTargets  = map[*SCKCapturer]struct{}{}
)

func ensureDisplayReconfigCallback() {
	reconfigOnce.Do(func() {
		reconfigCallback = purego.NewCallback(func(_ uint32, flags uint32, _ uintptr) {
			// Ignore begin-configuration notifications; refresh once reconfiguration finishes.
			if flags&cgDisplayBeginConfigFlag != 0 {
				return
			}
			reconfigMu.Lock()
			for c := range reconfigTargets {
				c.signalDisplayChange()
			}
			reconfigMu.Unlock()
		})
		if cgDisplayRegisterReconfigFn != nil {
			_ = cgDisplayRegisterReconfigFn(reconfigCallback, 0)
		}
	})
}

// SCKCapturer implements core.ScreenCapturer using macOS 14+ ScreenCaptureKit via purego/objc.
type SCKCapturer struct {
	metal core.MetalBridge

	mu           sync.RWMutex
	displays     []core.DisplayInfo
	filters      map[core.DisplayID]objc.ID // retained SCContentFilter per display
	lastSCKErr   error
	closed       bool
	showsCursor  bool
	refreshCh    chan struct{}
	stopCh       chan struct{}
	listenerOnce sync.Once
	closeOnce    sync.Once
}

// NewSCKCapturer creates a new ScreenCaptureKit capturer. metal may be nil if Metal binding is skipped.
func NewSCKCapturer(metal core.MetalBridge) (*SCKCapturer, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	c := &SCKCapturer{
		metal:       metal,
		filters:     make(map[core.DisplayID]objc.ID),
		showsCursor: false,
		refreshCh:   make(chan struct{}, 1),
		stopCh:      make(chan struct{}),
	}
	return c, nil
}

func (c *SCKCapturer) startReconfigListener() {
	c.listenerOnce.Do(func() {
		ensureDisplayReconfigCallback()
		reconfigMu.Lock()
		reconfigTargets[c] = struct{}{}
		reconfigMu.Unlock()

		go func() {
			for {
				select {
				case <-c.stopCh:
					return
				case <-c.refreshCh:
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					_ = c.RefreshDisplays(ctx)
					cancel()
				}
			}
		}()
	})
}

func (c *SCKCapturer) signalDisplayChange() {
	select {
	case c.refreshCh <- struct{}{}:
	default:
	}
}

// Warmup pre-caches display metadata and SCContentFilter instances and registers
// the singleton display reconfiguration callback.
func (c *SCKCapturer) Warmup(ctx context.Context) error {
	if err := initRuntime(); err != nil {
		return err
	}
	c.startReconfigListener()
	return c.RefreshDisplays(ctx)
}

// RefreshDisplays queries CoreGraphics/AppKit display topology and pre-caches
// SCShareableContent + SCContentFilter objects for each display.
func (c *SCKCapturer) RefreshDisplays(ctx context.Context) error {
	if err := initRuntime(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	c.mu.RLock()
	if c.closed {
		c.mu.RUnlock()
		return errors.New("macos: capturer is closed")
	}
	c.mu.RUnlock()

	// Step 1: Always refresh CG/NSScreen display metadata (works without Screen Recording TCC).
	cgDisplays := enumerateCGDisplays()
	c.mu.Lock()
	if !c.closed {
		c.displays = cgDisplays
	}
	c.mu.Unlock()

	// Step 2: Query SCShareableContent asynchronously and build per-display SCContentFilter cache.
	scCls := class("SCShareableContent")
	filterCls := class("SCContentFilter")
	if scCls == 0 || filterCls == 0 {
		return errors.New("macos: ScreenCaptureKit classes unavailable (requires macOS 14+)")
	}

	type scResult struct {
		filters map[core.DisplayID]objc.ID
		err     error
	}
	resCh := make(chan scResult, 1)

	blk := objc.NewBlock(func(_ objc.Block, content objc.ID, errObj objc.ID) {
		var out scResult
		WithAutoreleasePool(func() {
			if errObj != 0 {
				out.err = nsError(errObj)
				return
			}
			if content == 0 {
				out.err = errors.New("macos: SCShareableContent returned nil")
				return
			}
			scDisplays := arrayItems(send(content, "displays"))
			scApps := arrayItems(send(content, "applications"))
			scWindows := arrayItems(send(content, "windows"))
			emptyArr := send(class("NSArray"), "array")

			selfPID := os.Getpid()
			var excludedApps []objc.ID
			for _, appObj := range scApps {
				if int(sendInt(appObj, "processID")) == selfPID {
					excludedApps = append(excludedApps, appObj)
				}
			}
			var excludedAppsNS objc.ID
			if len(excludedApps) > 0 {
				excludedAppsNS = send(class("NSMutableArray"), "arrayWithCapacity:", uintptr(len(excludedApps)))
				for _, appObj := range excludedApps {
					send(excludedAppsNS, "addObject:", uintptr(appObj))
				}
			}

			excludedWinsNS := emptyArr
			var selfWins []objc.ID
			for _, winObj := range scWindows {
				owner := send(winObj, "owningApplication")
				if owner != 0 && int(sendInt(owner, "processID")) == selfPID {
					selfWins = append(selfWins, winObj)
				}
			}
			if len(selfWins) > 0 {
				arr := send(class("NSMutableArray"), "arrayWithCapacity:", uintptr(len(selfWins)))
				for _, wObj := range selfWins {
					send(arr, "addObject:", uintptr(wObj))
				}
				excludedWinsNS = arr
			}

			filters := make(map[core.DisplayID]objc.ID, len(scDisplays))
			for _, scDisp := range scDisplays {
				dispID := core.DisplayID(uint32(send(scDisp, "displayID")))
				var f objc.ID
				if excludedAppsNS != 0 {
					f = send(send(filterCls, "alloc"), "initWithDisplay:excludingApplications:exceptingWindows:",
						uintptr(scDisp), uintptr(excludedAppsNS), uintptr(emptyArr))
				}
				if f == 0 {
					f = send(send(filterCls, "alloc"), "initWithDisplay:excludingWindows:", uintptr(scDisp), uintptr(excludedWinsNS))
				}
				if f != 0 {
					filters[dispID] = f
				}
			}
			out.filters = filters
		})
		resCh <- out
	})
	copied := blk.Copy()

	send(scCls, "getShareableContentExcludingDesktopWindows:onScreenWindowsOnly:completionHandler:",
		boolArg(false), boolArg(true), uintptr(copied))

	var res scResult
	select {
	case res = <-resCh:
		copied.Release()
		blk.Release()
	case <-ctx.Done():
		// Keep block alive until OS invokes completion handler, then release.
		go func() {
			r := <-resCh
			for _, f := range r.filters {
				releaseObj(f)
			}
			copied.Release()
			blk.Release()
		}()
		return ctx.Err()
	}

	if res.err != nil {
		c.mu.Lock()
		c.lastSCKErr = res.err
		c.mu.Unlock()
		return res.err
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		for _, f := range res.filters {
			releaseObj(f)
		}
		return errors.New("macos: capturer is closed")
	}
	oldFilters := c.filters
	c.filters = res.filters
	c.lastSCKErr = nil
	c.mu.Unlock()

	for _, f := range oldFilters {
		releaseObj(f)
	}
	return nil
}

// Displays returns a copy of the cached displays without blocking on IPC.
func (c *SCKCapturer) Displays() []core.DisplayInfo {
	c.mu.RLock()
	if len(c.displays) > 0 {
		out := make([]core.DisplayInfo, len(c.displays))
		copy(out, c.displays)
		c.mu.RUnlock()
		return out
	}
	c.mu.RUnlock()

	// Fallback if Displays() is called before Warmup().
	if err := initRuntime(); err != nil {
		return nil
	}
	ds := enumerateCGDisplays()
	c.mu.Lock()
	if !c.closed && len(c.displays) == 0 {
		c.displays = ds
	}
	out := make([]core.DisplayInfo, len(c.displays))
	copy(out, c.displays)
	c.mu.Unlock()
	return out
}

func (c *SCKCapturer) lookupDisplayAndFilter(ctx context.Context, id core.DisplayID) (core.DisplayInfo, objc.ID, error) {
	c.mu.RLock()
	closed := c.closed
	var disp core.DisplayInfo
	var foundDisp bool
	for _, d := range c.displays {
		if d.ID == id {
			disp = d
			foundDisp = true
			break
		}
	}
	filter := c.filters[id]
	if filter != 0 {
		retainObj(filter)
	}
	c.mu.RUnlock()

	if closed {
		if filter != 0 {
			releaseObj(filter)
		}
		return core.DisplayInfo{}, 0, errors.New("macos: capturer is closed")
	}

	if filter == 0 || !foundDisp {
		if err := c.RefreshDisplays(ctx); err != nil {
			if filter != 0 {
				releaseObj(filter)
			}
			return core.DisplayInfo{}, 0, err
		}
		c.mu.RLock()
		for _, d := range c.displays {
			if d.ID == id {
				disp = d
				foundDisp = true
				break
			}
		}
		filter = c.filters[id]
		if filter != 0 {
			retainObj(filter)
		}
		c.mu.RUnlock()
	}

	if !foundDisp {
		if filter != 0 {
			releaseObj(filter)
		}
		return core.DisplayInfo{}, 0, fmt.Errorf("macos: display %d not found", id)
	}
	if filter == 0 {
		return core.DisplayInfo{}, 0, fmt.Errorf("macos: no SCContentFilter cached for display %d", id)
	}
	return disp, filter, nil
}

// CaptureDisplay captures the full target display via SCScreenshotManager.captureSampleBufferWithFilter
// and zero-copy extracts IOSurfaceRef + binds an MTLTexture when MetalBridge is available.
func (c *SCKCapturer) CaptureDisplay(ctx context.Context, id core.DisplayID) (*core.CapturedFrame, *core.CaptureTiming, error) {
	if err := initRuntime(); err != nil {
		return nil, nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	start := time.Now()
	timing := &core.CaptureTiming{
		HotkeyAt: start,
	}

	disp, filter, err := c.lookupDisplayAndFilter(ctx, id)
	if err != nil {
		return nil, timing, err
	}
	defer releaseObj(filter)

	pw := disp.PhysicalSize.W
	ph := disp.PhysicalSize.H
	if pw <= 0 || ph <= 0 {
		scale := disp.Scale
		if scale <= 0 {
			scale = 1
		}
		pw = int(math.Round(disp.Bounds.W * scale))
		ph = int(math.Round(disp.Bounds.H * scale))
	}

	sbuf, cbTime, err := c.captureSampleBuffer(ctx, filter, pw, ph, nil)
	if err != nil {
		return nil, timing, err
	}
	timing.SampleBufferReadyNs = cbTime.Sub(start).Nanoseconds()

	pb := cmSampleBufferGetImageBufferFn(sbuf)
	if pb == 0 {
		cfRelease(sbuf)
		return nil, timing, errors.New("macos: CMSampleBufferGetImageBuffer returned nil")
	}
	ioSurf := cvPixelBufferGetIOSurfaceFn(pb)
	w := int(cvPixelBufferGetWidthFn(pb))
	h := int(cvPixelBufferGetHeightFn(pb))
	bpr := int(cvPixelBufferGetBytesPerRowFn(pb))
	if w <= 0 {
		w = pw
	}
	if h <= 0 {
		h = ph
	}

	var metalTex uintptr
	if c.metal != nil && ioSurf != 0 {
		bindStart := time.Now()
		tex, bindErr := c.metal.BindIOSurfaceTexture(ioSurf, w, h, core.PixelFormatBGRA8)
		timing.MetalBindNs = time.Since(bindStart).Nanoseconds()
		if bindErr == nil {
			metalTex = tex
		}
	}
	timing.TotalFreezeNs = time.Since(start).Nanoseconds()

	frame := &core.CapturedFrame{
		DisplayID:    id,
		Bounds:       disp.Bounds,
		Width:        w,
		Height:       h,
		BytesPerRow:  bpr,
		Scale:        disp.Scale,
		Format:       core.PixelFormatBGRA8,
		IOSurfaceRef: ioSurf,
		MetalTexture: metalTex,
		SampleBuffer: sbuf,
		ReleaseFunc:  makeFrameReleaseFunc(sbuf, metalTex, c.metal),
	}
	return frame, timing, nil
}

// CaptureRect captures a specific logical rectangle on display id (used by scrolling capture).
// The returned frame materializes CPU BGRA pixels in frame.Pixels for immediate frame differencing.
func (c *SCKCapturer) CaptureRect(ctx context.Context, id core.DisplayID, rect core.LogicalRect) (*core.CapturedFrame, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	disp, filter, err := c.lookupDisplayAndFilter(ctx, id)
	if err != nil {
		return nil, err
	}
	defer releaseObj(filter)

	clamped := disp.Bounds.Intersect(rect)
	if clamped.Empty() {
		return nil, fmt.Errorf("macos: capture rect %+v is outside display %d bounds %+v", rect, id, disp.Bounds)
	}

	scale := disp.Scale
	if scale <= 0 {
		scale = 1
	}
	localSrc := CGRect{
		Origin: CGPoint{
			X: clamped.X - disp.Bounds.X,
			Y: clamped.Y - disp.Bounds.Y,
		},
		Size: CGSize{
			Width:  clamped.W,
			Height: clamped.H,
		},
	}
	pw := int(math.Round(clamped.W * scale))
	ph := int(math.Round(clamped.H * scale))
	if pw < 1 {
		pw = 1
	}
	if ph < 1 {
		ph = 1
	}

	sbuf, _, err := c.captureSampleBuffer(ctx, filter, pw, ph, &localSrc)
	if err != nil {
		return nil, err
	}

	pb := cmSampleBufferGetImageBufferFn(sbuf)
	if pb == 0 {
		cfRelease(sbuf)
		return nil, errors.New("macos: CMSampleBufferGetImageBuffer returned nil")
	}
	ioSurf := cvPixelBufferGetIOSurfaceFn(pb)
	w := int(cvPixelBufferGetWidthFn(pb))
	h := int(cvPixelBufferGetHeightFn(pb))
	bpr := int(cvPixelBufferGetBytesPerRowFn(pb))

	pixels, copyErr := copyPixelBufferBGRA(pb, w, h, bpr)
	if copyErr != nil {
		cfRelease(sbuf)
		return nil, copyErr
	}

	frame := &core.CapturedFrame{
		DisplayID:    id,
		Bounds:       clamped,
		Width:        w,
		Height:       h,
		BytesPerRow:  bpr,
		Scale:        scale,
		Format:       core.PixelFormatBGRA8,
		IOSurfaceRef: ioSurf,
		SampleBuffer: sbuf,
		Pixels:       pixels,
		ReleaseFunc:  makeFrameReleaseFunc(sbuf, 0, nil),
	}
	return frame, nil
}

func (c *SCKCapturer) captureSampleBuffer(ctx context.Context, filter objc.ID, width, height int, sourceRect *CGRect) (uintptr, time.Time, error) {
	mgrCls := class("SCScreenshotManager")
	cfgCls := class("SCStreamConfiguration")
	if mgrCls == 0 || cfgCls == 0 {
		return 0, time.Time{}, errors.New("macos: SCScreenshotManager unavailable (requires macOS 14+)")
	}

	c.mu.RLock()
	showsCursor := c.showsCursor
	c.mu.RUnlock()

	var cfg objc.ID
	WithAutoreleasePool(func() {
		cfg = send(send(cfgCls, "alloc"), "init")
		if cfg == 0 {
			return
		}
		send(cfg, "setWidth:", uintptr(width))
		send(cfg, "setHeight:", uintptr(height))
		send(cfg, "setPixelFormat:", uintptr(cvPixelFormat32BGRA))
		send(cfg, "setShowsCursor:", boolArg(showsCursor))
		send(cfg, "setScalesToFit:", boolArg(false))
		if sourceRect != nil {
			msgSetRect(cfg, sel("setSourceRect:"), *sourceRect)
		}
	})
	if cfg == 0 {
		return 0, time.Time{}, errors.New("macos: failed to allocate SCStreamConfiguration")
	}
	defer releaseObj(cfg)

	type capResult struct {
		sbuf   uintptr
		err    error
		cbTime time.Time
	}
	resCh := make(chan capResult, 1)

	blk := objc.NewBlock(func(_ objc.Block, sampleBuffer uintptr, errObj objc.ID) {
		now := time.Now()
		var out capResult
		out.cbTime = now
		WithAutoreleasePool(func() {
			if errObj != 0 {
				out.err = nsError(errObj)
				return
			}
			if sampleBuffer == 0 {
				out.err = errors.New("macos: SCScreenshotManager returned nil CMSampleBuffer")
				return
			}
			// Retain CMSampleBufferRef before callback scope exits.
			out.sbuf = cfRetain(sampleBuffer)
		})
		resCh <- out
	})
	copied := blk.Copy()

	send(mgrCls, "captureSampleBufferWithFilter:configuration:completionHandler:",
		uintptr(filter), uintptr(cfg), uintptr(copied))

	var res capResult
	select {
	case res = <-resCh:
		copied.Release()
		blk.Release()
	case <-ctx.Done():
		go func() {
			r := <-resCh
			if r.sbuf != 0 {
				cfRelease(r.sbuf)
			}
			copied.Release()
			blk.Release()
		}()
		return 0, time.Time{}, ctx.Err()
	}

	if res.err != nil {
		return 0, res.cbTime, res.err
	}
	return res.sbuf, res.cbTime, nil
}

// Close releases cached ScreenCaptureKit filters and unregisters the display listener.
func (c *SCKCapturer) Close() error {
	c.closeOnce.Do(func() {
		reconfigMu.Lock()
		delete(reconfigTargets, c)
		reconfigMu.Unlock()

		close(c.stopCh)

		c.mu.Lock()
		c.closed = true
		filters := c.filters
		c.filters = nil
		c.displays = nil
		c.mu.Unlock()

		for _, f := range filters {
			releaseObj(f)
		}
	})
	return nil
}

func makeFrameReleaseFunc(sampleBuffer uintptr, metalTex uintptr, metal core.MetalBridge) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			if metalTex != 0 && metal != nil {
				metal.ReleaseTexture(metalTex)
			}
			if sampleBuffer != 0 {
				cfRelease(sampleBuffer)
			}
		})
	}
}

// MaterializePixels copies BGRA8 pixel bytes from a CapturedFrame's SampleBuffer
// when CPU pixel access is needed (cropping, saving, OCR, magnifier).
// If frame.Pixels is already populated, it returns it directly.
func MaterializePixels(frame *core.CapturedFrame) ([]byte, error) {
	if frame == nil {
		return nil, errors.New("macos: nil CapturedFrame")
	}
	if len(frame.Pixels) > 0 {
		return frame.Pixels, nil
	}
	if frame.SampleBuffer == 0 {
		return nil, errors.New("macos: frame has neither Pixels nor SampleBuffer")
	}
	if err := initRuntime(); err != nil {
		return nil, err
	}
	pb := cmSampleBufferGetImageBufferFn(frame.SampleBuffer)
	if pb == 0 {
		return nil, errors.New("macos: CMSampleBufferGetImageBuffer returned nil")
	}
	w := frame.Width
	h := frame.Height
	bpr := frame.BytesPerRow
	if w <= 0 {
		w = int(cvPixelBufferGetWidthFn(pb))
		frame.Width = w
	}
	if h <= 0 {
		h = int(cvPixelBufferGetHeightFn(pb))
		frame.Height = h
	}
	if bpr <= 0 {
		bpr = int(cvPixelBufferGetBytesPerRowFn(pb))
		frame.BytesPerRow = bpr
	}
	pix, err := copyPixelBufferBGRA(pb, w, h, bpr)
	if err != nil {
		return nil, err
	}
	frame.Pixels = pix
	return frame.Pixels, nil
}

// FrameToNRGBA converts a CapturedFrame into an independent *image.NRGBA copy.
func FrameToNRGBA(frame *core.CapturedFrame) (*image.NRGBA, error) {
	if frame == nil {
		return nil, errors.New("macos: nil CapturedFrame")
	}
	pix, err := MaterializePixels(frame)
	if err != nil {
		return nil, err
	}
	return PixelsToNRGBA(pix, frame.Width, frame.Height, frame.BytesPerRow, frame.Format)
}

// PixelsToNRGBA converts raw BGRA8 or RGBA8 bytes (with optional row padding) into *image.NRGBA.
func PixelsToNRGBA(pix []byte, width, height, bytesPerRow int, format core.PixelFormat) (*image.NRGBA, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("macos: invalid frame dimensions %dx%d", width, height)
	}
	minStride := width * 4
	if bytesPerRow < minStride {
		bytesPerRow = minStride
	}
	needed := (height-1)*bytesPerRow + minStride
	if len(pix) < needed {
		return nil, fmt.Errorf("macos: pixel buffer too small (%d < %d)", len(pix), needed)
	}

	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	if format == core.PixelFormatRGBA8 {
		for y := 0; y < height; y++ {
			srcRow := pix[y*bytesPerRow : y*bytesPerRow+minStride]
			dstRow := out.Pix[y*out.Stride : y*out.Stride+minStride]
			copy(dstRow, srcRow)
		}
		return out, nil
	}

	// BGRA8 -> RGBA8 (straight alpha; ScreenCaptureKit 32BGRA screen buffers are opaque/straight).
	for y := 0; y < height; y++ {
		srcRow := pix[y*bytesPerRow : y*bytesPerRow+minStride]
		dstRow := out.Pix[y*out.Stride : y*out.Stride+minStride]
		for x := 0; x < minStride; x += 4 {
			dstRow[x+0] = srcRow[x+2] // R
			dstRow[x+1] = srcRow[x+1] // G
			dstRow[x+2] = srcRow[x+0] // B
			dstRow[x+3] = srcRow[x+3] // A
		}
	}
	return out, nil
}

func copyPixelBufferBGRA(pb uintptr, width, height, bytesPerRow int) ([]byte, error) {
	if pb == 0 || width <= 0 || height <= 0 {
		return nil, errors.New("macos: invalid CVPixelBuffer")
	}
	if rc := cvPixelBufferLockBaseAddrFn(pb, cvPixelBufferLockReadOnly); rc != 0 {
		return nil, fmt.Errorf("macos: CVPixelBufferLockBaseAddress failed: %d", rc)
	}
	defer cvPixelBufferUnlockBaseAddrFn(pb, cvPixelBufferLockReadOnly)

	base := cvPixelBufferGetBaseAddrFn(pb)
	if base == 0 {
		return nil, errors.New("macos: CVPixelBufferGetBaseAddress returned nil")
	}
	if bytesPerRow < width*4 {
		bytesPerRow = width * 4
	}
	total := bytesPerRow * height
	src := unsafe.Slice(*(**byte)(unsafe.Pointer(&base)), total)
	dst := make([]byte, total)
	copy(dst, src)
	return dst, nil
}

func enumerateCGDisplays() []core.DisplayInfo {
	const maxDisplays = 32
	var ids [maxDisplays]uint32
	var count uint32
	if cgGetActiveDisplayListFn == nil || cgGetActiveDisplayListFn(maxDisplays, &ids[0], &count) != 0 || count == 0 {
		return nil
	}

	mainID := cgMainDisplayIDFn()
	primaryH := primaryDisplayHeight()

	// Collect NSScreen work areas & backing scales if AppKit screens are available.
	type screenMeta struct {
		workArea core.LogicalRect
		scale    float64
	}
	nsMeta := make(map[uint32]screenMeta, count)
	WithAutoreleasePool(func() {
		screens := arrayItems(send(class("NSScreen"), "screens"))
		if len(screens) == 0 {
			return
		}
		key := nsString("NSScreenNumber")
		for _, s := range screens {
			desc := send(s, "deviceDescription")
			num := send(desc, "objectForKey:", uintptr(key))
			if num == 0 {
				continue
			}
			did := uint32(send(num, "unsignedIntValue"))
			visFrame := msgGetRect(s, sel("visibleFrame"))
			scale := msgGetFloat64(s, sel("backingScaleFactor"))
			nsMeta[did] = screenMeta{
				workArea: AppKitRectToTopLeft(visFrame, primaryH),
				scale:    scale,
			}
		}
	})

	out := make([]core.DisplayInfo, 0, count)
	for i := uint32(0); i < count; i++ {
		did := ids[i]
		cgBounds := cgDisplayBoundsFn(did)
		bounds := core.LogicalRect{
			X: cgBounds.Origin.X,
			Y: cgBounds.Origin.Y,
			W: cgBounds.Size.Width,
			H: cgBounds.Size.Height,
		}
		pw, ph := displayPixelDimensions(did)
		scale := 1.0
		if bounds.W > 0 && pw > 0 {
			scale = float64(pw) / bounds.W
		}
		workArea := bounds
		if meta, ok := nsMeta[did]; ok {
			if !meta.workArea.Empty() {
				workArea = meta.workArea
			}
			if meta.scale > 0 {
				scale = meta.scale
				// On Retina/HiDPI scaled modes, ensure PhysicalSize reflects backing pixels (Bounds * Scale).
				expectedW := int(math.Round(bounds.W * scale))
				expectedH := int(math.Round(bounds.H * scale))
				if expectedW > pw {
					pw = expectedW
				}
				if expectedH > ph {
					ph = expectedH
				}
			}
		}
		out = append(out, core.DisplayInfo{
			ID:           core.DisplayID(did),
			Bounds:       bounds,
			WorkArea:     workArea,
			PhysicalSize: core.PhysicalSize{W: pw, H: ph},
			Scale:        scale,
			IsPrimary:    did == mainID,
		})
	}
	return out
}

// displayPixelDimensions returns the backing pixel dimensions of display did using
// CGDisplayCopyDisplayMode (which returns true Retina pixels on HiDPI modes, unlike
// CGDisplayPixelsWide which returns logical point width on scaled displays).
func displayPixelDimensions(did uint32) (int, int) {
	if cgDisplayCopyDisplayModeFn != nil && cgDisplayModeGetPixelWidthFn != nil && cgDisplayModeGetPixelHeightFn != nil {
		mode := cgDisplayCopyDisplayModeFn(did)
		if mode != 0 {
			pw := int(cgDisplayModeGetPixelWidthFn(mode))
			ph := int(cgDisplayModeGetPixelHeightFn(mode))
			if cgDisplayModeReleaseFn != nil {
				cgDisplayModeReleaseFn(mode)
			}
			if pw > 0 && ph > 0 {
				return pw, ph
			}
		}
	}
	return int(cgDisplayPixelsWideFn(did)), int(cgDisplayPixelsHighFn(did))
}
