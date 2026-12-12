//go:build darwin

package macos

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/10166/pingo/internal/core"
)

// CGRect, CGPoint, CGSize mirror CoreGraphics / Foundation 64-bit structs.
type CGPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type CGSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type CGRect struct {
	_      structs.HostLayout
	Origin CGPoint
	Size   CGSize
}

const (
	nsUTF8StringEncoding = 4
)

var (
	rtOnce sync.Once
	rtErr  error

	libObjC   uintptr
	libCF     uintptr
	libCG     uintptr
	libAppKit uintptr
	libFound  uintptr
	libCM     uintptr
	libCV     uintptr
	libIOSurf uintptr
	libMetal  uintptr
	libSCK    uintptr
	libVision uintptr
	libAppSvc uintptr
	libSM     uintptr

	msgSendAddr uintptr
	poolPushFn  uintptr
	poolPopFn   uintptr

	// Typed objc_msgSend variants for float/struct ABIs on arm64/amd64.
	msgGetRect      func(obj objc.ID, sel objc.SEL) CGRect
	msgSetRect      func(obj objc.ID, sel objc.SEL, r CGRect)
	msgSetRectBool  func(obj objc.ID, sel objc.SEL, r CGRect, display bool)
	msgGetPoint     func(obj objc.ID, sel objc.SEL) CGPoint
	msgGetFloat64   func(obj objc.ID, sel objc.SEL) float64
	msgGetFloat32   func(obj objc.ID, sel objc.SEL) float32
	msgTexDesc2D    func(cls objc.ID, sel objc.SEL, pixelFormat uint, width, height uint, mipmapped bool) objc.ID
	msgNewTexIOSurf func(dev objc.ID, sel objc.SEL, desc objc.ID, ioSurface uintptr, plane uint) objc.ID

	// CoreFoundation
	cfReleaseFn  func(cf uintptr)
	cfRetainFn   func(cf uintptr) uintptr
	cfDataCreate func(allocator uintptr, bytes *byte, length int) uintptr

	// CoreGraphics
	cgMainDisplayIDFn                func() uint32
	cgGetActiveDisplayListFn         func(maxDisplays uint32, activeDisplays *uint32, displayCount *uint32) int32
	cgDisplayBoundsFn                func(display uint32) CGRect
	cgDisplayPixelsWideFn            func(display uint32) uint
	cgDisplayPixelsHighFn            func(display uint32) uint
	cgDisplayCopyDisplayModeFn       func(display uint32) uintptr
	cgDisplayModeGetPixelWidthFn     func(mode uintptr) uint
	cgDisplayModeGetPixelHeightFn    func(mode uintptr) uint
	cgDisplayModeReleaseFn           func(mode uintptr)
	cgDisplayRegisterReconfigFn      func(callback uintptr, userInfo uintptr) int32
	cgDisplayRemoveReconfigFn        func(callback uintptr, userInfo uintptr) int32
	cgPreflightScreenCaptureAccess   func() bool
	cgRequestScreenCaptureAccess     func() bool
	cgWindowListCopyWindowInfoFn     func(option uint32, relativeToWindow uint32) uintptr
	cgRectMakeWithDictRepFn          func(dict uintptr, rect *CGRect) bool
	cgEventCreateFn                  func(source uintptr) uintptr
	cgEventGetLocationFn             func(event uintptr) CGPoint
	cgColorSpaceCreateDeviceRGBFn    func() uintptr
	cgColorSpaceReleaseFn            func(cs uintptr)
	cgDataProviderCreateWithCFDataFn func(data uintptr) uintptr
	cgDataProviderReleaseFn          func(provider uintptr)
	cgImageCreateFn                  func(width, height, bitsPerComponent, bitsPerPixel, bytesPerRow uint, space uintptr, bitmapInfo uint32, provider uintptr, decode uintptr, shouldInterpolate bool, intent int32) uintptr
	cgImageReleaseFn                 func(image uintptr)

	// CoreMedia / CoreVideo
	cmSampleBufferGetImageBufferFn func(sbuf uintptr) uintptr
	cvPixelBufferGetIOSurfaceFn    func(pixelBuffer uintptr) uintptr
	cvPixelBufferGetWidthFn        func(pixelBuffer uintptr) uint
	cvPixelBufferGetHeightFn       func(pixelBuffer uintptr) uint
	cvPixelBufferGetBytesPerRowFn  func(pixelBuffer uintptr) uint
	cvPixelBufferLockBaseAddrFn    func(pixelBuffer uintptr, lockFlags uint64) int32
	cvPixelBufferUnlockBaseAddrFn  func(pixelBuffer uintptr, unlockFlags uint64) int32
	cvPixelBufferGetBaseAddrFn     func(pixelBuffer uintptr) uintptr

	// Metal
	mtlCreateSystemDefaultDeviceFn func() objc.ID

	// ApplicationServices (AXUIElement)
	axIsProcessTrustedFn            func() bool
	axUIElementCreateSystemWideFn   func() uintptr
	axUIElementCreateApplicationFn  func(pid int32) uintptr
	axUIElementGetPidFn             func(element uintptr, pid *int32) int32
	axUIElementCopyElementAtPosFn   func(application uintptr, x float32, y float32, element *uintptr) int32
	axUIElementCopyAttributeValueFn func(element uintptr, attribute uintptr, value *uintptr) int32
	axValueGetTypeFn                func(value uintptr) int32
	axValueGetValueFn               func(value uintptr, theType int32, valuePtr unsafe.Pointer) bool

	selMu    sync.RWMutex
	selCache = map[string]objc.SEL{}
	clsCache = map[string]objc.ID{}
)

func initRuntime() error {
	rtOnce.Do(func() {
		var err error
		dl := func(path string) uintptr {
			if err != nil {
				return 0
			}
			h, e := purego.Dlopen(path, purego.RTLD_GLOBAL|purego.RTLD_NOW)
			if e != nil {
				err = fmt.Errorf("macos: dlopen %s: %w", path, e)
				return 0
			}
			return h
		}

		libObjC = dl("/usr/lib/libobjc.A.dylib")
		libCF = dl("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
		libCG = dl("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
		libFound = dl("/System/Library/Frameworks/Foundation.framework/Foundation")
		libAppKit = dl("/System/Library/Frameworks/AppKit.framework/AppKit")
		libCM = dl("/System/Library/Frameworks/CoreMedia.framework/CoreMedia")
		libCV = dl("/System/Library/Frameworks/CoreVideo.framework/CoreVideo")
		libIOSurf = dl("/System/Library/Frameworks/IOSurface.framework/IOSurface")
		libMetal = dl("/System/Library/Frameworks/Metal.framework/Metal")
		libSCK = dl("/System/Library/Frameworks/ScreenCaptureKit.framework/ScreenCaptureKit")
		libVision = dl("/System/Library/Frameworks/Vision.framework/Vision")
		libAppSvc = dl("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices")
		libSM = dl("/System/Library/Frameworks/ServiceManagement.framework/ServiceManagement")
		if err != nil {
			rtErr = err
			return
		}

		msgSendAddr, err = purego.Dlsym(libObjC, "objc_msgSend")
		if err != nil {
			rtErr = fmt.Errorf("macos: dlsym objc_msgSend: %w", err)
			return
		}
		stret := msgSendAddr
		if runtime.GOARCH == "amd64" {
			stret, err = purego.Dlsym(libObjC, "objc_msgSend_stret")
			if err != nil {
				rtErr = fmt.Errorf("macos: dlsym objc_msgSend_stret: %w", err)
				return
			}
		}

		poolPushFn, err = purego.Dlsym(libObjC, "objc_autoreleasePoolPush")
		if err != nil {
			rtErr = fmt.Errorf("macos: dlsym objc_autoreleasePoolPush: %w", err)
			return
		}
		poolPopFn, err = purego.Dlsym(libObjC, "objc_autoreleasePoolPop")
		if err != nil {
			rtErr = fmt.Errorf("macos: dlsym objc_autoreleasePoolPop: %w", err)
			return
		}

		purego.RegisterFunc(&msgGetRect, stret)
		purego.RegisterFunc(&msgSetRect, msgSendAddr)
		purego.RegisterFunc(&msgSetRectBool, msgSendAddr)
		purego.RegisterFunc(&msgGetPoint, msgSendAddr)
		purego.RegisterFunc(&msgGetFloat64, msgSendAddr)
		purego.RegisterFunc(&msgGetFloat32, msgSendAddr)
		purego.RegisterFunc(&msgTexDesc2D, msgSendAddr)
		purego.RegisterFunc(&msgNewTexIOSurf, msgSendAddr)

		// CoreFoundation
		purego.RegisterLibFunc(&cfReleaseFn, libCF, "CFRelease")
		purego.RegisterLibFunc(&cfRetainFn, libCF, "CFRetain")
		purego.RegisterLibFunc(&cfDataCreate, libCF, "CFDataCreate")

		// CoreGraphics
		purego.RegisterLibFunc(&cgMainDisplayIDFn, libCG, "CGMainDisplayID")
		purego.RegisterLibFunc(&cgGetActiveDisplayListFn, libCG, "CGGetActiveDisplayList")
		purego.RegisterLibFunc(&cgDisplayBoundsFn, libCG, "CGDisplayBounds")
		purego.RegisterLibFunc(&cgDisplayPixelsWideFn, libCG, "CGDisplayPixelsWide")
		purego.RegisterLibFunc(&cgDisplayPixelsHighFn, libCG, "CGDisplayPixelsHigh")
		purego.RegisterLibFunc(&cgDisplayCopyDisplayModeFn, libCG, "CGDisplayCopyDisplayMode")
		purego.RegisterLibFunc(&cgDisplayModeGetPixelWidthFn, libCG, "CGDisplayModeGetPixelWidth")
		purego.RegisterLibFunc(&cgDisplayModeGetPixelHeightFn, libCG, "CGDisplayModeGetPixelHeight")
		purego.RegisterLibFunc(&cgDisplayModeReleaseFn, libCG, "CGDisplayModeRelease")
		purego.RegisterLibFunc(&cgDisplayRegisterReconfigFn, libCG, "CGDisplayRegisterReconfigurationCallback")
		purego.RegisterLibFunc(&cgDisplayRemoveReconfigFn, libCG, "CGDisplayRemoveReconfigurationCallback")
		purego.RegisterLibFunc(&cgPreflightScreenCaptureAccess, libCG, "CGPreflightScreenCaptureAccess")
		purego.RegisterLibFunc(&cgRequestScreenCaptureAccess, libCG, "CGRequestScreenCaptureAccess")
		purego.RegisterLibFunc(&cgWindowListCopyWindowInfoFn, libCG, "CGWindowListCopyWindowInfo")
		purego.RegisterLibFunc(&cgRectMakeWithDictRepFn, libCG, "CGRectMakeWithDictionaryRepresentation")
		purego.RegisterLibFunc(&cgEventCreateFn, libCG, "CGEventCreate")
		purego.RegisterLibFunc(&cgEventGetLocationFn, libCG, "CGEventGetLocation")
		purego.RegisterLibFunc(&cgColorSpaceCreateDeviceRGBFn, libCG, "CGColorSpaceCreateDeviceRGB")
		purego.RegisterLibFunc(&cgColorSpaceReleaseFn, libCG, "CGColorSpaceRelease")
		purego.RegisterLibFunc(&cgDataProviderCreateWithCFDataFn, libCG, "CGDataProviderCreateWithCFData")
		purego.RegisterLibFunc(&cgDataProviderReleaseFn, libCG, "CGDataProviderRelease")
		purego.RegisterLibFunc(&cgImageCreateFn, libCG, "CGImageCreate")
		purego.RegisterLibFunc(&cgImageReleaseFn, libCG, "CGImageRelease")

		// CoreMedia / CoreVideo
		purego.RegisterLibFunc(&cmSampleBufferGetImageBufferFn, libCM, "CMSampleBufferGetImageBuffer")
		purego.RegisterLibFunc(&cvPixelBufferGetIOSurfaceFn, libCV, "CVPixelBufferGetIOSurface")
		purego.RegisterLibFunc(&cvPixelBufferGetWidthFn, libCV, "CVPixelBufferGetWidth")
		purego.RegisterLibFunc(&cvPixelBufferGetHeightFn, libCV, "CVPixelBufferGetHeight")
		purego.RegisterLibFunc(&cvPixelBufferGetBytesPerRowFn, libCV, "CVPixelBufferGetBytesPerRow")
		purego.RegisterLibFunc(&cvPixelBufferLockBaseAddrFn, libCV, "CVPixelBufferLockBaseAddress")
		purego.RegisterLibFunc(&cvPixelBufferUnlockBaseAddrFn, libCV, "CVPixelBufferUnlockBaseAddress")
		purego.RegisterLibFunc(&cvPixelBufferGetBaseAddrFn, libCV, "CVPixelBufferGetBaseAddress")

		// Metal
		purego.RegisterLibFunc(&mtlCreateSystemDefaultDeviceFn, libMetal, "MTLCreateSystemDefaultDevice")

		// ApplicationServices (AXUIElement)
		purego.RegisterLibFunc(&axIsProcessTrustedFn, libAppSvc, "AXIsProcessTrusted")
		purego.RegisterLibFunc(&axUIElementCreateSystemWideFn, libAppSvc, "AXUIElementCreateSystemWide")
		purego.RegisterLibFunc(&axUIElementCreateApplicationFn, libAppSvc, "AXUIElementCreateApplication")
		purego.RegisterLibFunc(&axUIElementGetPidFn, libAppSvc, "AXUIElementGetPid")
		purego.RegisterLibFunc(&axUIElementCopyElementAtPosFn, libAppSvc, "AXUIElementCopyElementAtPosition")
		purego.RegisterLibFunc(&axUIElementCopyAttributeValueFn, libAppSvc, "AXUIElementCopyAttributeValue")
		purego.RegisterLibFunc(&axValueGetTypeFn, libAppSvc, "AXValueGetType")
		purego.RegisterLibFunc(&axValueGetValueFn, libAppSvc, "AXValueGetValue")
	})
	return rtErr
}

// WithAutoreleasePool locks the current goroutine to its OS thread, pushes an
// Objective-C autorelease pool, executes fn, and pops the pool on return.
func WithAutoreleasePool(fn func()) {
	if fn == nil {
		return
	}
	if err := initRuntime(); err != nil {
		fn()
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool, _, _ := purego.SyscallN(poolPushFn)
	defer purego.SyscallN(poolPopFn, pool)
	fn()
}

func sel(name string) objc.SEL {
	selMu.RLock()
	s, ok := selCache[name]
	selMu.RUnlock()
	if ok {
		return s
	}
	s = objc.RegisterName(name)
	selMu.Lock()
	selCache[name] = s
	selMu.Unlock()
	return s
}

func class(name string) objc.ID {
	selMu.RLock()
	c, ok := clsCache[name]
	selMu.RUnlock()
	if ok {
		return c
	}
	c = objc.ID(objc.GetClass(name))
	if c == 0 {
		return 0
	}
	selMu.Lock()
	clsCache[name] = c
	selMu.Unlock()
	return c
}

//go:uintptrescapes
func send(obj objc.ID, selector string, args ...uintptr) objc.ID {
	if obj == 0 {
		return 0
	}
	var a [12]uintptr
	a[0] = uintptr(obj)
	a[1] = uintptr(sel(selector))
	n := copy(a[2:], args)
	r, _, _ := purego.SyscallN(msgSendAddr, a[:n+2]...)
	return objc.ID(r)
}

//go:uintptrescapes
func sendBool(obj objc.ID, selector string, args ...uintptr) bool {
	return byte(send(obj, selector, args...)) != 0
}

//go:uintptrescapes
func sendInt(obj objc.ID, selector string, args ...uintptr) int {
	return int(send(obj, selector, args...))
}

// nsNumberInteger reads a signed 64-bit NSInteger from an NSNumber, avoiding
// 32-bit intValue sign-extension bugs on arm64.
func nsNumberInteger(num objc.ID) int {
	if num == 0 {
		return 0
	}
	return sendInt(num, "integerValue")
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

func retainObj(obj objc.ID) objc.ID {
	if obj == 0 {
		return 0
	}
	return send(obj, "retain")
}

func releaseObj(obj objc.ID) {
	if obj != 0 {
		send(obj, "release")
	}
}

func autoreleaseObj(obj objc.ID) objc.ID {
	if obj == 0 {
		return 0
	}
	return send(obj, "autorelease")
}

func cfRelease(ref uintptr) {
	if ref != 0 && cfReleaseFn != nil {
		cfReleaseFn(ref)
	}
}

func cfRetain(ref uintptr) uintptr {
	if ref != 0 && cfRetainFn != nil {
		return cfRetainFn(ref)
	}
	return 0
}

func nsString(s string) objc.ID {
	cls := class("NSString")
	if cls == 0 {
		return 0
	}
	b := unsafe.StringData(s)
	str := send(send(cls, "alloc"), "initWithBytes:length:encoding:",
		uintptr(unsafe.Pointer(b)), uintptr(len(s)), nsUTF8StringEncoding)
	runtime.KeepAlive(s)
	return autoreleaseObj(str)
}

func goString(str objc.ID) string {
	if str == 0 {
		return ""
	}
	p := send(str, "UTF8String")
	if p == 0 {
		return ""
	}
	n := sendInt(str, "lengthOfBytesUsingEncoding:", nsUTF8StringEncoding)
	if n <= 0 {
		return ""
	}
	return string(unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n))
}

func nsArray(objs ...objc.ID) objc.ID {
	arr := send(class("NSMutableArray"), "arrayWithCapacity:", uintptr(len(objs)))
	for _, o := range objs {
		if o != 0 {
			send(arr, "addObject:", uintptr(o))
		}
	}
	return arr
}

func arrayItems(arr objc.ID) []objc.ID {
	if arr == 0 {
		return nil
	}
	n := sendInt(arr, "count")
	if n <= 0 {
		return nil
	}
	out := make([]objc.ID, n)
	for i := 0; i < n; i++ {
		out[i] = send(arr, "objectAtIndex:", uintptr(i))
	}
	return out
}

func nsError(errObj objc.ID) error {
	if errObj == 0 {
		return nil
	}
	desc := goString(send(errObj, "localizedDescription"))
	if desc == "" {
		return errors.New("unknown macOS error")
	}
	return errors.New(desc)
}

// primaryDisplayHeight returns the logical point height of the primary display,
// used to convert AppKit bottom-left Y-up coordinates to canonical top-left Y-down.
func primaryDisplayHeight() float64 {
	if cgMainDisplayIDFn != nil && cgDisplayBoundsFn != nil {
		bounds := cgDisplayBoundsFn(cgMainDisplayIDFn())
		if bounds.Size.Height > 0 {
			return bounds.Size.Height
		}
	}
	screens := send(class("NSScreen"), "screens")
	if screens != 0 && sendInt(screens, "count") > 0 {
		s0 := send(screens, "objectAtIndex:", 0)
		return msgGetRect(s0, sel("frame")).Size.Height
	}
	return 0
}

// AppKitRectToTopLeft converts an AppKit bottom-left Y-up rectangle into canonical
// top-left Y-down logical coordinates given the primary display's logical height.
func AppKitRectToTopLeft(r CGRect, primaryHeight float64) core.LogicalRect {
	return core.LogicalRect{
		X: r.Origin.X,
		Y: primaryHeight - r.Origin.Y - r.Size.Height,
		W: r.Size.Width,
		H: r.Size.Height,
	}
}

// TopLeftRectToAppKit converts a canonical top-left Y-down logical rectangle into
// AppKit bottom-left Y-up coordinates given the primary display's logical height.
func TopLeftRectToAppKit(r core.LogicalRect, primaryHeight float64) CGRect {
	return CGRect{
		Origin: CGPoint{
			X: r.X,
			Y: primaryHeight - r.Y - r.H,
		},
		Size: CGSize{
			Width:  r.W,
			Height: r.H,
		},
	}
}

// AppKitPointToTopLeft converts an AppKit bottom-left Y-up point to canonical top-left Y-down.
func AppKitPointToTopLeft(p CGPoint, primaryHeight float64) core.LogicalPoint {
	return core.LogicalPoint{
		X: p.X,
		Y: primaryHeight - p.Y,
	}
}

// VisionBoxToTopLeft converts a Vision normalized bottom-left Y-up bounding box
// (x, y_bl, w, h) into PinGo's canonical top-left Y-down core.NormalizedRect.
func VisionBoxToTopLeft(r CGRect) core.NormalizedRect {
	x := clamp01(r.Origin.X)
	w := clamp01(r.Size.Width)
	h := clamp01(r.Size.Height)
	y := clamp01(1.0 - r.Origin.Y - r.Size.Height)
	if x+w > 1.0 {
		w = math.Max(0, 1.0-x)
	}
	if y+h > 1.0 {
		h = math.Max(0, 1.0-y)
	}
	return core.NormalizedRect{
		X: x,
		Y: y,
		W: w,
		H: h,
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
