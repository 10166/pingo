package annotate

import (
	"bytes"
	"container/heap"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"math/bits"
)

const (
	vp8lMagic             = 0x2f
	vp8lColorCacheMul     = 0x1e35a7bd
	vp8lDefaultCCBits     = 6
	vp8lNumLiteralCodes   = 256
	vp8lNumLengthCodes    = 24
	vp8lNumDistanceCodes  = 40
	vp8lMaxCodeLength     = 15
	vp8lMaxMetaCodeLength = 7
	vp8lMaxLZ77Length     = 4096
	vp8lMaxLZ77Dist       = 1048456 // max linear distance so dist+120 fits in 40 distance codes
)

var vp8lCodeLengthOrder = [19]uint8{
	17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
}

type bitWriter struct {
	buf   bytes.Buffer
	acc   uint64
	nBits uint32
}

func (bw *bitWriter) writeBits(val uint32, n uint32) {
	if n == 0 {
		return
	}
	bw.acc |= uint64(val&((1<<n)-1)) << bw.nBits
	bw.nBits += n
	for bw.nBits >= 8 {
		bw.buf.WriteByte(byte(bw.acc))
		bw.acc >>= 8
		bw.nBits -= 8
	}
}

func (bw *bitWriter) writeReversedBits(code uint32, n uint32) {
	for i := int32(n) - 1; i >= 0; i-- {
		bw.writeBits((code>>uint32(i))&1, 1)
	}
}

func (bw *bitWriter) flush() []byte {
	if bw.nBits > 0 {
		bw.buf.WriteByte(byte(bw.acc))
		bw.acc = 0
		bw.nBits = 0
	}
	return bw.buf.Bytes()
}

type vp8lTokenKind uint8

const (
	tokenLiteral vp8lTokenKind = iota
	tokenColorCache
	tokenLZ77
)

type vp8lToken struct {
	kind   vp8lTokenKind
	r      uint8
	g      uint8
	b      uint8
	a      uint8
	ccIdx  uint16
	lenSym uint8
	lenExB uint8
	lenExV uint16
	dstSym uint8
	dstExB uint8
	dstExV uint32
}

// EncodeWebP encodes img as a lossless VP8L WebP image in a RIFF/WEBP container.
// Pure Go (CGO_ENABLED=0), preserving full 8-bit R, G, B, and Alpha channels.
func EncodeWebP(w io.Writer, img image.Image) error {
	if img == nil {
		return errors.New("webp: nil image")
	}
	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	if width <= 0 || height <= 0 {
		return errors.New("webp: empty image")
	}
	if width > 16384 || height > 16384 {
		return errors.New("webp: image dimensions exceed VP8L 16384x16384 limit")
	}

	pix, hasAlpha := extractNRGBAPixels(img)

	// Apply SubtractGreen transform (reversible modulo 256) to decorrelate RGB channels.
	for i := 0; i < len(pix); i += 4 {
		g := pix[i+1]
		pix[i+0] -= g
		pix[i+2] -= g
	}

	ccBits := uint32(vp8lDefaultCCBits)
	if width*height < 64 {
		ccBits = 0
	}
	tokens := tokenizeVP8L(pix, width, height, ccBits)

	var bw bitWriter
	// VP8L 5-byte header (40 bits).
	bw.writeBits(vp8lMagic, 8)
	bw.writeBits(uint32(width-1), 14)
	bw.writeBits(uint32(height-1), 14)
	if hasAlpha {
		bw.writeBits(1, 1)
	} else {
		bw.writeBits(0, 1)
	}
	bw.writeBits(0, 3) // version = 0

	// Transforms: SubtractGreen (type 2), then no more transforms.
	bw.writeBits(1, 1) // transform present
	bw.writeBits(2, 2) // transformTypeSubtractGreen
	bw.writeBits(0, 1) // end of transforms

	// Color cache header.
	if ccBits > 0 {
		bw.writeBits(1, 1)
		bw.writeBits(ccBits, 4)
	} else {
		bw.writeBits(0, 1)
	}

	// Single Huffman group (useMeta = 0).
	bw.writeBits(0, 1)

	greenAlphaSize := vp8lNumLiteralCodes + vp8lNumLengthCodes
	if ccBits > 0 {
		greenAlphaSize += 1 << ccBits
	}

	var (
		freqGreen = make([]uint32, greenAlphaSize)
		freqRed   = make([]uint32, vp8lNumLiteralCodes)
		freqBlue  = make([]uint32, vp8lNumLiteralCodes)
		freqAlpha = make([]uint32, vp8lNumLiteralCodes)
		freqDist  = make([]uint32, vp8lNumDistanceCodes)
	)

	for i := range tokens {
		tok := &tokens[i]
		switch tok.kind {
		case tokenLiteral:
			freqGreen[tok.g]++
			freqRed[tok.r]++
			freqBlue[tok.b]++
			freqAlpha[tok.a]++
		case tokenColorCache:
			freqGreen[vp8lNumLiteralCodes+vp8lNumLengthCodes+int(tok.ccIdx)]++
		case tokenLZ77:
			freqGreen[vp8lNumLiteralCodes+int(tok.lenSym)]++
			freqDist[tok.dstSym]++
		}
	}

	hGreen := buildAndWriteHuffmanTree(&bw, freqGreen)
	hRed := buildAndWriteHuffmanTree(&bw, freqRed)
	hBlue := buildAndWriteHuffmanTree(&bw, freqBlue)
	hAlpha := buildAndWriteHuffmanTree(&bw, freqAlpha)
	hDist := buildAndWriteHuffmanTree(&bw, freqDist)

	for i := range tokens {
		tok := &tokens[i]
		switch tok.kind {
		case tokenLiteral:
			hGreen.writeSymbol(&bw, uint32(tok.g))
			hRed.writeSymbol(&bw, uint32(tok.r))
			hBlue.writeSymbol(&bw, uint32(tok.b))
			hAlpha.writeSymbol(&bw, uint32(tok.a))
		case tokenColorCache:
			hGreen.writeSymbol(&bw, uint32(vp8lNumLiteralCodes+vp8lNumLengthCodes)+uint32(tok.ccIdx))
		case tokenLZ77:
			hGreen.writeSymbol(&bw, uint32(vp8lNumLiteralCodes)+uint32(tok.lenSym))
			if tok.lenExB > 0 {
				bw.writeBits(uint32(tok.lenExV), uint32(tok.lenExB))
			}
			hDist.writeSymbol(&bw, uint32(tok.dstSym))
			if tok.dstExB > 0 {
				bw.writeBits(tok.dstExV, uint32(tok.dstExB))
			}
		}
	}

	vp8lData := bw.flush()
	return writeRIFFVP8L(w, vp8lData)
}

func writeRIFFVP8L(w io.Writer, vp8lData []byte) error {
	chunkLen := uint32(len(vp8lData))
	paddedLen := chunkLen
	if chunkLen&1 != 0 {
		paddedLen++
	}
	riffSize := 4 + 4 + 4 + paddedLen // "WEBP" + "VP8L" + chunkLen + padded payload

	var hdr [20]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], riffSize)
	copy(hdr[8:12], "WEBP")
	copy(hdr[12:16], "VP8L")
	binary.LittleEndian.PutUint32(hdr[16:20], chunkLen)

	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if _, err := w.Write(vp8lData); err != nil {
		return err
	}
	if chunkLen&1 != 0 {
		if _, err := w.Write([]byte{0}); err != nil {
			return err
		}
	}
	return nil
}

func extractNRGBAPixels(img image.Image) (pix []byte, hasAlpha bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	pix = make([]byte, 4*w*h)

	switch src := img.(type) {
	case *image.NRGBA:
		rowBytes := w * 4
		for y := 0; y < h; y++ {
			sOff := y * src.Stride
			dOff := y * rowBytes
			copy(pix[dOff:dOff+rowBytes], src.Pix[sOff:sOff+rowBytes])
			for x := 0; x < rowBytes; x += 4 {
				if pix[dOff+x+3] != 255 {
					hasAlpha = true
				}
			}
		}
		return pix, hasAlpha

	case *image.RGBA:
		for y := 0; y < h; y++ {
			sOff := y * src.Stride
			dOff := y * w * 4
			for x := 0; x < w; x++ {
				a := src.Pix[sOff+3]
				if a == 255 {
					pix[dOff+0] = src.Pix[sOff+0]
					pix[dOff+1] = src.Pix[sOff+1]
					pix[dOff+2] = src.Pix[sOff+2]
					pix[dOff+3] = 255
				} else if a == 0 {
					hasAlpha = true
				} else {
					hasAlpha = true
					r := (uint32(src.Pix[sOff+0])*255 + uint32(a)/2) / uint32(a)
					g := (uint32(src.Pix[sOff+1])*255 + uint32(a)/2) / uint32(a)
					bl := (uint32(src.Pix[sOff+2])*255 + uint32(a)/2) / uint32(a)
					if r > 255 {
						r = 255
					}
					if g > 255 {
						g = 255
					}
					if bl > 255 {
						bl = 255
					}
					pix[dOff+0] = uint8(r)
					pix[dOff+1] = uint8(g)
					pix[dOff+2] = uint8(bl)
					pix[dOff+3] = a
				}
				sOff += 4
				dOff += 4
			}
		}
		return pix, hasAlpha

	default:
		idx := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
				pix[idx+0] = c.R
				pix[idx+1] = c.G
				pix[idx+2] = c.B
				pix[idx+3] = c.A
				if c.A != 255 {
					hasAlpha = true
				}
				idx += 4
			}
		}
		return pix, hasAlpha
	}
}

func pixelARGB(pix []byte, pIdx int) uint32 {
	off := pIdx * 4
	return uint32(pix[off+0])<<16 |
		uint32(pix[off+1])<<8 |
		uint32(pix[off+2]) |
		uint32(pix[off+3])<<24
}

func encodeLZ77Param(val uint32) (sym uint8, extraBits uint8, extraVal uint32) {
	if val <= 4 {
		return uint8(val - 1), 0, 0
	}
	v := val - 1
	msb := uint8(bits.Len32(v) - 1)
	exB := msb - 1
	secondBit := uint8((v >> exB) & 1)
	sym = 2*exB + 2 + secondBit
	extraVal = v & ((1 << exB) - 1)
	return sym, exB, extraVal
}

func encodeDistanceCode(dist int, width int) uint32 {
	if dist == width {
		return 1 // distanceMapTable[0] == 0x18 (yOffset=1, xOffset=0)
	}
	if dist == 1 {
		return 2 // distanceMapTable[1] == 0x07 (yOffset=0, xOffset=1)
	}
	return uint32(dist + 120)
}

func tokenizeVP8L(pix []byte, width, height int, ccBits uint32) []vp8lToken {
	nPix := width * height
	tokens := make([]vp8lToken, 0, nPix/4+16)

	var ccEntries []uint32
	var ccShift uint32
	cachedIdx := 0
	if ccBits > 0 {
		ccEntries = make([]uint32, 1<<ccBits)
		ccShift = 32 - ccBits
	}

	const hashSize = 1 << 15
	const hashMask = hashSize - 1
	lastSeen := make([]int32, hashSize)
	for i := range lastSeen {
		lastSeen[i] = -1
	}

	pos := 0
	for pos < nPix {
		curARGB := pixelARGB(pix, pos)

		bestLen := 0
		bestDist := 0

		// Check candidate distances: 1 (horizontal run), width (row above), and hash table hit.
		maxLen := nPix - pos
		if maxLen > vp8lMaxLZ77Length {
			maxLen = vp8lMaxLZ77Length
		}

		tryCandidate := func(candPos int) {
			if candPos < 0 || candPos >= pos {
				return
			}
			dist := pos - candPos
			if dist < 1 || dist > vp8lMaxLZ77Dist {
				return
			}
			l := 0
			for l < maxLen && pixelARGB(pix, candPos+l) == pixelARGB(pix, pos+l) {
				l++
			}
			if l > bestLen {
				bestLen = l
				bestDist = dist
			}
		}

		if maxLen >= 2 {
			if pos >= 1 {
				tryCandidate(pos - 1)
			}
			if bestLen < 8 && pos >= width {
				tryCandidate(pos - width)
			}
			if bestLen < 16 && pos+1 < nPix {
				pairHash := ((curARGB * 0x9e3779b1) ^ (pixelARGB(pix, pos+1) * 0x85ebca77)) >> 17 & hashMask
				tryCandidate(int(lastSeen[pairHash]))
			}
		}

		if pos+1 < nPix {
			pairHash := ((curARGB * 0x9e3779b1) ^ (pixelARGB(pix, pos+1) * 0x85ebca77)) >> 17 & hashMask
			lastSeen[pairHash] = int32(pos)
		}

		if bestLen >= 2 {
			lenSym, lenExB, lenExV := encodeLZ77Param(uint32(bestLen))
			distCode := encodeDistanceCode(bestDist, width)
			dstSym, dstExB, dstExV := encodeLZ77Param(distCode)
			tokens = append(tokens, vp8lToken{
				kind:   tokenLZ77,
				lenSym: lenSym,
				lenExB: lenExB,
				lenExV: uint16(lenExV),
				dstSym: dstSym,
				dstExB: dstExB,
				dstExV: dstExV,
			})
			// Populate hash entries for skipped pixels for better subsequent matches.
			limit := pos + bestLen
			if limit >= nPix {
				limit = nPix - 1
			}
			for p := pos + 1; p < limit; p++ {
				h := ((pixelARGB(pix, p) * 0x9e3779b1) ^ (pixelARGB(pix, p+1) * 0x85ebca77)) >> 17 & hashMask
				lastSeen[h] = int32(p)
			}
			pos += bestLen
			continue
		}

		// Try color cache lookup (flush pending pixels into cache first, matching vp8l decoder).
		if ccBits > 0 && pos > 0 {
			for ; cachedIdx < pos; cachedIdx++ {
				a := pixelARGB(pix, cachedIdx)
				ccEntries[(a*vp8lColorCacheMul)>>ccShift] = a
			}
			ccIdx := (curARGB * vp8lColorCacheMul) >> ccShift
			if ccEntries[ccIdx] == curARGB {
				tokens = append(tokens, vp8lToken{
					kind:  tokenColorCache,
					ccIdx: uint16(ccIdx),
				})
				pos++
				continue
			}
		}

		off := pos * 4
		tokens = append(tokens, vp8lToken{
			kind: tokenLiteral,
			r:    pix[off+0],
			g:    pix[off+1],
			b:    pix[off+2],
			a:    pix[off+3],
		})
		pos++
	}

	return tokens
}

type huffEnc struct {
	codes   []uint32
	lengths []uint32
}

func (h *huffEnc) writeSymbol(bw *bitWriter, sym uint32) {
	cl := h.lengths[sym]
	if cl > 0 {
		bw.writeReversedBits(h.codes[sym], cl)
	}
}

func buildAndWriteHuffmanTree(bw *bitWriter, freqs []uint32) huffEnc {
	var active []uint32
	for s, f := range freqs {
		if f > 0 {
			active = append(active, uint32(s))
		}
	}

	// Simple 1- or 2-symbol tree optimization when all symbols fit in 8 bits (< 256).
	if len(active) == 0 {
		bw.writeBits(1, 1) // useSimple
		bw.writeBits(0, 1) // nSymbols - 1 = 0
		bw.writeBits(0, 1) // firstSymbolLengthCode = 0 (1 bit)
		bw.writeBits(0, 1) // symbol 0
		return huffEnc{
			codes:   make([]uint32, len(freqs)),
			lengths: make([]uint32, len(freqs)),
		}
	}

	if len(active) == 1 && active[0] < 256 {
		s0 := active[0]
		bw.writeBits(1, 1) // useSimple
		bw.writeBits(0, 1) // nSymbols - 1 = 0
		if s0 <= 1 {
			bw.writeBits(0, 1)
			bw.writeBits(s0, 1)
		} else {
			bw.writeBits(1, 1)
			bw.writeBits(s0, 8)
		}
		return huffEnc{
			codes:   make([]uint32, len(freqs)),
			lengths: make([]uint32, len(freqs)),
		}
	}

	if len(active) == 2 && active[0] < 256 && active[1] < 256 {
		s0, s1 := active[0], active[1]
		bw.writeBits(1, 1) // useSimple
		bw.writeBits(1, 1) // nSymbols - 1 = 1 (2 symbols)
		if s0 <= 1 {
			bw.writeBits(0, 1)
			bw.writeBits(s0, 1)
		} else {
			bw.writeBits(1, 1)
			bw.writeBits(s0, 8)
		}
		bw.writeBits(s1, 8)
		codes := make([]uint32, len(freqs))
		lengths := make([]uint32, len(freqs))
		codes[s0] = 0
		lengths[s0] = 1
		codes[s1] = 1
		lengths[s1] = 1
		return huffEnc{codes: codes, lengths: lengths}
	}

	// General canonical Huffman tree.
	lengths := buildLimitedCodeLengths(freqs, vp8lMaxCodeLength)
	codes := canonicalCodesFromLengths(lengths)

	bw.writeBits(0, 1) // useSimple = 0

	// If single active symbol (>= 256), its code length is 0 in vp8l; non-zero length in codeLengths
	// must be 1 for decodeCodeLengths so nSymbols == 1 triggers trivial tree in decoder.
	if len(active) == 1 {
		lengths[active[0]] = 1
	}

	writeCodeLengthsTree(bw, lengths)

	if len(active) == 1 {
		lengths[active[0]] = 0
	}
	return huffEnc{codes: codes, lengths: lengths}
}

func writeCodeLengthsTree(bw *bitWriter, codeLengths []uint32) {
	// Trim trailing zeroes so we can stop early via useLength = 1 (maxSymbol = len(rle)).
	lastNonZero := len(codeLengths) - 1
	for lastNonZero > 0 && codeLengths[lastNonZero] == 0 {
		lastNonZero--
	}
	encodedLen := lastNonZero + 1

	type rleToken struct {
		sym   uint8
		exB   uint8
		exVal uint8
	}
	encodeRLE := func(limit int) ([]rleToken, [19]uint32) {
		var rle []rleToken
		var freqRLE [19]uint32
		prevNonZero := uint32(8)
		for i := 0; i < limit; {
			cl := codeLengths[i]
			if cl == 0 {
				run := 1
				for i+run < limit && codeLengths[i+run] == 0 && run < 138 {
					run++
				}
				if run >= 11 {
					rle = append(rle, rleToken{sym: 18, exB: 7, exVal: uint8(run - 11)})
					freqRLE[18]++
					i += run
					continue
				}
				if run >= 3 {
					rle = append(rle, rleToken{sym: 17, exB: 3, exVal: uint8(run - 3)})
					freqRLE[17]++
					i += run
					continue
				}
				for k := 0; k < run; k++ {
					rle = append(rle, rleToken{sym: 0})
					freqRLE[0]++
				}
				i += run
				continue
			}

			rle = append(rle, rleToken{sym: uint8(cl)})
			freqRLE[cl]++
			prevNonZero = cl
			i++

			for i < limit && codeLengths[i] == prevNonZero {
				run := 1
				for i+run < limit && codeLengths[i+run] == prevNonZero && run < 6 {
					run++
				}
				if run >= 3 {
					rle = append(rle, rleToken{sym: 16, exB: 2, exVal: uint8(run - 3)})
					freqRLE[16]++
					i += run
				} else {
					break
				}
			}
		}
		return rle, freqRLE
	}

	useLength := encodedLen < len(codeLengths)
	rle, freqRLE := encodeRLE(encodedLen)
	if useLength && len(rle) < 2 {
		// maxSymbol = ms + 2 requires at least 2 RLE tokens; fall back to full table.
		useLength = false
		rle, freqRLE = encodeRLE(len(codeLengths))
	}

	clCodeLengths := buildLimitedCodeLengths(freqRLE[:], vp8lMaxMetaCodeLength)
	clCodes := canonicalCodesFromLengths(clCodeLengths)
	nActiveCL := 0
	singleCL := -1
	for s, l := range clCodeLengths {
		if l > 0 {
			nActiveCL++
			singleCL = s
		}
	}
	if nActiveCL == 1 && singleCL >= 0 {
		clCodes[singleCL] = 0
	}

	nCodes := 4
	for i := len(vp8lCodeLengthOrder) - 1; i >= 4; i-- {
		if clCodeLengths[vp8lCodeLengthOrder[i]] != 0 {
			nCodes = i + 1
			break
		}
	}
	bw.writeBits(uint32(nCodes-4), 4)
	for i := 0; i < nCodes; i++ {
		bw.writeBits(clCodeLengths[vp8lCodeLengthOrder[i]], 3)
	}

	// Write useLength = 1 with maxSymbol = len(rle) (encoded as len(rle) - 2).
	if useLength {
		ms := uint32(len(rle) - 2)
		n := uint32(0)
		for ms >= (1 << (2 + 2*n)) {
			n++
		}
		bw.writeBits(1, 1) // useLength = 1
		bw.writeBits(n, 3)
		bw.writeBits(ms, 2+2*n)
	} else {
		bw.writeBits(0, 1) // useLength = 0
	}

	for _, tok := range rle {
		if nActiveCL > 1 {
			bw.writeReversedBits(clCodes[tok.sym], clCodeLengths[tok.sym])
		}
		if tok.exB > 0 {
			bw.writeBits(uint32(tok.exVal), uint32(tok.exB))
		}
	}
}

type huffNode struct {
	freq  uint64
	sym   int32
	left  int32
	right int32
}

type huffHeap []int32

type huffBuilder struct {
	nodes []huffNode
	heap  huffHeap
}

func (b *huffBuilder) Len() int { return len(b.heap) }
func (b *huffBuilder) Less(i, j int) bool {
	ni, nj := &b.nodes[b.heap[i]], &b.nodes[b.heap[j]]
	if ni.freq != nj.freq {
		return ni.freq < nj.freq
	}
	return b.heap[i] < b.heap[j]
}
func (b *huffBuilder) Swap(i, j int) { b.heap[i], b.heap[j] = b.heap[j], b.heap[i] }
func (b *huffBuilder) Push(x any)    { b.heap = append(b.heap, x.(int32)) }
func (b *huffBuilder) Pop() any {
	n := len(b.heap)
	x := b.heap[n-1]
	b.heap = b.heap[:n-1]
	return x
}

func buildRawCodeLengths(freqs []uint32, minFloor uint64) ([]uint32, uint32) {
	lengths := make([]uint32, len(freqs))
	var b huffBuilder
	b.nodes = make([]huffNode, 0, len(freqs)*2)

	nActive := 0
	lastSym := 0
	for sym, f := range freqs {
		if f == 0 {
			continue
		}
		nActive++
		lastSym = sym
		w := uint64(f)
		if w < minFloor {
			w = minFloor
		}
		idx := int32(len(b.nodes))
		b.nodes = append(b.nodes, huffNode{freq: w, sym: int32(sym), left: -1, right: -1})
		b.heap = append(b.heap, idx)
	}
	if nActive == 0 {
		return lengths, 0
	}
	if nActive == 1 {
		lengths[lastSym] = 1
		return lengths, 1
	}

	heap.Init(&b)
	for b.Len() > 1 {
		i1 := heap.Pop(&b).(int32)
		i2 := heap.Pop(&b).(int32)
		parent := int32(len(b.nodes))
		b.nodes = append(b.nodes, huffNode{
			freq:  b.nodes[i1].freq + b.nodes[i2].freq,
			sym:   -1,
			left:  i1,
			right: i2,
		})
		heap.Push(&b, parent)
	}

	root := heap.Pop(&b).(int32)
	maxLen := uint32(0)
	type stackEntry struct {
		node  int32
		depth uint32
	}
	stack := make([]stackEntry, 0, 64)
	stack = append(stack, stackEntry{node: root, depth: 0})
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		nd := &b.nodes[cur.node]
		if nd.sym >= 0 {
			lengths[nd.sym] = cur.depth
			if cur.depth > maxLen {
				maxLen = cur.depth
			}
			continue
		}
		stack = append(stack, stackEntry{node: nd.left, depth: cur.depth + 1})
		stack = append(stack, stackEntry{node: nd.right, depth: cur.depth + 1})
	}
	return lengths, maxLen
}

func buildLimitedCodeLengths(freqs []uint32, maxAllowed uint32) []uint32 {
	lengths, maxLen := buildRawCodeLengths(freqs, 1)
	if maxLen <= maxAllowed {
		return lengths
	}

	// Raise minimum frequency floor until resulting Huffman tree fits within maxAllowed bits.
	var maxF uint64
	for _, f := range freqs {
		if uint64(f) > maxF {
			maxF = uint64(f)
		}
	}
	lo := uint64(2)
	hi := maxF + 1
	best := lengths
	for lo <= hi {
		mid := lo + (hi-lo)/2
		cand, cMax := buildRawCodeLengths(freqs, mid)
		if cMax <= maxAllowed {
			best = cand
			if mid == 0 {
				break
			}
			hi = mid - 1
		} else {
			lo = mid + 1
		}
	}
	return best
}

func canonicalCodesFromLengths(lengths []uint32) []uint32 {
	maxCL := uint32(0)
	for _, cl := range lengths {
		if cl > maxCL {
			maxCL = cl
		}
	}
	codes := make([]uint32, len(lengths))
	if maxCL == 0 {
		return codes
	}
	hist := make([]uint32, maxCL+1)
	for _, cl := range lengths {
		if cl > 0 {
			hist[cl]++
		}
	}
	nextCode := make([]uint32, maxCL+1)
	curr := uint32(0)
	for cl := uint32(1); cl <= maxCL; cl++ {
		curr = (curr + hist[cl-1]) << 1
		nextCode[cl] = curr
	}
	for sym, cl := range lengths {
		if cl > 0 {
			codes[sym] = nextCode[cl]
			nextCode[cl]++
		}
	}
	return codes
}
