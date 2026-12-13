//go:build darwin

package macos

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/10166/pingo/internal/core"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const VisionWorkerArg = "--pingo-vision-worker"
const maxVisionSide = 2048

// VisionWorker keeps Vision's process-wide model caches out of the tray.
// Each request uses a private pipe to the same executable. No image files,
// clipboard access or GUI initialization are needed in the child.
type VisionWorker struct {
	ready <-chan struct{}
}

// NewVisionWorker starts a single disposable helper to prime the system model
// cache. A blank image can skip the recognition stage, so use synthetic text.
// No user pixels are read here. The tray never loads the model itself.
func NewVisionWorker(ctx context.Context) VisionWorker {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		img := image.NewRGBA(image.Rect(0, 0, 128, 40))
		draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
		d := font.Drawer{Dst: img, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(24, 25)}
		d.DrawString("PinGo 2026")
		// A failed warmup must not prevent real requests from trying again.
		_, _ = (VisionWorker{}).Recognize(ctx, img)
	}()
	return VisionWorker{ready: done}
}

// WarmupDone closes on success, failure or shutdown. A nil channel means no warmup.
func (w VisionWorker) WarmupDone() <-chan struct{} { return w.ready }

func (w VisionWorker) Recognize(ctx context.Context, img image.Image) (*core.OCRResult, error) {
	if img == nil {
		return nil, errors.New("macos: nil image for OCR")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img.Bounds().Empty() {
		return &core.OCRResult{}, nil
	}
	start := time.Now()
	if w.ready != nil {
		// Overlapping cold requests can trigger duplicate ANE compilations.
		// Cancel a waiting capture independently of the startup helper.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-w.ready:
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, VisionWorkerArg)
	cmd.Stdin = visionInput(img)
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("macos: Vision worker: %w", err)
	}
	var result core.OCRResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("macos: Vision response: %w", err)
	}
	result.Elapsed = time.Since(start)
	return &result, nil
}

// Send exactly the selected pixels, even for a subimage with padded rows.
func visionInput(img image.Image) io.Reader {
	rgba := imageToRGBA(downscaleForOCR(img, maxVisionSide))
	w, h := rgba.Rect.Dx(), rgba.Rect.Dy()
	var header [8]byte
	binary.LittleEndian.PutUint32(header[:4], uint32(w))
	binary.LittleEndian.PutUint32(header[4:], uint32(h))
	parts := []io.Reader{bytes.NewReader(header[:])}
	if rgba.Stride == w*4 {
		parts = append(parts, bytes.NewReader(rgba.Pix[:w*h*4]))
	} else {
		for y := range h {
			start := y * rgba.Stride
			parts = append(parts, bytes.NewReader(rgba.Pix[start:start+w*4]))
		}
	}
	return io.MultiReader(parts...)
}

func readVisionInput(r io.Reader) (*image.RGBA, error) {
	var dims [2]uint32
	if err := binary.Read(r, binary.LittleEndian, &dims); err != nil {
		return nil, err
	}
	w, h := int(dims[0]), int(dims[1])
	if w < 1 || w > maxVisionSide || h < 1 || h > maxVisionSide {
		return nil, errors.New("macos: invalid OCR dimensions")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	_, err := io.ReadFull(r, img.Pix)
	return img, err
}

func RunVisionWorker() error {
	img, err := readVisionInput(os.Stdin)
	if err != nil {
		return err
	}
	ocr, err := NewVisionOCR()
	if err != nil {
		return err
	}
	res, err := ocr.Recognize(context.Background(), img)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(res)
}
