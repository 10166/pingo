//go:build darwin

package macos

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"testing"
	"time"
)

func TestVisionInput(t *testing.T) {
	// The right column and bottom row are outside the user's selection.
	src := image.NewRGBA(image.Rect(0, 0, 3, 3))
	for i := range src.Pix {
		src.Pix[i] = byte(i)
	}
	in := visionInput(src.SubImage(image.Rect(0, 0, 2, 2)))
	got, err := readVisionInput(in)
	if err != nil {
		t.Fatal(err)
	}
	want := append(bytes.Clone(src.Pix[:8]), src.Pix[12:20]...)
	if !bytes.Equal(got.Pix, want) || got.Bounds() != image.Rect(0, 0, 2, 2) {
		t.Fatal("incorrect pixel rows")
	}
	if rest, err := io.ReadAll(in); err != nil || len(rest) != 0 {
		t.Fatal("worker received pixels outside the selection")
	}

	large := image.NewNRGBA(image.Rect(0, 0, 4096, 16))
	scaled, err := readVisionInput(visionInput(large))
	if err != nil || scaled.Bounds() != image.Rect(0, 0, 2048, 8) {
		t.Fatalf("OCR downscaling failed: %v", err)
	}
}

func TestVisionWorkerGuards(t *testing.T) {
	for _, dims := range [][2]uint32{{0, 1}, {1, 2049}, {2049, 1}, {1, 1}} {
		var b bytes.Buffer
		if err := binary.Write(&b, binary.LittleEndian, dims); err != nil {
			t.Fatal(err)
		}
		if _, err := readVisionInput(&b); err == nil {
			t.Fatalf("accepted invalid or truncated input %v", dims)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := (VisionWorker{}).Recognize(ctx, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled worker: %v", err)
	}
}

func TestVisionWorkerCancelDuringWarmup(t *testing.T) {
	ready := make(chan struct{})
	worker := VisionWorker{ready: ready}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	_, err := worker.Recognize(ctx, image.NewRGBA(image.Rect(0, 0, 16, 16)))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("recognition should stop waiting for warmup: %v", err)
	}
	// A canceled selection must not cancel or complete shared startup work.
	close(ready)
}

func TestVisionWorkerCanceledStartupUnblocksRequests(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	worker := NewVisionWorker(ctx)
	select {
	case <-worker.ready:
	case <-time.After(time.Second):
		t.Fatal("canceled warmup kept requests waiting")
	}
}
