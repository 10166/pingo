package capture

import (
	"sort"

	"github.com/10166/pingo/internal/core"
)

// SnapTargetKind distinguishes window-level vs UI-control-level snap targets.
type SnapTargetKind uint8

const (
	SnapTargetWindow SnapTargetKind = iota
	SnapTargetElement
)

// SnapTarget describes a single ranked snap candidate under the cursor.
type SnapTarget struct {
	Kind    SnapTargetKind
	Bounds  core.LogicalRect
	Window  *core.WindowInfo
	Element *core.UIElementInfo
	Label   string
	Depth   int
}

// SnapEngine ranks visible windows (by Z-order) and Accessibility UI elements
// (by smallest containing area / depth) and supports scroll-wheel cycling through
// the parent/child element & window hierarchy at a cursor point.
type SnapEngine struct {
	ownPID     int32
	minLayer   int
	candidates []SnapTarget
	index      int
}

// NewSnapEngine creates a SnapEngine. Set ownPID > 0 to exclude PinGo's own windows.
func NewSnapEngine(ownPID int32) *SnapEngine {
	return &SnapEngine{
		ownPID:   ownPID,
		minLayer: 0,
	}
}

// RankCandidates builds the ordered snap hierarchy at pt:
//  1. Valid UI elements containing pt, sorted by smallest area first, then deepest Depth first.
//  2. Valid on-screen windows containing pt, sorted by highest Layer first, then front-to-back Z-order.
func RankCandidates(
	pt core.LogicalPoint,
	windows []core.WindowInfo,
	elements []core.UIElementInfo,
) []SnapTarget {
	return rankCandidatesFiltered(pt, windows, elements, 0, 0)
}

func rankCandidatesFiltered(
	pt core.LogicalPoint,
	windows []core.WindowInfo,
	elements []core.UIElementInfo,
	ownPID int32,
	minLayer int,
) []SnapTarget {
	type indexedElem struct {
		elem core.UIElementInfo
		area float64
		orig int
	}
	elemMatches := make([]indexedElem, 0, len(elements))
	for i, el := range elements {
		if el.Bounds.Empty() || !el.Bounds.Contains(pt) {
			continue
		}
		elemMatches = append(elemMatches, indexedElem{
			elem: el,
			area: el.Bounds.W * el.Bounds.H,
			orig: i,
		})
	}
	sort.SliceStable(elemMatches, func(i, j int) bool {
		if elemMatches[i].area != elemMatches[j].area {
			return elemMatches[i].area < elemMatches[j].area
		}
		if elemMatches[i].elem.Depth != elemMatches[j].elem.Depth {
			return elemMatches[i].elem.Depth > elemMatches[j].elem.Depth
		}
		return elemMatches[i].orig < elemMatches[j].orig
	})

	type indexedWin struct {
		win  core.WindowInfo
		orig int
	}
	winMatches := make([]indexedWin, 0, len(windows))
	for i, w := range windows {
		if !w.IsOnScreen || w.Bounds.Empty() || w.Layer < minLayer {
			continue
		}
		if ownPID > 0 && w.OwnerPID == ownPID {
			continue
		}
		if !w.Bounds.Contains(pt) {
			continue
		}
		winMatches = append(winMatches, indexedWin{
			win:  w,
			orig: i,
		})
	}
	// Preserve front-to-back Z-order from CGWindowList within each layer, higher layer first.
	sort.SliceStable(winMatches, func(i, j int) bool {
		if winMatches[i].win.Layer != winMatches[j].win.Layer {
			return winMatches[i].win.Layer > winMatches[j].win.Layer
		}
		return winMatches[i].orig < winMatches[j].orig
	})

	out := make([]SnapTarget, 0, len(elemMatches)+len(winMatches))
	for _, em := range elemMatches {
		el := em.elem
		label := el.Title
		if label == "" {
			label = el.Role
		} else if el.Role != "" {
			label = el.Role + ": " + el.Title
		}
		out = append(out, SnapTarget{
			Kind:    SnapTargetElement,
			Bounds:  el.Bounds,
			Element: &el,
			Label:   label,
			Depth:   el.Depth,
		})
	}
	for _, wm := range winMatches {
		w := wm.win
		label := w.OwnerName
		if w.Title != "" {
			if label != "" {
				label = label + " - " + w.Title
			} else {
				label = w.Title
			}
		}
		out = append(out, SnapTarget{
			Kind:   SnapTargetWindow,
			Bounds: w.Bounds,
			Window: &w,
			Label:  label,
			Depth:  0,
		})
	}
	return out
}

// Update refreshes candidates for cursor position pt. If the candidate hierarchy
// matches the previous hierarchy, the current cycle selection is preserved; otherwise
// it resets to index 0 (the most specific target).
func (e *SnapEngine) Update(
	pt core.LogicalPoint,
	windows []core.WindowInfo,
	elements []core.UIElementInfo,
) (SnapTarget, bool) {
	next := rankCandidatesFiltered(pt, windows, elements, e.ownPID, e.minLayer)
	if !sameCandidateHierarchy(e.candidates, next) {
		e.index = 0
	} else if e.index >= len(next) {
		e.index = 0
	}
	e.candidates = next
	return e.Current()
}

// CycleTarget shifts the active target by delta steps through the current candidate
// hierarchy (positive delta moves toward parent/window, negative toward child/element),
// wrapping around cleanly.
func (e *SnapEngine) CycleTarget(delta int) (SnapTarget, bool) {
	n := len(e.candidates)
	if n == 0 {
		return SnapTarget{}, false
	}
	e.index = ((e.index+delta)%n + n) % n
	return e.candidates[e.index], true
}

// Current returns the currently selected snap target.
func (e *SnapEngine) Current() (SnapTarget, bool) {
	if len(e.candidates) == 0 || e.index < 0 || e.index >= len(e.candidates) {
		return SnapTarget{}, false
	}
	return e.candidates[e.index], true
}

// Candidates returns a copy of the current ranked candidate list.
func (e *SnapEngine) Candidates() []SnapTarget {
	if len(e.candidates) == 0 {
		return nil
	}
	cp := make([]SnapTarget, len(e.candidates))
	copy(cp, e.candidates)
	return cp
}

// Index returns the active candidate index.
func (e *SnapEngine) Index() int {
	return e.index
}

// ResetCycle resets the cycle index back to the innermost/topmost candidate (0).
func (e *SnapEngine) ResetCycle() {
	e.index = 0
}

func sameCandidateHierarchy(a, b []SnapTarget) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind || a[i].Bounds != b[i].Bounds || a[i].Depth != b[i].Depth {
			return false
		}
	}
	return true
}
