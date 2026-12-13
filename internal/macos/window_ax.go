//go:build darwin

package macos

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/10166/pingo/internal/core"
)

const (
	// CGWindowListOption
	cgWindowListOptionOnScreenOnly           uint32 = 1 << 0
	cgWindowListOptionExcludeDesktopElements uint32 = 1 << 4

	// AXValueType
	axValueTypeCGPoint int32 = 1
	axValueTypeCGSize  int32 = 2

	// AppKit overlay constants
	nsScreenSaverWindowLevel                   uintptr = 1000
	nsWindowCollectionBehaviorCanJoinAllSpaces uintptr = 1 << 0
	nsWindowCollectionBehaviorStationary       uintptr = 1 << 4
	nsWindowCollectionBehaviorIgnoresCycle     uintptr = 1 << 6
	nsWindowCollectionBehaviorFullScreenAux    uintptr = 1 << 8
	nsWindowStyleMaskNonactivatingPanel        uintptr = 1 << 7
	nsWindowAnimationBehaviorNone              uintptr = 2

	// SMAppServiceStatus
	smAppServiceStatusNotRegistered    = 0
	smAppServiceStatusEnabled          = 1
	smAppServiceStatusRequiresApproval = 2
)

var (
	cgKeysOnce sync.Once
	cgKeyNum   uintptr
	cgKeyPID   uintptr
	cgKeyOwner uintptr
	cgKeyName  uintptr
	cgKeyLayer uintptr
	cgKeyOnscr uintptr
	cgKeyAlpha uintptr
	cgKeyBnds  uintptr

	axSysOnce sync.Once
	axSysWide uintptr
)

func loadCGWindowKeys() {
	cgKeysOnce.Do(func() {
		sym := func(name string) uintptr {
			p, err := purego.Dlsym(libCG, name)
			if err != nil || p == 0 {
				return 0
			}
			return **(**uintptr)(unsafe.Pointer(&p))
		}
		cgKeyNum = sym("kCGWindowNumber")
		cgKeyPID = sym("kCGWindowOwnerPID")
		cgKeyOwner = sym("kCGWindowOwnerName")
		cgKeyName = sym("kCGWindowName")
		cgKeyLayer = sym("kCGWindowLayer")
		cgKeyOnscr = sym("kCGWindowIsOnscreen")
		cgKeyAlpha = sym("kCGWindowAlpha")
		cgKeyBnds = sym("kCGWindowBounds")
	})
}

func getAXSystemWide() uintptr {
	axSysOnce.Do(func() {
		if axUIElementCreateSystemWideFn != nil {
			axSysWide = axUIElementCreateSystemWideFn()
		}
	})
	return axSysWide
}

// WindowAXInspector implements core.WindowInspector using CoreGraphics, ApplicationServices (AX),
// and AppKit NSWorkspace.
type WindowAXInspector struct {
	selfPID int32
}

// NewWindowAXInspector constructs a WindowAXInspector.
func NewWindowAXInspector() (*WindowAXInspector, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	loadCGWindowKeys()
	return &WindowAXInspector{
		selfPID: int32(os.Getpid()),
	}, nil
}

// CheckPermissions checks Screen Recording and Accessibility TCC authorization status.
func (w *WindowAXInspector) CheckPermissions() core.PermissionStatus {
	if err := initRuntime(); err != nil {
		return core.PermissionStatus{}
	}
	var status core.PermissionStatus
	if cgPreflightScreenCaptureAccess != nil {
		status.ScreenRecording = cgPreflightScreenCaptureAccess()
	}
	if axIsProcessTrustedFn != nil {
		status.Accessibility = axIsProcessTrustedFn()
	}
	return status
}

// RequestScreenRecording prompts macOS to register Screen Recording permission if needed.
func (w *WindowAXInspector) RequestScreenRecording() bool {
	if err := initRuntime(); err != nil || cgRequestScreenCaptureAccess == nil {
		return false
	}
	return cgRequestScreenCaptureAccess()
}

// OpenPermissionSettings opens System Settings directly to the Screen Recording or Accessibility pane.
func (w *WindowAXInspector) OpenPermissionSettings(kind string) error {
	if err := initRuntime(); err != nil {
		return err
	}
	var target string
	switch kind {
	case "screen":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"
	case "accessibility":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	default:
		return fmt.Errorf("macos: unknown permission settings kind %q", kind)
	}

	var openErr error
	WithAutoreleasePool(func() {
		u := send(class("NSURL"), "URLWithString:", uintptr(nsString(target)))
		if u == 0 {
			openErr = fmt.Errorf("macos: invalid settings URL %q", target)
			return
		}
		ws := send(class("NSWorkspace"), "sharedWorkspace")
		if !sendBool(ws, "openURL:", uintptr(u)) {
			openErr = fmt.Errorf("macos: failed to open %q", target)
		}
	})
	return openErr
}

// ListVisibleWindows returns visible on-screen windows in front-to-back Z-order,
// excluding desktop elements, invisible windows, tiny helper windows, and PinGo itself.
func (w *WindowAXInspector) ListVisibleWindows() ([]core.WindowInfo, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	loadCGWindowKeys()

	var result []core.WindowInfo
	WithAutoreleasePool(func() {
		opts := cgWindowListOptionOnScreenOnly | cgWindowListOptionExcludeDesktopElements
		arrRef := cgWindowListCopyWindowInfoFn(opts, 0)
		if arrRef == 0 {
			return
		}
		defer cfRelease(arrRef)

		items := arrayItems(objc.ID(arrRef))
		result = make([]core.WindowInfo, 0, len(items))

		keyOr := func(k uintptr, fallback string) uintptr {
			if k != 0 {
				return k
			}
			return uintptr(nsString(fallback))
		}
		kNum := keyOr(cgKeyNum, "kCGWindowNumber")
		kPID := keyOr(cgKeyPID, "kCGWindowOwnerPID")
		kOwner := keyOr(cgKeyOwner, "kCGWindowOwnerName")
		kName := keyOr(cgKeyName, "kCGWindowName")
		kLayer := keyOr(cgKeyLayer, "kCGWindowLayer")
		kOnscr := keyOr(cgKeyOnscr, "kCGWindowIsOnscreen")
		kAlpha := keyOr(cgKeyAlpha, "kCGWindowAlpha")
		kBnds := keyOr(cgKeyBnds, "kCGWindowBounds")

		for _, dict := range items {
			if dict == 0 {
				continue
			}
			pidNum := send(dict, "objectForKey:", kPID)
			if pidNum == 0 {
				continue
			}
			pid := int32(nsNumberInteger(pidNum))
			if pid == w.selfPID {
				continue
			}

			if onscrNum := send(dict, "objectForKey:", kOnscr); onscrNum != 0 {
				if !sendBool(onscrNum, "boolValue") {
					continue
				}
			}
			if alphaNum := send(dict, "objectForKey:", kAlpha); alphaNum != 0 {
				if msgGetFloat64(alphaNum, sel("doubleValue")) <= 0.01 {
					continue
				}
			}

			layer := 0
			if layerNum := send(dict, "objectForKey:", kLayer); layerNum != 0 {
				layer = nsNumberInteger(layerNum)
			}
			if layer < 0 {
				continue
			}

			bndsDict := send(dict, "objectForKey:", kBnds)
			if bndsDict == 0 {
				continue
			}
			var cgRect CGRect
			if !cgRectMakeWithDictRepFn(uintptr(bndsDict), &cgRect) {
				continue
			}
			bounds := core.LogicalRect{
				X: cgRect.Origin.X,
				Y: cgRect.Origin.Y,
				W: cgRect.Size.Width,
				H: cgRect.Size.Height,
			}
			if bounds.W < 4 || bounds.H < 4 {
				continue
			}

			var winID uint32
			if numObj := send(dict, "objectForKey:", kNum); numObj != 0 {
				winID = uint32(send(numObj, "unsignedIntValue"))
			}
			ownerName := goString(send(dict, "objectForKey:", kOwner))
			title := goString(send(dict, "objectForKey:", kName))

			if isIgnoredSnapWindow(ownerName, title, layer, bounds) {
				continue
			}

			result = append(result, core.WindowInfo{
				ID:         winID,
				OwnerPID:   pid,
				OwnerName:  ownerName,
				Title:      title,
				Bounds:     bounds,
				Layer:      layer,
				IsOnScreen: true,
			})
		}
	})
	return result, nil
}

// isIgnoredSnapWindow filters invisible system overlays, full-screen notification/control
// sheets, and degenerate ghost windows from CGWindowListCopyWindowInfo results so hover
// window snapping targets real interactive windows and compact system bars cleanly.
func isIgnoredSnapWindow(ownerName, title string, layer int, bounds core.LogicalRect) bool {
	if bounds.W < 20 || bounds.H < 20 {
		if !(bounds.W >= 80 && bounds.H >= 18) {
			return true
		}
	}

	switch strings.TrimSpace(ownerName) {
	case "通知中心", "Notification Center",
		"控制中心", "Control Center",
		"WindowManager", "Wallpaper", "Spotlight", "聚焦",
		"TextInputMenuAgent", "AutoFill", "OSDUIHelper",
		"loginwindow", "ScreenSaverEngine", "UniversalControl",
		"AirPlayUIAgent", "CoreServicesUIAgent":
		return true
	case "SystemUIServer":
		if bounds.H > 48 {
			return true
		}
	case "Window Server":
		return !(title == "Menubar" && bounds.H <= 48)
	case "Dock", "程序坞":
		if bounds.W >= 400 && bounds.H >= 400 {
			return true
		}
		if bounds.H > 140 && bounds.W > 140 {
			return true
		}
		if strings.HasPrefix(title, "Wallpaper") || strings.Contains(title, "Desktop") {
			return true
		}
	}

	if layer > 3 && bounds.W >= 700 && bounds.H >= 400 {
		return true
	}
	return false
}

// ElementAt inspects Accessibility UI elements under pt (top-left logical coordinates).
// If Accessibility permission is not granted, it gracefully returns an empty slice and nil error.
// If the frontmost system-wide hit is PinGo's own overlay window, it automatically queries
// underlying visible windows directly via AXUIElementCreateApplication.
func (w *WindowAXInspector) ElementAt(pt core.LogicalPoint) ([]core.UIElementInfo, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	if axIsProcessTrustedFn == nil || !axIsProcessTrustedFn() {
		return nil, nil
	}
	sysWide := getAXSystemWide()
	if sysWide == 0 || axUIElementCopyElementAtPosFn == nil {
		return nil, nil
	}

	var fallbackToWindows bool
	var out []core.UIElementInfo
	WithAutoreleasePool(func() {
		var hitElem uintptr
		if rc := axUIElementCopyElementAtPosFn(sysWide, float32(pt.X), float32(pt.Y), &hitElem); rc != 0 || hitElem == 0 {
			fallbackToWindows = true
			return
		}
		if w.elementPID(hitElem) == w.selfPID {
			cfRelease(hitElem)
			fallbackToWindows = true
			return
		}
		defer cfRelease(hitElem)
		out = w.collectAXHierarchy(hitElem, pt, core.LogicalRect{})
	})
	if fallbackToWindows {
		wins, _ := w.ListVisibleWindows()
		return w.ElementAtForWindows(pt, wins)
	}
	return out, nil
}

// ElementAtForWindows inspects Accessibility UI elements of the frontmost target window under pt,
// bypassing PinGo's own full-screen overlay window by querying the target PID directly.
func (w *WindowAXInspector) ElementAtForWindows(pt core.LogicalPoint, windows []core.WindowInfo) ([]core.UIElementInfo, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	if axIsProcessTrustedFn == nil || !axIsProcessTrustedFn() {
		return nil, nil
	}
	if axUIElementCreateApplicationFn == nil || axUIElementCopyElementAtPosFn == nil {
		return nil, nil
	}

	var target *core.WindowInfo
	for i := range windows {
		win := windows[i]
		if !win.IsOnScreen || win.Layer > 3 || win.OwnerPID <= 0 || win.OwnerPID == w.selfPID {
			continue
		}
		if win.Bounds.Contains(pt) {
			target = &win
			break
		}
	}
	if target == nil {
		return nil, nil
	}

	var out []core.UIElementInfo
	WithAutoreleasePool(func() {
		appElem := axUIElementCreateApplicationFn(target.OwnerPID)
		if appElem == 0 {
			return
		}
		defer cfRelease(appElem)

		var hitElem uintptr
		if rc := axUIElementCopyElementAtPosFn(appElem, float32(pt.X), float32(pt.Y), &hitElem); rc != 0 || hitElem == 0 {
			return
		}
		if w.elementPID(hitElem) == w.selfPID {
			cfRelease(hitElem)
			return
		}
		defer cfRelease(hitElem)
		out = w.collectAXHierarchy(hitElem, pt, target.Bounds)
	})
	return out, nil
}

func (w *WindowAXInspector) elementPID(elem uintptr) int32 {
	if elem == 0 || axUIElementGetPidFn == nil {
		return 0
	}
	var pid int32
	if axUIElementGetPidFn(elem, &pid) != 0 {
		return 0
	}
	return pid
}

func (w *WindowAXInspector) collectAXHierarchy(hitElem uintptr, pt core.LogicalPoint, targetWinBounds core.LogicalRect) []core.UIElementInfo {
	var out []core.UIElementInfo
	type seenKey struct {
		role string
		x, y int
		w, h int
	}
	seen := make(map[seenKey]struct{}, 16)
	targetArea := targetWinBounds.W * targetWinBounds.H

	addInfo := func(elem uintptr, depth int) (core.UIElementInfo, bool) {
		if w.elementPID(elem) == w.selfPID {
			return core.UIElementInfo{}, false
		}
		info, ok := readAXElementInfo(elem, depth)
		if !ok || info.Bounds.W < 18 || info.Bounds.H < 18 {
			return core.UIElementInfo{}, false
		}
		switch info.Role {
		case "AXApplication", "AXSystemWide", "AXWindow":
			return info, false
		}
		if targetArea > 0 && (info.Bounds.W*info.Bounds.H) >= targetArea*0.96 {
			return info, false
		}
		key := seenKey{
			role: info.Role,
			x:    int(info.Bounds.X),
			y:    int(info.Bounds.Y),
			w:    int(info.Bounds.W),
			h:    int(info.Bounds.H),
		}
		if _, exists := seen[key]; exists {
			return info, false
		}
		seen[key] = struct{}{}
		out = append(out, info)
		return info, true
	}

	// 1. Bounded recursive traversal down kAXChildrenAttribute from the hit element.
	const maxDepth = 3
	const maxNodes = 48
	visited := 0
	var walkChildren func(elem uintptr, depth int)
	walkChildren = func(elem uintptr, depth int) {
		if visited >= maxNodes {
			return
		}
		visited++
		info, _ := addInfo(elem, depth)
		if depth >= maxDepth {
			return
		}
		// If element has valid bounds and does not contain pt, prune subtree.
		if !info.Bounds.Empty() && !info.Bounds.Contains(pt) && depth > 0 {
			return
		}
		var childrenRef uintptr
		if rc := axUIElementCopyAttributeValueFn(elem, uintptr(nsString("AXChildren")), &childrenRef); rc != 0 || childrenRef == 0 {
			return
		}
		defer cfRelease(childrenRef)
		children := arrayItems(objc.ID(childrenRef))
		for _, child := range children {
			if visited >= maxNodes {
				break
			}
			if child != 0 {
				walkChildren(uintptr(child), depth+1)
			}
		}
	}
	walkChildren(hitElem, 0)

	// 2. Walk up kAXParentAttribute so parent containers (group -> toolbar -> split group)
	// are available for scroll-wheel snap cycling.
	curr := cfRetain(hitElem)
	for upDepth := -1; upDepth >= -6 && curr != 0; upDepth-- {
		var parentRef uintptr
		rc := axUIElementCopyAttributeValueFn(curr, uintptr(nsString("AXParent")), &parentRef)
		cfRelease(curr)
		curr = 0
		if rc != 0 || parentRef == 0 {
			break
		}
		info, added := addInfo(parentRef, upDepth)
		if added && (info.Role == "AXApplication" || info.Role == "AXSystemWide") {
			cfRelease(parentRef)
			break
		}
		curr = parentRef
	}
	if curr != 0 {
		cfRelease(curr)
	}

	// Normalize depths to >= 0 and sort from smallest/deepest to largest enclosing container.
	if len(out) > 1 {
		minDepth := 0
		for _, item := range out {
			if item.Depth < minDepth {
				minDepth = item.Depth
			}
		}
		if minDepth < 0 {
			for i := range out {
				out[i].Depth -= minDepth
			}
		}
		sort.SliceStable(out, func(i, j int) bool {
			ai := out[i].Bounds.W * out[i].Bounds.H
			aj := out[j].Bounds.W * out[j].Bounds.H
			if ai != aj {
				return ai < aj
			}
			return out[i].Depth > out[j].Depth
		})
	} else if len(out) == 1 && out[0].Depth < 0 {
		out[0].Depth = 0
	}
	return out
}

func readAXElementInfo(elem uintptr, depth int) (core.UIElementInfo, bool) {
	if elem == 0 {
		return core.UIElementInfo{}, false
	}
	var posVal, sizeVal uintptr
	if rc := axUIElementCopyAttributeValueFn(elem, uintptr(nsString("AXPosition")), &posVal); rc != 0 || posVal == 0 {
		return core.UIElementInfo{}, false
	}
	defer cfRelease(posVal)

	if rc := axUIElementCopyAttributeValueFn(elem, uintptr(nsString("AXSize")), &sizeVal); rc != 0 || sizeVal == 0 {
		return core.UIElementInfo{}, false
	}
	defer cfRelease(sizeVal)

	var pt CGPoint
	var sz CGSize
	if !axValueGetValueFn(posVal, axValueTypeCGPoint, unsafe.Pointer(&pt)) {
		return core.UIElementInfo{}, false
	}
	if !axValueGetValueFn(sizeVal, axValueTypeCGSize, unsafe.Pointer(&sz)) {
		return core.UIElementInfo{}, false
	}

	var role string
	var roleRef uintptr
	if axUIElementCopyAttributeValueFn(elem, uintptr(nsString("AXRole")), &roleRef) == 0 && roleRef != 0 {
		role = goString(objc.ID(roleRef))
		cfRelease(roleRef)
	}

	var title string
	var titleRef uintptr
	if axUIElementCopyAttributeValueFn(elem, uintptr(nsString("AXTitle")), &titleRef) == 0 && titleRef != 0 {
		title = goString(objc.ID(titleRef))
		cfRelease(titleRef)
	}
	if title == "" {
		var descRef uintptr
		if axUIElementCopyAttributeValueFn(elem, uintptr(nsString("AXDescription")), &descRef) == 0 && descRef != 0 {
			title = goString(objc.ID(descRef))
			cfRelease(descRef)
		}
	}

	return core.UIElementInfo{
		Role:  role,
		Title: title,
		Bounds: core.LogicalRect{
			X: pt.X,
			Y: pt.Y,
			W: sz.Width,
			H: sz.Height,
		},
		Depth: depth,
	}, true
}

// CursorPosition returns the current mouse cursor location in canonical top-left logical coordinates.
func (w *WindowAXInspector) CursorPosition() core.LogicalPoint {
	if err := initRuntime(); err != nil {
		return core.LogicalPoint{}
	}
	if cgEventCreateFn != nil && cgEventGetLocationFn != nil {
		if ev := cgEventCreateFn(0); ev != 0 {
			pt := cgEventGetLocationFn(ev)
			cfRelease(ev)
			return core.LogicalPoint{X: pt.X, Y: pt.Y}
		}
	}
	var out core.LogicalPoint
	WithAutoreleasePool(func() {
		evCls := class("NSEvent")
		if evCls != 0 {
			pt := msgGetPoint(evCls, sel("mouseLocation"))
			out = AppKitPointToTopLeft(pt, primaryDisplayHeight())
		}
	})
	return out
}

// AppKitWindowBridge implements core.WindowLevelBridge for the pre-warmed 1x1 overlay NSWindow.
type AppKitWindowBridge struct{}

// NewAppKitWindowBridge returns a WindowLevelBridge for AppKit NSWindow elevation and shrinking.
func NewAppKitWindowBridge() (*AppKitWindowBridge, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	return &AppKitWindowBridge{}, nil
}

// ElevateToOverlay raises nativeWindow above the macOS menu bar, Dock, and fullscreen Spaces,
// stripping any titled style mask so AppKit never constrains its frame below the menu bar.
func (b *AppKitWindowBridge) ElevateToOverlay(nativeWindow uintptr) error {
	if nativeWindow == 0 {
		return errors.New("macos: nil nativeWindow handle")
	}
	if err := initRuntime(); err != nil {
		return err
	}
	WithAutoreleasePool(func() {
		win := objc.ID(nativeWindow)
		// Keep MyGo's nonactivating NSPanel style when removing the title
		// bar. AppKit needs it to take keyboard focus over another app.
		if uintptr(send(win, "styleMask")) != nsWindowStyleMaskNonactivatingPanel {
			send(win, "setStyleMask:", nsWindowStyleMaskNonactivatingPanel)
		}
		// An in-flight orderOut animation can stall the next window list
		// query for hundreds of milliseconds on rapid capture restarts.
		send(win, "setAnimationBehavior:", nsWindowAnimationBehaviorNone)
		send(win, "setLevel:", nsScreenSaverWindowLevel)
		send(win, "setCollectionBehavior:", nsWindowCollectionBehaviorCanJoinAllSpaces|nsWindowCollectionBehaviorFullScreenAux|nsWindowCollectionBehaviorStationary|nsWindowCollectionBehaviorIgnoresCycle)
		send(win, "setHidesOnDeactivate:", boolArg(false))
		send(win, "setOpaque:", boolArg(false))
		send(win, "setHasShadow:", boolArg(false))
		send(win, "setIgnoresMouseEvents:", boolArg(false))
		send(win, "setAcceptsMouseMovedEvents:", boolArg(true))
		if clearCol := send(class("NSColor"), "clearColor"); clearCol != 0 {
			send(win, "setBackgroundColor:", uintptr(clearCol))
		}
	})
	return nil
}

// SetOverlayFrame positions and resizes nativeWindow directly in canonical top-left
// logical coordinates without AppKit menu-bar/Dock clamping.
func (b *AppKitWindowBridge) SetOverlayFrame(nativeWindow uintptr, rect core.LogicalRect) error {
	if nativeWindow == 0 {
		return errors.New("macos: nil nativeWindow handle")
	}
	if err := initRuntime(); err != nil {
		return err
	}
	WithAutoreleasePool(func() {
		win := objc.ID(nativeWindow)
		macRect := TopLeftRectToAppKit(rect, primaryDisplayHeight())
		msgSetRectBool(win, sel("setFrame:display:"), macRect, true)
	})
	return nil
}

// OrderOutAndShrink hides nativeWindow and shrinks its backing frame to 1x1 to release full-screen drawables.
func (b *AppKitWindowBridge) OrderOutAndShrink(nativeWindow uintptr) error {
	if nativeWindow == 0 {
		return errors.New("macos: nil nativeWindow handle")
	}
	if err := initRuntime(); err != nil {
		return err
	}
	WithAutoreleasePool(func() {
		win := objc.ID(nativeWindow)
		send(win, "orderOut:", 0)
		msgSetRectBool(win, sel("setFrame:display:"), CGRect{
			Origin: CGPoint{X: 0, Y: 0},
			Size:   CGSize{Width: 1, Height: 1},
		}, false)
	})
	return nil
}

// SMAppServiceLoginItem implements core.LoginItemManager using macOS 13+ SMAppService.mainAppService.
type SMAppServiceLoginItem struct{}

// NewSMAppServiceLoginItem constructs a LoginItemManager backed by SMAppService.
func NewSMAppServiceLoginItem() (*SMAppServiceLoginItem, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	return &SMAppServiceLoginItem{}, nil
}

// IsEnabled reports whether SMAppService.mainAppService status is SMAppServiceStatusEnabled (1).
func (l *SMAppServiceLoginItem) IsEnabled() (bool, error) {
	if err := initRuntime(); err != nil {
		return false, err
	}
	var enabled bool
	var err error
	WithAutoreleasePool(func() {
		cls := class("SMAppService")
		if cls == 0 {
			err = errors.New("macos: SMAppService class unavailable")
			return
		}
		svc := send(cls, "mainAppService")
		if svc == 0 {
			err = errors.New("macos: SMAppService.mainAppService returned nil")
			return
		}
		enabled = sendInt(svc, "status") == smAppServiceStatusEnabled
	})
	return enabled, err
}

// SetEnabled registers or unregisters the main application bundle as a macOS login item.
func (l *SMAppServiceLoginItem) SetEnabled(enabled bool) error {
	if err := initRuntime(); err != nil {
		return err
	}
	var opErr error
	WithAutoreleasePool(func() {
		cls := class("SMAppService")
		if cls == 0 {
			opErr = errors.New("macos: SMAppService class unavailable")
			return
		}
		svc := send(cls, "mainAppService")
		if svc == 0 {
			opErr = errors.New("macos: SMAppService.mainAppService returned nil")
			return
		}
		if !enabled && sendInt(svc, "status") == smAppServiceStatusNotRegistered {
			return
		}
		selector := "unregisterAndReturnError:"
		if enabled {
			selector = "registerAndReturnError:"
		}
		var nsErr objc.ID
		if !sendBool(svc, selector, uintptr(unsafe.Pointer(&nsErr))) {
			opErr = nsError(nsErr)
			if opErr == nil {
				opErr = fmt.Errorf("macos: SMAppService %s failed", selector)
			}
			return
		}
		if enabled && sendInt(svc, "status") == smAppServiceStatusRequiresApproval {
			opErr = errors.New("macos: login item requires user approval in System Settings > General > Login Items")
		}
	})
	return opErr
}
