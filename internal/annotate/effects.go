package annotate

import (
	"image"
	"math"
	"sync"
)

var blurBufPool = sync.Pool{
	New: func() any {
		return new([]byte)
	},
}

// ApplyMosaic pixelates the region rect in img using blockSize x blockSize pixel blocks.
// Operates strictly within img.Bounds() and allocates zero heap memory.
func ApplyMosaic(img *image.NRGBA, rect image.Rectangle, blockSize int) {
	if img == nil {
		return
	}
	region := rect.Intersect(img.Bounds())
	if region.Empty() {
		return
	}
	if blockSize <= 0 {
		blockSize = 12
	}
	if blockSize == 1 {
		return
	}

	bounds := img.Bounds()
	pix := img.Pix
	stride := img.Stride

	for by := region.Min.Y; by < region.Max.Y; by += blockSize {
		yEnd := by + blockSize
		if yEnd > region.Max.Y {
			yEnd = region.Max.Y
		}
		for bx := region.Min.X; bx < region.Max.X; bx += blockSize {
			xEnd := bx + blockSize
			if xEnd > region.Max.X {
				xEnd = region.Max.X
			}

			var sumR, sumG, sumB, sumA, count uint64
			for y := by; y < yEnd; y++ {
				rowOff := (y-bounds.Min.Y)*stride + (bx-bounds.Min.X)*4
				for x := bx; x < xEnd; x++ {
					a := uint64(pix[rowOff+3])
					sumR += uint64(pix[rowOff+0]) * a
					sumG += uint64(pix[rowOff+1]) * a
					sumB += uint64(pix[rowOff+2]) * a
					sumA += a
					count++
					rowOff += 4
				}
			}
			if count == 0 {
				continue
			}

			var avgR, avgG, avgB, avgA uint8
			avgA = uint8((sumA + count/2) / count)
			if sumA > 0 {
				avgR = uint8((sumR + sumA/2) / sumA)
				avgG = uint8((sumG + sumA/2) / sumA)
				avgB = uint8((sumB + sumA/2) / sumA)
			}

			for y := by; y < yEnd; y++ {
				rowOff := (y-bounds.Min.Y)*stride + (bx-bounds.Min.X)*4
				for x := bx; x < xEnd; x++ {
					pix[rowOff+0] = avgR
					pix[rowOff+1] = avgG
					pix[rowOff+2] = avgB
					pix[rowOff+3] = avgA
					rowOff += 4
				}
			}
		}
	}
}

// ApplyGaussianBlur applies a separable 1D+1D Gaussian blur of the given pixel radius
// strictly to the sub-rectangle rect of img, allocating only for the affected sub-rectangle
// (via a pooled scratch slice) rather than copying the full image.
func ApplyGaussianBlur(img *image.NRGBA, rect image.Rectangle, radius float64) {
	if img == nil || radius <= 0 {
		return
	}
	bounds := img.Bounds()
	region := rect.Intersect(bounds)
	if region.Empty() {
		return
	}

	sigma := radius
	if sigma < 0.5 {
		sigma = 0.5
	}
	kRadius := int(math.Ceil(sigma * 2.5))
	if kRadius < 1 {
		kRadius = 1
	}
	if kRadius > 64 {
		kRadius = 64
	}

	weights := buildGaussianKernel16(sigma, kRadius)

	// Include vertical margin from img so top/bottom edges of region blur seamlessly.
	padMinY := region.Min.Y - kRadius
	if padMinY < bounds.Min.Y {
		padMinY = bounds.Min.Y
	}
	padMaxY := region.Max.Y + kRadius
	if padMaxY > bounds.Max.Y {
		padMaxY = bounds.Max.Y
	}

	w := region.Dx()
	padH := padMaxY - padMinY
	needed := w * padH * 4

	bufPtr := blurBufPool.Get().(*[]byte)
	if cap(*bufPtr) < needed {
		*bufPtr = make([]byte, needed)
	}
	tmp := (*bufPtr)[:needed]
	defer blurBufPool.Put(bufPtr)

	pix := img.Pix
	stride := img.Stride
	minX := bounds.Min.X
	maxX := bounds.Max.X - 1
	minY := bounds.Min.Y

	// Pass 1: Horizontal 1D convolution from img into tmp (covering [padMinY, padMaxY) x [region.Min.X, region.Max.X)).
	// Fast path interior X pixels where x-kRadius >= minX && x+kRadius <= maxX without per-tap clamping.
	fastMinX := minX + kRadius
	fastMaxX := maxX - kRadius
	for y := padMinY; y < padMaxY; y++ {
		imgRowBase := (y - minY) * stride
		tmpRowBase := (y - padMinY) * w * 4
		for x := region.Min.X; x < region.Max.X; x++ {
			var accR, accG, accB, accA uint32
			if x >= fastMinX && x <= fastMaxX {
				off := imgRowBase + (x-kRadius-minX)*4
				for k := 0; k < len(weights); k++ {
					wt := weights[k]
					a := uint32(pix[off+3])
					if a == 255 {
						accR += uint32(pix[off+0]) * wt
						accG += uint32(pix[off+1]) * wt
						accB += uint32(pix[off+2]) * wt
						accA += 255 * wt
					} else if a > 0 {
						accR += ((uint32(pix[off+0])*a + 127) / 255) * wt
						accG += ((uint32(pix[off+1])*a + 127) / 255) * wt
						accB += ((uint32(pix[off+2])*a + 127) / 255) * wt
						accA += a * wt
					}
					off += 4
				}
			} else {
				for k := -kRadius; k <= kRadius; k++ {
					sx := x + k
					if sx < minX {
						sx = minX
					} else if sx > maxX {
						sx = maxX
					}
					off := imgRowBase + (sx-minX)*4
					wt := weights[k+kRadius]
					a := uint32(pix[off+3])
					if a == 255 {
						accR += uint32(pix[off+0]) * wt
						accG += uint32(pix[off+1]) * wt
						accB += uint32(pix[off+2]) * wt
						accA += 255 * wt
					} else if a > 0 {
						accR += ((uint32(pix[off+0])*a + 127) / 255) * wt
						accG += ((uint32(pix[off+1])*a + 127) / 255) * wt
						accB += ((uint32(pix[off+2])*a + 127) / 255) * wt
						accA += a * wt
					}
				}
			}
			dstOff := tmpRowBase + (x-region.Min.X)*4
			tmp[dstOff+0] = uint8((accR + 32768) >> 16)
			tmp[dstOff+1] = uint8((accG + 32768) >> 16)
			tmp[dstOff+2] = uint8((accB + 32768) >> 16)
			tmp[dstOff+3] = uint8((accA + 32768) >> 16)
		}
	}

	// Pass 2: Vertical 1D convolution from tmp back into img (strictly within region).
	tmpStride := w * 4
	maxTmpY := padH - 1
	for y := region.Min.Y; y < region.Max.Y; y++ {
		imgRowBase := (y - minY) * stride
		tyCenter := y - padMinY
		for x := 0; x < w; x++ {
			var accR, accG, accB, accA uint32
			colOff := x * 4
			for k := -kRadius; k <= kRadius; k++ {
				sy := tyCenter + k
				if sy < 0 {
					sy = 0
				} else if sy > maxTmpY {
					sy = maxTmpY
				}
				off := sy*tmpStride + colOff
				wt := weights[k+kRadius]
				accR += uint32(tmp[off+0]) * wt
				accG += uint32(tmp[off+1]) * wt
				accB += uint32(tmp[off+2]) * wt
				accA += uint32(tmp[off+3]) * wt
			}
			outA := (accA + 32768) >> 16
			outR := (accR + 32768) >> 16
			outG := (accG + 32768) >> 16
			outB := (accB + 32768) >> 16
			if outA > 0 && outA < 255 {
				outR = (outR*255 + outA/2) / outA
				outG = (outG*255 + outA/2) / outA
				outB = (outB*255 + outA/2) / outA
				if outR > 255 {
					outR = 255
				}
				if outG > 255 {
					outG = 255
				}
				if outB > 255 {
					outB = 255
				}
			}
			dstOff := imgRowBase + (region.Min.X-minX+x)*4
			pix[dstOff+0] = uint8(outR)
			pix[dstOff+1] = uint8(outG)
			pix[dstOff+2] = uint8(outB)
			pix[dstOff+3] = uint8(outA)
		}
	}
}

func buildGaussianKernel16(sigma float64, kRadius int) []uint32 {
	n := 2*kRadius + 1
	f := make([]float64, n)
	inv2s2 := 1.0 / (2.0 * sigma * sigma)
	sum := 0.0
	for k := -kRadius; k <= kRadius; k++ {
		v := math.Exp(-float64(k*k) * inv2s2)
		f[k+kRadius] = v
		sum += v
	}
	w := make([]uint32, n)
	total := uint32(0)
	for i := 0; i < n; i++ {
		val := uint32(math.Round((f[i] / sum) * 65536.0))
		w[i] = val
		total += val
	}
	// Adjust center tap so weights sum to exactly 65536 (prevents brightness drift).
	if total != 65536 {
		diff := int32(65536) - int32(total)
		w[kRadius] = uint32(int32(w[kRadius]) + diff)
	}
	return w
}
