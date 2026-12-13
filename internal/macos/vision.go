//go:build darwin

package macos

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/10166/pingo/internal/core"
)

const (
	// kCGImageAlphaPremultipliedLast (1) | kCGBitmapByteOrder32Big (4 << 12)
	cgBitmapRGBA32Big uint32 = 1 | (4 << 12)

	// VNRequestTextRecognitionLevelAccurate = 0
	vnRecognitionLevelAccurate uintptr = 0
)

// VisionOCR implements core.OCREngine using Apple Vision.framework via purego/objc.
type VisionOCR struct{}

// NewVisionOCR returns a Vision-backed offline OCREngine.
func NewVisionOCR() (*VisionOCR, error) {
	if err := initRuntime(); err != nil {
		return nil, err
	}
	return &VisionOCR{}, nil
}

var loadVision = sync.OnceValue(func() error {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Vision.framework/Vision", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
		return err
	}
	if class("VNImageRequestHandler") == 0 || class("VNRecognizeTextRequest") == 0 {
		return errors.New("macos: Vision.framework classes unavailable")
	}
	return nil
})

// Recognize runs local Neural-Engine-accelerated text and barcode recognition on img.
// Returned NormalizedRect boxes are converted from Vision bottom-left Y-up to canonical top-left Y-down.
func (v *VisionOCR) Recognize(ctx context.Context, img image.Image) (*core.OCRResult, error) {
	if img == nil {
		return nil, errors.New("macos: nil image for OCR")
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := initRuntime(); err != nil {
		return nil, err
	}

	if err := loadVision(); err != nil {
		return nil, err
	}
	start := time.Now()
	rgba := imageToRGBA(downscaleForOCR(img, maxVisionSide))
	w := rgba.Bounds().Dx()
	h := rgba.Bounds().Dy()
	if w <= 0 || h <= 0 || len(rgba.Pix) == 0 {
		return &core.OCRResult{Elapsed: time.Since(start)}, nil
	}

	type visionOut struct {
		res *core.OCRResult
		err error
	}
	ch := make(chan visionOut, 1)

	// Apple Vision.framework stalls for tens of seconds when invoked on the AppKit
	// main thread while a runloop/Metal frame is active. Running inside a dedicated
	// goroutine avoids main-thread XPC deadlocks and keeps ctx cancellation responsive.
	go func() {
		ch <- recognizeRGBAOnWorker(ctx, rgba, w, h, start)
	}()

	if ctx == nil {
		out := <-ch
		return out.res, out.err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case out := <-ch:
		return out.res, out.err
	}
}

func recognizeRGBAOnWorker(ctx context.Context, rgba *image.RGBA, w, h int, start time.Time) (out struct {
	res *core.OCRResult
	err error
}) {
	cfData := cfDataCreate(0, &rgba.Pix[0], len(rgba.Pix))
	runtime.KeepAlive(rgba)
	if cfData == 0 {
		out.err = errors.New("macos: CFDataCreate failed")
		return out
	}
	defer cfRelease(cfData)

	provider := cgDataProviderCreateWithCFDataFn(cfData)
	if provider == 0 {
		out.err = errors.New("macos: CGDataProviderCreateWithCFData failed")
		return out
	}
	defer cgDataProviderReleaseFn(provider)

	colorSpace := cgColorSpaceCreateDeviceRGBFn()
	if colorSpace == 0 {
		out.err = errors.New("macos: CGColorSpaceCreateDeviceRGB failed")
		return out
	}
	defer cgColorSpaceReleaseFn(colorSpace)

	cgImg := cgImageCreateFn(
		uint(w),
		uint(h),
		8,
		32,
		uint(rgba.Stride),
		colorSpace,
		cgBitmapRGBA32Big,
		provider,
		0,
		true,
		0, // kCGRenderingIntentDefault
	)
	if cgImg == 0 {
		out.err = errors.New("macos: CGImageCreate failed")
		return out
	}
	defer cgImageReleaseFn(cgImg)

	res := &core.OCRResult{}
	var recogErr error

	WithAutoreleasePool(func() {
		handlerCls := class("VNImageRequestHandler")
		textReqCls := class("VNRecognizeTextRequest")
		barcodeReqCls := class("VNDetectBarcodesRequest")
		if handlerCls == 0 || textReqCls == 0 {
			recogErr = errors.New("macos: Vision.framework unavailable")
			return
		}

		emptyOpts := send(class("NSDictionary"), "dictionary")
		handler := send(send(handlerCls, "alloc"), "initWithCGImage:options:", cgImg, uintptr(emptyOpts))
		if handler == 0 {
			recogErr = errors.New("macos: VNImageRequestHandler initWithCGImage failed")
			return
		}
		defer releaseObj(handler)

		textReq := send(send(textReqCls, "alloc"), "init")
		if textReq == 0 {
			recogErr = errors.New("macos: VNRecognizeTextRequest init failed")
			return
		}
		defer releaseObj(textReq)

		send(textReq, "setRecognitionLevel:", vnRecognitionLevelAccurate)
		send(textReq, "setUsesLanguageCorrection:", boolArg(true))
		langs := nsArray(
			nsString("zh-Hans"),
			nsString("en-US"),
			nsString("zh-Hant"),
		)
		send(textReq, "setRecognitionLanguages:", uintptr(langs))

		var barcodeReq objc.ID
		var reqArr objc.ID
		if barcodeReqCls != 0 {
			barcodeReq = send(send(barcodeReqCls, "alloc"), "init")
		}
		if barcodeReq != 0 {
			defer releaseObj(barcodeReq)
			reqArr = nsArray(textReq, barcodeReq)
		} else {
			reqArr = nsArray(textReq)
		}

		var nsErr objc.ID
		ok := sendBool(handler, "performRequests:error:", uintptr(reqArr), uintptr(unsafe.Pointer(&nsErr)))
		if !ok {
			recogErr = nsError(nsErr)
			if recogErr == nil {
				recogErr = errors.New("macos: Vision performRequests failed")
			}
			return
		}

		if ctx != nil && ctx.Err() != nil {
			recogErr = ctx.Err()
			return
		}

		textObs := arrayItems(send(textReq, "results"))
		res.Blocks = make([]core.OCRBlock, 0, len(textObs))
		var lines []string
		for _, obs := range textObs {
			cands := arrayItems(send(obs, "topCandidates:", 1))
			if len(cands) == 0 {
				continue
			}
			cand := cands[0]
			txt := goString(send(cand, "string"))
			if txt == "" {
				continue
			}
			conf := msgGetFloat32(cand, sel("confidence"))
			box := msgGetRect(obs, sel("boundingBox"))
			res.Blocks = append(res.Blocks, core.OCRBlock{
				Text:       txt,
				Confidence: conf,
				Box:        VisionBoxToTopLeft(box),
			})
			lines = append(lines, txt)
		}
		res.FullText = strings.Join(lines, "\n")

		if barcodeReq != 0 {
			bcObs := arrayItems(send(barcodeReq, "results"))
			res.Barcodes = make([]core.BarcodeResult, 0, len(bcObs))
			for _, obs := range bcObs {
				payload := goString(send(obs, "payloadStringValue"))
				if payload == "" {
					continue
				}
				sym := goString(send(obs, "symbology"))
				box := msgGetRect(obs, sel("boundingBox"))
				res.Barcodes = append(res.Barcodes, core.BarcodeResult{
					Payload:   payload,
					Symbology: sym,
					Box:       VisionBoxToTopLeft(box),
				})
			}
		}
	})

	if recogErr != nil {
		out.err = recogErr
		return out
	}
	res.Elapsed = time.Since(start)
	out.res = res
	return out
}

func imageToRGBA(img image.Image) *image.RGBA {
	if r, ok := img.(*image.RGBA); ok {
		b := r.Bounds()
		if b.Min.X == 0 && b.Min.Y == 0 {
			return r
		}
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

// downscaleForOCR proportionally downscales oversized Retina captures so the longest edge
// is at most maxDim pixels using crisp area-averaged downsampling.
func downscaleForOCR(img image.Image, maxDim int) image.Image {
	if img == nil || maxDim <= 0 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	longest := w
	if h > longest {
		longest = h
	}
	if longest <= maxDim {
		return img
	}
	scale := float64(maxDim) / float64(longest)
	dstW := max(1, int(float64(w)*scale+0.5))
	dstH := max(1, int(float64(h)*scale+0.5))

	srcRGBA := imageToRGBA(img)
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for dy := 0; dy < dstH; dy++ {
		sy0 := (dy * h) / dstH
		sy1 := max(sy0+1, ((dy+1)*h)/dstH)
		if sy1 > h {
			sy1 = h
		}
		for dx := 0; dx < dstW; dx++ {
			sx0 := (dx * w) / dstW
			sx1 := max(sx0+1, ((dx+1)*w)/dstW)
			if sx1 > w {
				sx1 = w
			}
			var rSum, gSum, bSum, aSum, cnt int
			for sy := sy0; sy < sy1; sy++ {
				rowOff := sy * srcRGBA.Stride
				for sx := sx0; sx < sx1; sx++ {
					off := rowOff + sx*4
					rSum += int(srcRGBA.Pix[off+0])
					gSum += int(srcRGBA.Pix[off+1])
					bSum += int(srcRGBA.Pix[off+2])
					aSum += int(srcRGBA.Pix[off+3])
					cnt++
				}
			}
			if cnt == 0 {
				cnt = 1
			}
			dOff := dy*dst.Stride + dx*4
			dst.Pix[dOff+0] = uint8(rSum / cnt)
			dst.Pix[dOff+1] = uint8(gSum / cnt)
			dst.Pix[dOff+2] = uint8(bSum / cnt)
			dst.Pix[dOff+3] = uint8(aSum / cnt)
		}
	}
	return dst
}
