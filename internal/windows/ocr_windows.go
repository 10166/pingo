//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"sort"
	"strings"
	"time"
	"unsafe"

	"github.com/10166/pingo/internal/core"
)

type nativeOCR struct{}

func languageRank(tag string) int {
	switch strings.ToLower(strings.Split(tag, "-")[0]) {
	case "zh":
		switch {
		case strings.Contains(tag, "Hant"), strings.HasSuffix(tag, "TW"), strings.HasSuffix(tag, "HK"), strings.HasSuffix(tag, "MO"):
			return 1
		}
		return 0
	case "en":
		return 2
	}
	return 3
}

func ocrFactory() (*object, error) {
	return factory("Windows.Media.Ocr.OcrEngine", "5bffa85a-3384-3540-9940-699120d428a8")
}

func languages(f *object) ([]string, int, error) {
	list, err := f.get(7)
	if err != nil {
		return nil, 0, err
	}
	defer list.release()
	var tags []string
	best := 0
	err = list.each(func(lang *object) error {
		tag, err := lang.text(6)
		if err != nil {
			return err
		}
		if len(tags) > 0 && languageRank(tag) < languageRank(tags[best]) {
			best = len(tags)
		}
		tags = append(tags, tag)
		return nil
	})
	return tags, best, err
}

func (nativeOCR) Languages() ([]string, error) {
	var tags []string
	err := apartment(func() error {
		f, err := ocrFactory()
		if err != nil {
			return err
		}
		defer f.release()
		tags, _, err = languages(f)
		sort.SliceStable(tags, func(i, j int) bool { return languageRank(tags[i]) < languageRank(tags[j]) })
		return err
	})
	return tags, err
}

func createEngine(f *object) (*object, error) {
	tags, best, err := languages(f)
	if err != nil {
		return nil, err
	}
	if len(tags) == 0 {
		return nil, errors.New("请在 Windows 的语言选项中安装 OCR 语言包")
	}
	list, err := f.get(7)
	if err != nil {
		return nil, err
	}
	defer list.release()
	lang, err := list.get(6, uintptr(best))
	if err != nil {
		return nil, err
	}
	defer lang.release()
	return f.get(9, uintptr(unsafe.Pointer(lang)))
}

// Convert once for both Windows.Media.Ocr and the barcode readers.
func luminance(img image.Image) *image.Gray {
	b := img.Bounds()
	gray := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	if src, ok := img.(*image.NRGBA); ok {
		for y := range b.Dy() {
			row := src.Pix[y*src.Stride : y*src.Stride+4*b.Dx()]
			dst := gray.Pix[y*gray.Stride : (y+1)*gray.Stride]
			for x := range dst {
				i := 4 * x
				dst[x] = byte((77*int(row[i]) + 150*int(row[i+1]) + 29*int(row[i+2])) >> 8)
			}
		}
	} else {
		draw.Draw(gray, gray.Bounds(), img, b.Min, draw.Src)
	}
	return gray
}

func softwareBitmap(gray *image.Gray) (*object, error) {
	bf, err := factory("Windows.Storage.Streams.Buffer", "71af914d-c10f-484b-bc50-14bc623b3a27")
	if err != nil {
		return nil, err
	}
	defer bf.release()
	n := uintptr(len(gray.Pix))
	buf, err := bf.get(6, n)
	if err != nil {
		return nil, err
	}
	defer buf.release()
	access, err := buf.query("905a0fef-bc53-11df-8c49-001e4fc686da")
	if err != nil {
		return nil, err
	}
	defer access.release()
	var data *byte
	if err = access.call(3, uintptr(unsafe.Pointer(&data))); err != nil {
		return nil, err
	}
	copy(unsafe.Slice(data, n), gray.Pix)
	if err = buf.call(8, n); err != nil {
		return nil, err
	}
	sf, err := factory("Windows.Graphics.Imaging.SoftwareBitmap", "df0385db-672f-4a9d-806e-c2442f343e86")
	if err != nil {
		return nil, err
	}
	defer sf.release()
	b := gray.Bounds()
	return sf.get(9, uintptr(unsafe.Pointer(buf)), 62, uintptr(b.Dx()), uintptr(b.Dy())) // Gray8
}

func recognizeText(ctx context.Context, gray *image.Gray, out *core.OCRResult) error {
	f, err := ocrFactory()
	if err != nil {
		return err
	}
	defer f.release()
	limit, err := f.number(6)
	if err != nil {
		return err
	}
	b := gray.Bounds()
	if max(b.Dx(), b.Dy()) > int(limit) {
		return fmt.Errorf("系统 OCR 单边上限为 %d 像素，请缩小选区", limit)
	}
	engine, err := createEngine(f)
	if err != nil {
		return err
	}
	defer engine.release()
	bmp, err := softwareBitmap(gray)
	if err != nil {
		return err
	}
	defer bmp.release()
	op, err := engine.get(6, uintptr(unsafe.Pointer(bmp)))
	if err != nil {
		return err
	}
	defer op.release()
	info, err := op.query("00000036-0000-0000-c000-000000000046") // IAsyncInfo
	if err != nil {
		return err
	}
	defer info.release()
	tick := time.NewTicker(3 * time.Millisecond)
	defer tick.Stop()
	for {
		state, err := info.number(7)
		if err != nil {
			return err
		}
		if state != 0 {
			break
		}
		select {
		case <-ctx.Done():
			_ = info.call(9)
			return ctx.Err()
		case <-tick.C:
		}
	}
	result, err := op.get(8)
	if err != nil {
		return err
	}
	defer result.release()
	lines, err := result.get(6)
	if err != nil {
		return err
	}
	defer lines.release()
	var texts []string
	err = lines.each(func(line *object) error {
		text, err := line.text(7)
		if err != nil {
			return err
		}
		words, err := line.get(6)
		if err != nil {
			return err
		}
		defer words.release()
		var box core.LogicalRect
		err = words.each(func(word *object) error {
			var r [4]float32
			if err := word.call(6, uintptr(unsafe.Pointer(&r))); err != nil {
				return err
			}
			wr := core.LogicalRect{X: float64(r[0]), Y: float64(r[1]), W: float64(r[2]), H: float64(r[3])}
			if box.Empty() {
				box = wr
			} else {
				box = box.Union(wr)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if text != "" && !box.Empty() {
			texts = append(texts, text)
			w, h := float64(b.Dx()), float64(b.Dy())
			out.Blocks = append(out.Blocks, core.OCRBlock{Text: text, Box: core.NormalizedRect{X: box.X / w, Y: box.Y / h, W: box.W / w, H: box.H / h}})
		}
		return nil
	})
	out.FullText = strings.Join(texts, "\n")
	return err
}

func (nativeOCR) Recognize(ctx context.Context, img image.Image) (*core.OCRResult, error) {
	start := time.Now()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img == nil || img.Bounds().Empty() {
		return nil, errors.New("OCR 选区为空")
	}
	gray := luminance(img)
	out := new(core.OCRResult)
	codes := make(chan []core.BarcodeResult, 1)
	go func() { codes <- readCodes(gray) }()
	err := apartment(func() error { return recognizeText(ctx, gray, out) })
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case out.Barcodes = <-codes:
	}
	if err != nil && len(out.Barcodes) == 0 {
		return nil, err
	}
	out.Elapsed = time.Since(start)
	return out, nil
}
