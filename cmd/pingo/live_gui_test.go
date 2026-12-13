//go:build darwin

package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/core"
	"github.com/10166/pingo/internal/macos"
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var (
	liveAppHook func()
)

func TestMain(m *testing.M) {
	if workerMain != nil {
		main()
		return
	}
	runtime.LockOSThread()
	if os.Getenv("PINGO_MACOS_LIVE") == "1" {
		configurePlatformApp()
		mygo.App.OnQuitCanceled(func() {
			fmt.Fprintln(os.Stderr, "PinGo live test: a window canceled application quit")
			os.Exit(1)
		})
		codeCh := make(chan int, 1)
		mygo.App.WhenReady(func() {
			go func() {
				code := m.Run()
				mygo.RunOnMain(func() {
					mygo.App.Quit()
				})
				codeCh <- code
			}()
		})
		if err := mygo.App.Run(); err != nil {
			panic(err)
		}
		os.Exit(<-codeCh)
	}
	os.Exit(m.Run())
}

func TestLiveQuitWithHiddenWindows(t *testing.T) {
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("requires a live macOS desktop")
	}
	ctrl := NewAppController(nil, nil, nil, nil)
	mygo.RunOnMain(func() {
		existing := make(map[*mygo.Window]bool)
		for _, w := range mygo.Windows() {
			existing[w] = true
		}
		ctrl.prefsWin.Open()
		ctrl.historyWin.Open()
		hidden := 0
		for _, w := range mygo.Windows() {
			if existing[w] {
				continue
			}
			title := w.Title()
			w.Close()
			if w.IsDestroyed() || w.IsVisible() {
				t.Errorf("ordinary close should only hide %q", title)
			}
			hidden++
		}
		if hidden != 2 {
			t.Errorf("expected two reusable windows, got %d", hidden)
		}
		// Leave both hidden for TestMain's real App.Quit call.
	})
}

// Reopen before AppKit's default hide animation would finish. Check the
// window policy directly so a slow machine doesn't fail a timing threshold.
func TestLiveRapidCaptureRestart(t *testing.T) {
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("requires a live macOS desktop")
	}
	plat, err := macos.NewPlatform()
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewAppController(plat, nil, nil, nil)
	defer mygo.RunOnMain(ctrl.Shutdown)
	if !plat.Inspector.CheckPermissions().ScreenRecording {
		t.Skip("requires screen recording permission")
	}
	if err := plat.Capturer.Warmup(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := range 6 {
		// Exercise both rapid reuse and a new renderer after going idle.
		if i == 3 {
			deadline := time.Now().Add(3 * time.Second)
			for {
				var released bool
				mygo.RunOnMain(func() { released = ctrl.overlayCtrl.NativeHandle() == 0 })
				if released {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("idle overlay still owns a native window")
				}
				time.Sleep(25 * time.Millisecond)
			}
		}
		var ready <-chan struct{}
		start := time.Now()
		mygo.RunOnMain(func() {
			ctrl.BeginCapture(intentStandard)
			ctrl.mu.Lock()
			ready = ctrl.captureReady
			ctrl.mu.Unlock()
		})
		select {
		case <-ready:
		case <-time.After(4 * time.Second):
			t.Fatalf("capture %d timed out", i)
		}
		elapsed := time.Since(start)
		mygo.RunOnMain(func() {
			if !ctrl.overlayCtrl.IsActive() || ctrl.overlayCtrl.State().Backdrop == nil {
				t.Errorf("capture %d missing backdrop", i)
			}
			win := objc.ID(ctrl.overlayCtrl.NativeHandle())
			const animationNone = 2
			if got := objc.Send[int](win, objc.RegisterName("animationBehavior")); got != animationNone {
				t.Errorf("capture %d overlay animationBehavior = %d, want none", i, got)
			}
			// A hotkey opens the panel while another app is active. It must
			// take keyboard input before the first click, on every reuse.
			const nonactivatingPanel = 1 << 7
			if objc.Send[uint](win, objc.RegisterName("styleMask"))&nonactivatingPanel == 0 ||
				!objc.Send[bool](win, objc.RegisterName("isKeyWindow")) {
				t.Errorf("capture %d overlay lost keyboard focus or panel style", i)
			}
			sendNSWindowKeyDown(uintptr(win), 0, 53, "\x1b")
			if ctrl.overlayCtrl.IsActive() || ctrl.state.State() != app.StateIdle || ctrl.state.ActiveFrameCount() != 0 {
				t.Errorf("capture %d Esc did not dismiss the overlay and release its frames", i)
			}
		})
		t.Logf("capture %d ready in %v, dismissed in %v", i, elapsed, time.Since(start)-elapsed)
		time.Sleep(90 * time.Millisecond)
	}
}

func TestLiveScrollEscapeLifetime(t *testing.T) {
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("requires a live macOS desktop")
	}
	ctrl := NewAppController(nil, nil, nil, nil)
	defer mygo.RunOnMain(ctrl.Shutdown)
	mygo.RunOnMain(func() {
		ctrl.activeDisplay = core.DisplayInfo{Bounds: core.LogicalRect{W: 900, H: 600}, Scale: 1}
		ctrl.handleStartScroll(core.LogicalRect{X: 100, Y: 100, W: 300, H: 200})
		if !mygo.GlobalShortcut.IsRegistered("Escape") {
			t.Error("scroll capture needs Escape while the target app has focus")
		}
		ctrl.cancelScrollCapture()
		if mygo.GlobalShortcut.IsRegistered("Escape") {
			t.Error("Escape remained registered after scroll capture")
		}
	})
}

func TestLiveDesktopOverlayToolbarAndPin(t *testing.T) {
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("set PINGO_MACOS_LIVE=1 to run live macOS desktop GUI verification")
	}

	plat, err := macos.NewPlatform()
	if err != nil {
		t.Fatalf("NewPlatform failed: %v", err)
	}
	perms := plat.Inspector.CheckPermissions()
	if !perms.ScreenRecording {
		t.Skip("Screen Recording TCC permission not granted to test runner")
	}

	tmpDir := t.TempDir()
	cfgStore := app.NewConfigStore(filepath.Join(tmpDir, "config.json"))
	histStore, err := app.NewDiskHistoryStore(filepath.Join(tmpDir, "history"), 10)
	if err != nil {
		t.Fatalf("NewDiskHistoryStore failed: %v", err)
	}

	outDir := os.Getenv("PINGO_LIVE_OUT_DIR")
	if outDir == "" {
		outDir = tmpDir
	}

	ctrl := NewAppController(plat, cfgStore, histStore, mygoClipboard{})
	defer mygo.RunOnMain(func() { ctrl.Shutdown() })

	mygo.RunOnMain(func() {
		ctrl.Start()
	})
	time.Sleep(450 * time.Millisecond)

	// 1. Trigger BeginCapture (Stage 1 immediate overlay + Stage 2 SCK frame).
	mygo.RunOnMain(func() {
		ctrl.BeginCapture(intentStandard)
	})

	var frame *core.CapturedFrame
	var disp core.DisplayInfo
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ctrl.mu.Lock()
		frame = ctrl.activeFrame
		disp = ctrl.activeDisplay
		ctrl.mu.Unlock()
		if frame != nil && len(frame.Pixels) > 0 && ctrl.overlayCtrl.State().Backdrop != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if frame == nil || len(frame.Pixels) == 0 {
		t.Fatalf("activeFrame did not materialize pixels")
	}

	// Verify captured pixels are NOT black across top Menu Bar, center desktop, and bottom Dock.
	if err := verifyNonBlackBands(frame); err != nil {
		t.Fatal(err)
	}

	// 2. Verify live overlay window covers Menu Bar (Y=0) and Dock (H=display.Bounds.H).
	var ovBounds mygo.Rectangle
	var tbRect core.LogicalRect
	mygo.RunOnMain(func() {
		st := ctrl.overlayCtrl.State()
		st.Selection = core.LogicalRect{
			X: 140,
			Y: 0,
			W: min(860.0, disp.Bounds.W-200),
			H: min(520.0, disp.Bounds.H-40),
		}
		st.HasSelection = true
		st.DragMode = ""
		st.Touch() // the view follows the signals Touch bumps
		ctrl.overlayCtrl.ShowOverlayToast("")
		ovBounds = ctrl.overlayCtrl.WindowBounds()
	})
	if ovBounds.Y != int(disp.Bounds.Y) || ovBounds.Width < int(disp.Bounds.W)-2 || ovBounds.Height < int(disp.Bounds.H)-2 {
		t.Fatalf("overlay window clamped: got %+v, want full display %+v", ovBounds, disp.Bounds)
	}
	time.Sleep(450 * time.Millisecond)

	mygo.RunOnMain(func() {
		tbRect = ctrl.overlayCtrl.State().ToolbarRect
	})
	if tbRect.Empty() || tbRect.W < 680 {
		t.Fatalf("expected wide unclipped ToolbarRect, got %+v", tbRect)
	}

	ovShot := filepath.Join(outDir, "live_overlay.png")
	_ = exec.Command("/usr/sbin/screencapture", "-x", ovShot).Run()

	// 3. Click the real "复制" button by sending genuine NSEvent mouseDown/mouseUp to the live NSWindow!
	copyX := tbRect.Right() - 28
	copyY := tbRect.Y + tbRect.H/2
	mygo.RunOnMain(func() {
		sendNSWindowLeftClick(ctrl.overlayCtrl.NativeHandle(), disp.Bounds.H, copyX, copyY)
	})
	time.Sleep(350 * time.Millisecond)
	if ctrl.overlayCtrl.IsActive() {
		t.Fatalf("expected clicking real '复制' button at (%.1f, %.1f) to dismiss overlay (tbRect=%+v)", copyX, copyY, tbRect)
	}
	clipImg, copyErr := mygoClipboard{}.ReadImage()
	if copyErr != nil || clipImg == nil {
		t.Fatalf("clipboard image missing after real Copy button click: %v", copyErr)
	}
	if clipImg.Bounds().Dx() < int(860) || clipImg.Bounds().Dy() < int(520) {
		t.Fatalf("clipboard image dimensions unexpected: %v", clipImg.Bounds())
	}
	if !hasNonBlackPixels(clipImg) {
		t.Fatalf("clipboard image is unexpectedly all black")
	}

	// 4. Start a second capture spanning top Menu Bar and click the real "贴图" button!
	mygo.RunOnMain(func() {
		ctrl.BeginCapture(intentStandard)
	})
	deadline2 := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline2) {
		ctrl.mu.Lock()
		f2 := ctrl.activeFrame
		ctrl.mu.Unlock()
		if f2 != nil && len(f2.Pixels) > 0 && ctrl.overlayCtrl.State().Backdrop != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	pinSel := core.LogicalRect{X: 200, Y: 0, W: 480, H: 280}
	mygo.RunOnMain(func() {
		st := ctrl.overlayCtrl.State()
		st.Selection = pinSel
		st.HasSelection = true
		st.DragMode = ""
		st.Touch() // the view follows the signals Touch bumps
		ctrl.overlayCtrl.ShowOverlayToast("")
	})
	time.Sleep(350 * time.Millisecond)
	mygo.RunOnMain(func() {
		tbRect = ctrl.overlayCtrl.State().ToolbarRect
	})
	// "贴图" is 3rd action pill from the right ("贴图", "保存", "✕", "复制"): ~130px from right edge of toolbar.
	pinX := tbRect.Right() - 130
	pinY := tbRect.Y + tbRect.H/2
	mygo.RunOnMain(func() {
		sendNSWindowLeftClick(ctrl.overlayCtrl.NativeHandle(), disp.Bounds.H, pinX, pinY)
	})
	time.Sleep(450 * time.Millisecond)

	if ctrl.pinMgr.Count() != 1 {
		t.Fatalf("expected PinManager count=1 after clicking real '贴图' button at (%.1f, %.1f), got %d (tbRect=%+v)", pinX, pinY, ctrl.pinMgr.Count(), tbRect)
	}
	pinShot := filepath.Join(outDir, "live_pin.png")
	_ = exec.Command("/usr/sbin/screencapture", "-x", pinShot).Run()
	mygo.RunOnMain(func() {
		ctrl.pinMgr.CloseAll()
	})
	time.Sleep(150 * time.Millisecond)

	// 5. Verify live Window Snapping filters out Notification Center / system overlays and renders bright cutout.
	wins, winErr := plat.Inspector.ListVisibleWindows()
	if winErr != nil {
		t.Fatalf("ListVisibleWindows failed: %v", winErr)
	}
	for _, w := range wins {
		if w.OwnerName == "通知中心" || w.OwnerName == "Notification Center" || w.OwnerName == "控制中心" || w.OwnerName == "Control Center" {
			t.Fatalf("ListVisibleWindows leaked ignored system overlay: %+v", w)
		}
	}
	var snapTargetWin *core.WindowInfo
	for i := range wins {
		w := wins[i]
		if w.Layer == 0 && w.Bounds.W >= 180 && w.Bounds.H >= 120 {
			snapTargetWin = &w
			break
		}
	}
	mygo.RunOnMain(func() {
		ctrl.BeginCapture(intentStandard)
	})
	deadline3 := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline3) {
		ctrl.mu.Lock()
		f3 := ctrl.activeFrame
		ctrl.mu.Unlock()
		if f3 != nil && len(f3.Pixels) > 0 && ctrl.overlayCtrl.State().Backdrop != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if snapTargetWin != nil {
		hoverPt := core.LogicalPoint{
			X: max(10.0, min(disp.Bounds.W-10, snapTargetWin.Bounds.X-disp.Bounds.X+snapTargetWin.Bounds.W/2)),
			Y: max(40.0, min(disp.Bounds.H-10, snapTargetWin.Bounds.Y-disp.Bounds.Y+snapTargetWin.Bounds.H/2)),
		}
		mygo.RunOnMain(func() {
			sendNSWindowMouseMoved(ctrl.overlayCtrl.NativeHandle(), disp.Bounds.H, hoverPt.X, hoverPt.Y)
		})
		time.Sleep(350 * time.Millisecond)
		mygo.RunOnMain(func() {
			cand, ok := ctrl.overlayCtrl.State().ActiveSnap()
			if !ok {
				t.Errorf("expected ActiveSnap when hovering real window %q", snapTargetWin.OwnerName)
			} else if containsPinGo(cand.Label) {
				t.Errorf("snap candidate leaked PinGo's own overlay: %+v", cand)
			} else {
				t.Logf("live hovered snap candidate: %q bounds=%+v", cand.Label, cand.Bounds)
			}
		})
	}
	snapShot := filepath.Join(outDir, "live_snap.png")
	_ = exec.Command("/usr/sbin/screencapture", "-x", snapShot).Run()

	// Move cursor to top Menubar strip (y=14) and verify snap dynamically switches away from main window onto Menubar!
	mygo.RunOnMain(func() {
		sendNSWindowMouseMoved(ctrl.overlayCtrl.NativeHandle(), disp.Bounds.H, min(300.0, disp.Bounds.W/2), 14)
	})
	time.Sleep(250 * time.Millisecond)
	mygo.RunOnMain(func() {
		cand, ok := ctrl.overlayCtrl.State().ActiveSnap()
		if !ok || !containsText(cand.Label, "Menubar") {
			t.Errorf("expected live hover at y=14 to switch immediately to Menubar, got ok=%v cand=%+v", ok, cand)
		} else {
			t.Logf("live menubar snap candidate: %q bounds=%+v", cand.Label, cand.Bounds)
		}
	})
	snapMenubarShot := filepath.Join(outDir, "live_snap_menubar.png")
	_ = exec.Command("/usr/sbin/screencapture", "-x", snapMenubarShot).Run()

	// 6. Verify non-blocking live OCR button click on real screen text!
	ocrSel := core.LogicalRect{X: 100, Y: 60, W: min(1100.0, disp.Bounds.W-160), H: min(720.0, disp.Bounds.H-140)}
	mygo.RunOnMain(func() {
		st := ctrl.overlayCtrl.State()
		st.Selection = ocrSel
		st.HasSelection = true
		st.DragMode = ""
		st.Touch() // the view follows the signals Touch bumps
		ctrl.overlayCtrl.ShowOverlayToast("")
	})
	time.Sleep(300 * time.Millisecond)
	mygo.RunOnMain(func() {
		tbRect = ctrl.overlayCtrl.State().ToolbarRect
	})
	ocrBtnX := tbRect.X + 465
	ocrBtnY := tbRect.Y + tbRect.H/2
	t.Logf("live OCR click target: tbRect=%+v click=(%.1f, %.1f)", tbRect, ocrBtnX, ocrBtnY)
	var clickElapsed time.Duration
	mygo.RunOnMain(func() {
		t0 := time.Now()
		sendNSWindowLeftClick(ctrl.overlayCtrl.NativeHandle(), disp.Bounds.H, ocrBtnX, ocrBtnY)
		clickElapsed = time.Since(t0)
	})
	t.Logf("live OCR button click main-thread duration: %v", clickElapsed)
	if clickElapsed > 100*time.Millisecond {
		t.Fatalf("OCR click blocked the main UI thread for %v (want < 100ms)", clickElapsed)
	}
	tOCRStart := time.Now()
	ocrDeadline := time.Now().Add(50 * time.Second)
	var gotOCRText string
	var gotOCRPanel bool
	for time.Now().Before(ocrDeadline) {
		mygo.RunOnMain(func() {
			st := ctrl.overlayCtrl.State()
			if st.OCRResult != nil && !st.OCRLoading {
				gotOCRText = st.OCRSelected.Peek()
				gotOCRPanel = !st.OCRPanelRect.Empty()
			}
		})
		if gotOCRPanel {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	tOCRWait := time.Since(tOCRStart)
	if !gotOCRPanel {
		ocrShot := filepath.Join(outDir, "live_ocr.png")
		_ = exec.Command("/usr/sbin/screencapture", "-x", ocrShot).Run()
		mygo.RunOnMain(func() {
			st := ctrl.overlayCtrl.State()
			t.Logf("OCR state at timeout: loading=%v hasResult=%v panelRect=%+v seq=%d toast=%q toolbar=%+v selectedLen=%d",
				st.OCRLoading, st.OCRResult != nil, st.OCRPanelRect, st.OCRSeq, st.StatusToast, st.ToolbarRect, len(st.OCRSelected.Peek()))
		})
		t.Fatalf("live async OCR did not complete and show result panel within 50s")
	}
	if len([]rune(gotOCRText)) <= 10 {
		t.Fatalf("expected substantial recognized text (>10 runes), got %d (%q)", len([]rune(gotOCRText)), gotOCRText)
	}
	t.Logf("live OCR completed in %v and recognized %d chars cleanly", tOCRWait, len([]rune(gotOCRText)))
	time.Sleep(250 * time.Millisecond)
	ocrShot := filepath.Join(outDir, "live_ocr.png")
	_ = exec.Command("/usr/sbin/screencapture", "-x", ocrShot).Run()

	// Pin directly with the OCR panel open. Escape would cancel the capture.
	mygo.RunOnMain(func() {
		sendNSWindowKeyDown(ctrl.overlayCtrl.NativeHandle(), 1<<18, 19, "2") // Control+2 pins selection
	})
	time.Sleep(450 * time.Millisecond)
	if ctrl.pinMgr.Count() != 1 {
		t.Fatalf("expected Control+2 live shortcut to pin selection (pin count=%d)", ctrl.pinMgr.Count())
	}
	pinCtrl2Shot := filepath.Join(outDir, "live_pin_ctrl2.png")
	_ = exec.Command("/usr/sbin/screencapture", "-x", pinCtrl2Shot).Run()

	// Also verify Tray menu was constructed cleanly with redesigned icons/accelerators.
	if ctrl.tray == nil {
		t.Fatal("expected non-nil ctrl.tray")
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, clipImg); err != nil {
		t.Fatal(err)
	}
}

func sendNSWindowLeftClick(nsWin uintptr, winH, x, y float64) {
	if nsWin == 0 {
		return
	}
	libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY)
	if err != nil {
		return
	}
	sendAddr, err := purego.Dlsym(libObjC, "objc_msgSend")
	if err != nil {
		return
	}
	type nsPt struct{ X, Y float64 }
	var msgMouse func(cls objc.ID, s objc.SEL, typ uint, loc nsPt, mods uint, ts float64, winNum int, ctx uintptr, evNum int, clicks int, press float32) uintptr
	purego.RegisterFunc(&msgMouse, sendAddr)
	var msgInt func(obj objc.ID, s objc.SEL) int
	purego.RegisterFunc(&msgInt, sendAddr)
	var msgSendEvent func(obj objc.ID, s objc.SEL, ev uintptr)
	purego.RegisterFunc(&msgSendEvent, sendAddr)

	win := objc.ID(nsWin)
	winNum := msgInt(win, objc.RegisterName("windowNumber"))
	nsEvCls := objc.ID(objc.GetClass("NSEvent"))
	loc := nsPt{X: x, Y: winH - y}
	selMake := objc.RegisterName("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:")
	selSend := objc.RegisterName("sendEvent:")

	// Move, Down, Up (AppKit NSEventType: MouseMoved=5, LeftMouseDown=1, LeftMouseUp=2)
	if mv := msgMouse(nsEvCls, selMake, 5, loc, 0, 0, winNum, 0, 0, 0, 0); mv != 0 {
		msgSendEvent(win, selSend, mv)
	}
	if dn := msgMouse(nsEvCls, selMake, 1, loc, 0, 0, winNum, 0, 0, 1, 1); dn != 0 {
		msgSendEvent(win, selSend, dn)
	}
	if up := msgMouse(nsEvCls, selMake, 2, loc, 0, 0, winNum, 0, 0, 1, 0); up != 0 {
		msgSendEvent(win, selSend, up)
	}
}

func sendNSWindowMouseMoved(nsWin uintptr, winH, x, y float64) {
	if nsWin == 0 {
		return
	}
	libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY)
	if err != nil {
		return
	}
	sendAddr, err := purego.Dlsym(libObjC, "objc_msgSend")
	if err != nil {
		return
	}
	type nsPt struct{ X, Y float64 }
	var msgMouse func(cls objc.ID, s objc.SEL, typ uint, loc nsPt, mods uint, ts float64, winNum int, ctx uintptr, evNum int, clicks int, press float32) uintptr
	purego.RegisterFunc(&msgMouse, sendAddr)
	var msgInt func(obj objc.ID, s objc.SEL) int
	purego.RegisterFunc(&msgInt, sendAddr)
	var msgSendEvent func(obj objc.ID, s objc.SEL, ev uintptr)
	purego.RegisterFunc(&msgSendEvent, sendAddr)

	win := objc.ID(nsWin)
	winNum := msgInt(win, objc.RegisterName("windowNumber"))
	nsEvCls := objc.ID(objc.GetClass("NSEvent"))
	loc := nsPt{X: x, Y: winH - y}
	selMake := objc.RegisterName("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:")
	selSend := objc.RegisterName("sendEvent:")
	if mv := msgMouse(nsEvCls, selMake, 5, loc, 0, 0, winNum, 0, 0, 0, 0); mv != 0 {
		msgSendEvent(win, selSend, mv)
	}
}

func sendNSWindowKeyDown(nsWin uintptr, mods uint, keyCode uint16, chars string) {
	if nsWin == 0 {
		return
	}
	libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_LAZY)
	if err != nil {
		return
	}
	sendAddr, err := purego.Dlsym(libObjC, "objc_msgSend")
	if err != nil {
		return
	}
	type nsPt struct{ X, Y float64 }
	var msgKey func(cls objc.ID, s objc.SEL, typ uint, loc nsPt, mods uint, ts float64, winNum int, ctx uintptr, ch, chNoMod objc.ID, rep bool, kc uint16) uintptr
	purego.RegisterFunc(&msgKey, sendAddr)
	var msgInt func(obj objc.ID, s objc.SEL) int
	purego.RegisterFunc(&msgInt, sendAddr)
	var msgStr func(cls objc.ID, s objc.SEL, b *byte) objc.ID
	purego.RegisterFunc(&msgStr, sendAddr)
	var msgSendEvent func(obj objc.ID, s objc.SEL, ev uintptr)
	purego.RegisterFunc(&msgSendEvent, sendAddr)

	makeNSStr := func(s string) objc.ID {
		b := append([]byte(s), 0)
		return msgStr(objc.ID(objc.GetClass("NSString")), objc.RegisterName("stringWithUTF8String:"), &b[0])
	}

	win := objc.ID(nsWin)
	winNum := msgInt(win, objc.RegisterName("windowNumber"))
	nsEvCls := objc.ID(objc.GetClass("NSEvent"))
	nsChars := makeNSStr(chars)
	selMake := objc.RegisterName("keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:")
	selSend := objc.RegisterName("sendEvent:")
	// NSEventTypeKeyDown = 10
	if ev := msgKey(nsEvCls, selMake, 10, nsPt{}, mods, 0, winNum, 0, nsChars, nsChars, false, keyCode); ev != 0 {
		msgSendEvent(win, selSend, ev)
	}
}

func containsText(s, sub string) bool {
	return strings.Contains(s, sub)
}

func containsPinGo(s string) bool {
	return strings.Contains(s, "PinGo") || strings.Contains(s, "pingo.test")
}

func verifyNonBlackBands(frame *core.CapturedFrame) error {
	bpr := frame.BytesPerRow
	if bpr < frame.Width*4 {
		bpr = frame.Width * 4
	}
	bands := []struct {
		name string
		y    int
	}{
		{"top-menubar", min(10, frame.Height-1)},
		{"center-desktop", frame.Height / 2},
		{"bottom-dock", max(0, frame.Height-24)},
	}
	for _, band := range bands {
		nonBlack := 0
		row := band.y * bpr
		for x := 0; x < frame.Width; x += 8 {
			off := row + x*4
			if off+3 >= len(frame.Pixels) {
				break
			}
			if frame.Pixels[off] > 4 || frame.Pixels[off+1] > 4 || frame.Pixels[off+2] > 4 {
				nonBlack++
			}
		}
		if nonBlack < 4 {
			return fmt.Errorf("band %s (y=%d) is black/blank (nonBlack=%d)", band.name, band.y, nonBlack)
		}
	}
	return nil
}

func hasNonBlackPixels(img *image.NRGBA) bool {
	b := img.Bounds()
	nonBlack := 0
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			c := img.NRGBAAt(x, y)
			if c.R > 4 || c.G > 4 || c.B > 4 {
				nonBlack++
				if nonBlack >= 8 {
					return true
				}
			}
		}
	}
	return false
}

func TestLivePermissionWelcome(t *testing.T) {
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("requires a live macOS desktop")
	}
	ctrl := NewAppController(nil, nil, nil, nil)
	var win *mygo.Window
	mygo.RunOnMain(func() {
		ctrl.showStartupPermissions() // The stub denies both without touching system settings.
		for _, w := range mygo.Windows() {
			if w.Title() == "PinGo 偏好设置" && w.IsVisible() {
				win = w
			}
		}
	})
	if win == nil {
		t.Fatal("no onboarding window")
	}
	if out := os.Getenv("PINGO_LIVE_OUT_DIR"); out != "" {
		data, err := win.CapturePage()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "welcome.png"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	mygo.RunOnMain(func() {
		defer win.Destroy()
		ctrl.prefsWin.HidePermissionGuide()
		if win.IsVisible() {
			t.Error("welcome should close")
		}
		ctrl.prefsWin.Open()
		if ctrl.prefsWin.State().ActiveTab != "general" {
			t.Error("regular preferences should show the sidebar")
		}
		ctrl.BeginCapture(intentStandard)
		if ctrl.prefsWin.State().ActiveTab != "guide" || ctrl.overlayCtrl.IsActive() {
			t.Error("missing screen access should return to the guide without capturing")
		}
	})
}

func TestLiveVisionWorker(t *testing.T) {
	if os.Getenv("PINGO_MACOS_LIVE") != "1" {
		t.Skip("requires macOS Vision")
	}
	p, err := newPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 50, DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	img := image.NewNRGBA(image.Rect(0, 0, 640, 120))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.Black, Face: face, Dot: fixed.P(30, 75)}
	d.DrawString("Screenshot 2026")
	// Run the helper first. A direct request here would warm the OS cache
	// and mask contention with the startup helper.
	var first string
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		res, err := p.OCR.Recognize(ctx, img)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = res.FullText
		}
		if res.FullText != first || !strings.Contains(res.FullText, "2026") || len(res.Blocks) == 0 {
			t.Fatalf("unexpected recognition: %+v", res)
		}
		t.Logf("worker returned %q in %v", res.FullText, res.Elapsed)
	}
	// The OS can vary its spelling between model releases.
	direct, err := macos.NewVisionOCR()
	if err != nil {
		t.Fatal(err)
	}
	want, err := direct.Recognize(context.Background(), img)
	if err != nil || want.FullText != first {
		t.Fatalf("direct Vision result differs from worker: %+v, %v", want, err)
	}
}
