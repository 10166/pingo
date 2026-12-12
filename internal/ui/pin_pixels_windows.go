//go:build windows

package ui

import (
	"math"

	"github.com/10166/pingo/internal/windows"
	"github.com/egoist/mygo"
)

// MyGo takes integer DIPs. At 150%, 361 px rounds to 241 DIP and back to
// 362 px. Correct only rounding drift at native zoom on the source scale.
func alignPinPixels(st *PinItemState) {
	if st.Bitmap == nil || st.Spec.Collapsed || st.Spec.Scale != 1 {
		return
	}
	b := effectivePinBounds(st)
	w, h := st.Bitmap.Size()
	if st.Spec.RotationDeg%180 != 0 {
		w, h = h, w
	}
	scale := mygo.Screen.DisplayMatching(st.win.Bounds()).ScaleFactor
	if math.Abs(b.W*scale-float64(w)) > 1 || math.Abs(b.H*scale-float64(h)) > 1 {
		return
	}
	if math.Round(math.Round(b.W)*scale) != float64(w) || math.Round(math.Round(b.H)*scale) != float64(h) {
		_ = windows.ResizePinPixels(st.win.NativeHandle(), w, h)
	}
}
