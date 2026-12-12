//go:build windows

package windows

import (
	"context"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/oned"
	"github.com/makiuchi-d/gozxing/qrcode"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

func qrFixture(t *testing.T) image.Image {
	t.Helper()
	code, err := qrcode.NewQRCodeWriter().EncodeWithoutHint("PinGo-test-123", gozxing.BarcodeFormat_QR_CODE, 256, 256)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			if !code.Get(x, y) {
				img.Pix[y*256+x] = 255
			}
		}
	}
	return img
}

func TestCode128(t *testing.T) {
	const payload = "PinGo123"
	code, err := oned.NewCode128Writer().EncodeWithoutHint(payload, gozxing.BarcodeFormat_CODE_128, 480, 120)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewGray(image.Rect(0, 0, 480, 120))
	for y := range 120 {
		for x := range 480 {
			if !code.Get(x, y) {
				img.Pix[y*480+x] = 255
			}
		}
	}
	if codes := readCodes(img); len(codes) != 1 || codes[0].Payload != payload {
		t.Fatal(codes)
	}
}

func TestQRCode(t *testing.T) {
	codes := readCodes(luminance(qrFixture(t)))
	if len(codes) != 1 || codes[0].Payload != "PinGo-test-123" || codes[0].Box.W <= 0 {
		t.Fatal(codes)
	}
}

func textFixture(t *testing.T, w, h int) *image.NRGBA {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(os.Getenv("WINDIR"), "Fonts", "msyh.ttc"))
	if err != nil {
		t.Fatal(err)
	}
	collection, err := opentype.ParseCollection(data)
	if err != nil {
		t.Fatal(err)
	}
	f, err := collection.Font(0)
	if err != nil {
		t.Fatal(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 42, DPI: 72})
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.Black, Face: face}
	for y := 70; y < h; y += 145 {
		d.Dot = fixed.P(32, y)
		d.DrawString("截图测试 中文识别 PinGo 123")
	}
	return img
}

func TestLiveWindowsOCR(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" {
		t.Skip("requires Windows OCR languages")
	}
	o := nativeOCR{}
	tags, err := o.Languages()
	t.Log(tags, err)
	if err != nil || len(tags) == 0 {
		t.Fatal("no OCR languages")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, img := range []image.Image{qrFixture(t), textFixture(t, 720, 220), textFixture(t, 3840, 2160)} {
		res, err := o.Recognize(ctx, img)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(img.Bounds(), res.Elapsed, len(res.Blocks), len(res.Barcodes))
		if img.Bounds().Dx() == 256 {
			if len(res.Barcodes) == 0 || res.Barcodes[0].Payload != "PinGo-test-123" {
				t.Fatal(res)
			}
		} else if len(res.Blocks) == 0 || !strings.Contains(strings.ReplaceAll(res.FullText, " ", ""), "中文识别") || res.Blocks[0].Box.W <= 0 {
			t.Errorf("unexpected text %q", res.FullText)
		}
	}
}

func TestWindowsOCRPerf(t *testing.T) {
	if os.Getenv("PINGO_WINDOWS_LIVE") != "1" || os.Getenv("PINGO_PERF") != "1" {
		t.Skip("opt-in OCR stress")
	}
	for _, size := range []image.Point{{X: 720, Y: 220}, {X: 3840, Y: 2160}} {
		img := textFixture(t, size.X, size.Y)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var d []time.Duration
		var m runtime.MemStats
		var base uint64
		n := 100
		if size.X > 1000 {
			n = 10
		}
		for i := 0; i <= n; i++ {
			res, err := (nativeOCR{}).Recognize(ctx, img)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Blocks) == 0 {
				t.Fatal("no text")
			}
			if i == 0 {
				runtime.GC()
				runtime.ReadMemStats(&m)
				base = m.HeapAlloc
				continue
			}
			d = append(d, res.Elapsed)
		}
		runtime.GC()
		runtime.ReadMemStats(&m)
		runtime.KeepAlive(img)
		slices.Sort(d)
		t.Logf("%v n=%d median=%v p95=%v live Go heap delta %.2f MiB", size, n, d[(n-1)/2], d[(n*95+99)/100-1], float64(int64(m.HeapAlloc)-int64(base))/(1<<20))
	}
}
