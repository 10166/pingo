package core

import "image"

// PinContentType indicates the payload type rendered inside a floating pin window.
type PinContentType uint8

const (
	PinImage PinContentType = iota
	PinText
	PinColor
)

// PinSpec describes the state of an active floating Pixel Pin window.
type PinSpec struct {
	ID           string
	ContentType  PinContentType
	ScreenRect   LogicalRect
	Image        *image.NRGBA // Owned cropped image copy; never shares backing array with full-screen frame
	Text         string
	Color        *ColorRGBA
	Scale        float64 // 0.10 .. 5.00
	Opacity      float64 // 0.10 .. 1.00
	RotationDeg  int     // 0, 90, 180, 270
	FlipH        bool
	FlipV        bool
	ClickThrough bool
	Collapsed    bool
	HasShadow    bool
}
