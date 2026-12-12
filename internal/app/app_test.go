package app

import (
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/10166/pingo/internal/core"
)

func TestStateMachine_ValidAndInvalidTransitions(t *testing.T) {
	sm := NewStateMachine()
	if sm.State() != StateIdle {
		t.Fatalf("expected initial StateIdle, got %s", sm.State())
	}

	// Illegal transitions from Idle
	for _, illegal := range []State{StateOverlayActive, StateAnnotating, StateScrollingCapture, StateActionCopy, StateActionSave, StateActionOCR, StateIdle} {
		if err := sm.Transition(illegal); err == nil {
			t.Fatalf("expected error transitioning Idle -> %s", illegal)
		}
	}

	// Full valid path: Idle -> Capturing -> OverlayActive -> Annotating -> ScrollingCapture -> Annotating -> ActionSave -> Idle
	steps := []State{
		StateCapturing,
		StateOverlayActive,
		StateAnnotating,
		StateScrollingCapture,
		StateAnnotating,
		StateActionSave,
		StateIdle,
	}
	for _, next := range steps {
		if !sm.CanTransition(next) {
			t.Fatalf("expected CanTransition(%s) from %s to be true", next, sm.State())
		}
		if err := sm.Transition(next); err != nil {
			t.Fatalf("unexpected transition error to %s: %v", next, err)
		}
	}

	// Clipboard pin flow: Idle -> PinCreated -> Idle
	if err := sm.Transition(StatePinCreated); err != nil {
		t.Fatalf("Idle -> PinCreated failed: %v", err)
	}
	if err := sm.Transition(StateCapturing); err == nil {
		t.Fatal("expected PinCreated -> Capturing to fail")
	}
	if err := sm.Transition(StateIdle); err != nil {
		t.Fatalf("PinCreated -> Idle failed: %v", err)
	}
}

func TestStateMachine_50CycleReleaseVerification(t *testing.T) {
	var releaseCalls atomic.Int32
	var freeMemHookCalls atomic.Int32

	sm := NewStateMachine(
		WithFreeMemoryCooldown(10*time.Millisecond),
		WithFreeMemoryFunc(func() {
			freeMemHookCalls.Add(1)
		}),
	)

	const cycles = 50
	for i := 0; i < cycles; i++ {
		if err := sm.Transition(StateCapturing); err != nil {
			t.Fatalf("cycle %d Capturing: %v", i, err)
		}
		frame := &core.CapturedFrame{
			DisplayID:    1,
			Width:        2560,
			Height:       1600,
			IOSurfaceRef: uintptr(i + 1),
			MetalTexture: uintptr(i + 100),
			ReleaseFunc: func() {
				releaseCalls.Add(1)
			},
		}
		sm.AttachFrames(frame)
		if sm.ActiveFrameCount() != 1 {
			t.Fatalf("cycle %d expected 1 active frame, got %d", i, sm.ActiveFrameCount())
		}

		if err := sm.Transition(StateOverlayActive); err != nil {
			t.Fatalf("cycle %d OverlayActive: %v", i, err)
		}
		if err := sm.Transition(StateAnnotating); err != nil {
			t.Fatalf("cycle %d Annotating: %v", i, err)
		}
		// Alternate exit paths: ActionCopy -> Idle, PinCreated -> Idle, or direct Esc -> Idle.
		switch i % 3 {
		case 0:
			if err := sm.Transition(StateActionCopy); err != nil {
				t.Fatalf("cycle %d ActionCopy: %v", i, err)
			}
			if err := sm.Transition(StateIdle); err != nil {
				t.Fatalf("cycle %d Idle: %v", i, err)
			}
		case 1:
			if err := sm.Transition(StatePinCreated); err != nil {
				t.Fatalf("cycle %d PinCreated: %v", i, err)
			}
			if sm.ActiveFrameCount() != 0 {
				t.Fatalf("cycle %d expected frames released on PinCreated", i)
			}
			if err := sm.Transition(StateIdle); err != nil {
				t.Fatalf("cycle %d Idle after PinCreated: %v", i, err)
			}
		default:
			if err := sm.Transition(StateIdle); err != nil {
				t.Fatalf("cycle %d direct Idle: %v", i, err)
			}
		}

		if sm.ActiveFrameCount() != 0 {
			t.Fatalf("cycle %d expected 0 active frames at Idle, got %d", i, sm.ActiveFrameCount())
		}
	}

	if got := releaseCalls.Load(); got != cycles {
		t.Fatalf("expected ReleaseFunc called exactly %d times, got %d", cycles, got)
	}
	if freeMemHookCalls.Load() < 1 {
		t.Fatal("expected throttled FreeOSMemory hook to be called at least once")
	}
}

func TestConfigStore_RoundTripAndDefaultsMerge(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nested", "PinGo", "config.json")
	store := NewConfigStore(cfgPath)

	// Missing file returns defaults without error.
	def, err := store.Load()
	if err != nil {
		t.Fatalf("Load missing config failed: %v", err)
	}
	if def.Hotkeys.Capture != core.DefaultConfig().Hotkeys.Capture || def.History.MaxEntries != 30 {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	// Partial JSON merges missing defaults.
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	partial := []byte(`{"launch_at_login": true, "hotkeys": {"capture": "Cmd+Shift+X"}}`)
	if err := os.WriteFile(cfgPath, partial, 0o644); err != nil {
		t.Fatal(err)
	}
	merged, err := store.Load()
	if err != nil {
		t.Fatalf("Load partial config failed: %v", err)
	}
	if !merged.LaunchAtLogin || merged.Hotkeys.Capture != "Cmd+Shift+X" || merged.Hotkeys.QuickOCR != core.DefaultConfig().Hotkeys.QuickOCR || merged.Export.JPEGQuality != 90 {
		t.Fatalf("partial merge failed: %+v", merged)
	}

	// Save + Load round-trip
	merged.Export.Format = core.FormatWebP
	merged.History.MaxEntries = 50
	if err := store.Save(merged); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if reloaded != merged {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", reloaded, merged)
	}
}

func TestExpandFilenameTemplate(t *testing.T) {
	ts := time.Date(2026, 12, 12, 14, 5, 9, 0, time.UTC)

	got := ExpandFilenameTemplate("PinGo_{date}_{time}_{app}", ts, "Google Chrome/Canary:Dev")
	want := "PinGo_2026-12-12_14-05-09_Google Chrome_Canary_Dev"
	if got != want {
		t.Fatalf("template expansion mismatch:\ngot:  %q\nwant: %q", got, want)
	}

	gotEmptyApp := ExpandFilenameTemplate("{date}_{app}", ts, "../..")
	if gotEmptyApp != "2026-12-12_Screen" {
		t.Fatalf("sanitized empty/traversal app mismatch: %q", gotEmptyApp)
	}
}

func TestDetectHotkeyConflicts(t *testing.T) {
	// Default config should have zero conflicts.
	def := core.DefaultConfig().Hotkeys
	if c := DetectHotkeyConflicts(def); len(c) != 0 {
		t.Fatalf("expected 0 conflicts for default hotkeys, got %+v", c)
	}

	// Normalized duplicate ("ctrl + 1" vs "Control+1") + system shortcut ("command+shift+4", "cmd+q").
	hk := core.HotkeyConfig{
		Capture:           "Control+1",
		PinClipboard:      "ctrl + 1",
		QuickOCR:          "command+shift+4",
		ScrollCapture:     "Cmd+Q",
		TogglePins:        "opt+cmd+space",
		ClearClickThrough: "Control+Shift+P",
	}
	win := conflictsFor("windows", core.HotkeyConfig{Capture: "option+f4", PinClipboard: "Win+shift+s", QuickOCR: "ctrl+j", ScrollCapture: "Control+J"})
	if len(win) != 3 || win[0].Kind != ConflictDuplicatePinGo || win[1].Kind != ConflictWindowsSystem {
		t.Fatal(win)
	}
	conflicts := conflictsFor("darwin", hk)
	if len(conflicts) != 4 {
		t.Fatalf("expected 4 conflicts (1 duplicate + 3 system), got %d: %+v", len(conflicts), conflicts)
	}

	var sawDup, sawSys bool
	for _, c := range conflicts {
		if c.Kind == ConflictDuplicatePinGo && c.Normalized == "Control+1" {
			sawDup = true
		}
		if c.Kind == ConflictMacOSSystem && c.Normalized == "Shift+Cmd+4" {
			sawSys = true
		}
	}
	if !sawDup || !sawSys {
		t.Fatalf("missing expected conflict kinds: %+v", conflicts)
	}
}

type fakeInspector struct {
	status core.PermissionStatus
	opened string
}

func (f *fakeInspector) CheckPermissions() core.PermissionStatus { return f.status }
func (f *fakeInspector) RequestScreenRecording() bool            { return f.status.ScreenRecording }
func (f *fakeInspector) OpenPermissionSettings(kind string) error {
	f.opened = kind
	return nil
}
func (f *fakeInspector) ListVisibleWindows() ([]core.WindowInfo, error) { return nil, nil }
func (f *fakeInspector) ElementAt(core.LogicalPoint) ([]core.UIElementInfo, error) {
	return nil, nil
}
func (f *fakeInspector) CursorPosition() core.LogicalPoint { return core.LogicalPoint{} }

func TestPermissionCoordinator_GracefulDegradation(t *testing.T) {
	insp := &fakeInspector{status: core.PermissionStatus{ScreenRecording: false, Accessibility: false}}
	pc := NewPermissionCoordinator(insp)

	if pc.CanCapture() || pc.CanSnapUIElements() || pc.SnapCapability() != SnapNone {
		t.Fatalf("expected SnapNone when ScreenRecording=false, got %s", pc.SnapCapability())
	}

	// ScreenRecording granted, Accessibility denied -> degrades gracefully to window-only snap.
	insp.status.ScreenRecording = true
	if !pc.CanCapture() || pc.CanSnapUIElements() || pc.SnapCapability() != SnapWindowOnly {
		t.Fatalf("expected SnapWindowOnly degradation, got %s", pc.SnapCapability())
	}

	// Both granted -> full window + UI element snap.
	insp.status.Accessibility = true
	if !pc.CanSnapUIElements() || pc.SnapCapability() != SnapWindowAndUI {
		t.Fatalf("expected SnapWindowAndUI, got %s", pc.SnapCapability())
	}

	if err := pc.OpenSettings("accessibility"); err != nil || insp.opened != "accessibility" {
		t.Fatalf("OpenSettings failed: err=%v opened=%s", err, insp.opened)
	}
	if err := pc.OpenSettings("invalid"); err == nil {
		t.Fatal("expected error for invalid settings kind")
	}
}

func makeTestNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestDiskHistoryStore_LRUEvictionAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store, err := NewDiskHistoryStore(dir, 3)
	if err != nil {
		t.Fatalf("NewDiskHistoryStore failed: %v", err)
	}

	var entries []core.HistoryEntry
	for i := 0; i < 5; i++ {
		img := makeTestNRGBA(640, 320, color.NRGBA{R: uint8(i * 40), G: 100, B: 200, A: 255})
		e, err := store.Add(img, "Safari")
		if err != nil {
			t.Fatalf("Add %d failed: %v", i, err)
		}
		entries = append(entries, e)
	}

	list, err := store.List()
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("expected 3 entries after LRU eviction, got %d", len(list))
	}
	// Most recent first: entries[4], entries[3], entries[2]
	if list[0].ID != entries[4].ID || list[1].ID != entries[3].ID || list[2].ID != entries[2].ID {
		t.Fatalf("unexpected LRU list order: %+v", list)
	}

	// Evicted files must be deleted from disk.
	for i := 0; i < 2; i++ {
		if _, err := os.Stat(entries[i].FilePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected evicted full image %q to be deleted", entries[i].FilePath)
		}
		if _, err := os.Stat(entries[i].ThumbPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected evicted thumb %q to be deleted", entries[i].ThumbPath)
		}
	}

	// Thumbnail must be <= 240px and preserve 2:1 aspect ratio (240x120).
	thumb, err := store.LoadThumbnail(entries[4].ID)
	if err != nil {
		t.Fatalf("LoadThumbnail failed: %v", err)
	}
	if thumb.Bounds().Dx() != 240 || thumb.Bounds().Dy() != 120 {
		t.Fatalf("unexpected thumbnail dimensions: %v", thumb.Bounds())
	}

	// Full image round-trip.
	full, err := store.LoadFull(entries[4].ID)
	if err != nil {
		t.Fatalf("LoadFull failed: %v", err)
	}
	if full.Bounds().Dx() != 640 || full.Bounds().Dy() != 320 {
		t.Fatalf("unexpected full image dimensions: %v", full.Bounds())
	}
	if full.NRGBAAt(10, 10).R != 160 {
		t.Fatalf("unexpected pixel color in LoadFull: %+v", full.NRGBAAt(10, 10))
	}

	// Shrink MaxEntries -> immediately evicts oldest remaining entry.
	if err := store.SetMaxEntries(2); err != nil {
		t.Fatalf("SetMaxEntries failed: %v", err)
	}
	if _, err := os.Stat(entries[2].FilePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected SetMaxEntries shrink to delete %q", entries[2].FilePath)
	}

	// Re-open store from disk and verify persistence.
	reopened, err := NewDiskHistoryStore(dir, 2)
	if err != nil {
		t.Fatalf("reopen DiskHistoryStore failed: %v", err)
	}
	list2, err := reopened.List()
	if err != nil || len(list2) != 2 {
		t.Fatalf("expected 2 persisted entries after reopen, got %d (err=%v)", len(list2), err)
	}

	// Delete & Clear
	if err := reopened.Delete(entries[4].ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := os.Stat(entries[4].FilePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expected deleted entry file removed")
	}
	if err := reopened.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	list3, _ := reopened.List()
	if len(list3) != 0 {
		t.Fatalf("expected empty list after Clear, got %d", len(list3))
	}
}

func TestDiskHistoryStore_ConcurrentAccess(t *testing.T) {
	dir := t.TempDir()
	store, err := NewDiskHistoryStore(dir, 10)
	if err != nil {
		t.Fatal(err)
	}

	img := makeTestNRGBA(300, 200, color.NRGBA{R: 12, G: 34, B: 56, A: 255})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := 0; k < 5; k++ {
				e, err := store.Add(img, "Terminal")
				if err != nil {
					t.Errorf("concurrent Add failed: %v", err)
					return
				}
				_, _ = store.List()
				_, _ = store.LoadThumbnail(e.ID)
			}
		}()
	}
	wg.Wait()

	list, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 10 {
		t.Fatalf("expected 10 entries capped after concurrent adds, got %d", len(list))
	}
}
