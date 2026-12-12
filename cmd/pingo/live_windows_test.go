//go:build windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/10166/pingo/internal/app"
	"github.com/10166/pingo/internal/core"
	"github.com/egoist/mygo"
)

func TestMain(m *testing.M) {
	runtime.LockOSThread()
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		os.Exit(m.Run())
	}
	mygo.App.OnWindowAllClosed(func() {})
	done := make(chan int, 1)
	mygo.App.WhenReady(func() {
		go func() {
			done <- m.Run()
			mygo.RunOnMain(func() {
				for _, w := range mygo.Windows() {
					w.Destroy()
				}
				mygo.App.Quit()
			})
		}()
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(<-done)
}

// Exercise the controller without registering shortcuts or touching user state.
func TestLiveWindowsCaptureToHistory(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows desktop")
	}
	p, err := newPlatform()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Capturer.Close()
	dir := t.TempDir()
	history, err := app.NewDiskHistoryStore(filepath.Join(dir, "history"), 5)
	if err != nil {
		t.Fatal(err)
	}
	var c *AppController
	var ready <-chan struct{}
	mygo.RunOnMain(func() {
		c = NewAppController(p, app.NewConfigStore(filepath.Join(dir, "config.json")), history, &memClipboard{})
		c.BeginCapture(intentStandard)
		ready = c.captureReady
	})
	select {
	case <-ready:
	case <-time.After(8 * time.Second):
		t.Fatal("capture timeout")
	}
	time.Sleep(300 * time.Millisecond)
	var expected []byte
	mygo.RunOnMain(func() {
		st := c.overlayCtrl.State()
		if !c.overlayCtrl.IsActive() || st.BackdropImg == nil {
			t.Error("no frozen overlay")
			return
		}
		st.HasSelection = true
		st.Selection = core.LogicalRect{X: 80, Y: 80, W: 260, H: 160}
		before, _, _, err := c.ensureCompositedSelection(st.Selection)
		if err != nil {
			t.Error(err)
			return
		}
		st.Doc.AddItem(core.AnnotationItem{Tool: core.ToolRect, Bounds: core.LogicalRect{X: 20, Y: 20, W: 100, H: 70}, Style: st.Doc.Style()})
		st.Touch()
		after, _, _, err := c.ensureCompositedSelection(st.Selection)
		if err != nil {
			t.Error(err)
			return
		}
		if bytes.Equal(before.Pix, after.Pix) {
			t.Error("annotation did not change pixels")
		}
		expected = after.Pix
		c.handlePinShortcut()
	})
	if c.pinMgr.Count() != 1 || c.overlayCtrl.IsActive() {
		t.Fatal("selection did not become a pin")
	}
	defer mygo.RunOnMain(c.pinMgr.CloseAll)
	deadline := time.Now().Add(4 * time.Second)
	for {
		list, err := history.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 1 {
			img, err := history.LoadFull(list[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(img.Pix, expected) {
				t.Fatal("history differs from annotated image")
			}
			mygo.RunOnMain(func() { c.historyWin.Open(); c.handleHistoryPin(list[0].ID) })
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing history entry")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if c.pinMgr.Count() != 2 {
		t.Fatal("history pin missing")
	}
	time.Sleep(300 * time.Millisecond)
	mygo.RunOnMain(func() {
		c.historyWin.Close()
		c.prefsWin.OpenTab("hotkeys")
		if c.prefsWin.State().Config.Hotkeys.Capture != "Alt+1" {
			t.Error("unexpected Windows shortcut")
		}
	})
	time.Sleep(300 * time.Millisecond)
}
