//go:build windows

package windows

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestLiveDXGI(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip()
	}
	d := new(desktop)
	defer d.Close()
	if err := d.RefreshDisplays(context.Background()); err != nil {
		t.Fatal(err)
	}
	var g gpuReader
	defer g.close()
	for i := 0; i < 8; i++ {
		start := time.Now()
		pix, err := g.read(context.Background(), d.snapshot()[0])
		t.Log(i, len(pix), time.Since(start), err, g.white)
		if err != nil {
			t.Skipf("desktop duplication unavailable: %v", err)
		}
		if len(pix) != d.snapshot()[0].pixels.Dx()*d.snapshot()[0].pixels.Dy()*4 {
			t.Fatal("incorrect frame size")
		}
	}
}

func TestHDRWhiteLevel(t *testing.T) {
	table := srgbTable(2000)
	for half, want := range map[uint16]byte{0: 0, 0xbc00: 0, 0x3c00: 188, 0x4000: 255, 0x4400: 255} {
		if got := table[half]; got != want {
			t.Errorf("%x: got %d, want %d", half, got, want)
		}
	}
}
