package ocr

import (
	"math"
	"sort"
	"strings"

	"github.com/10166/pingo/internal/core"
)

// TextSelection holds the normalized highlight rectangles and extracted text
// produced by an interactive drag or hit-test inside a Pixel Pin.
type TextSelection struct {
	Rects  []core.NormalizedRect
	Text   string
	Blocks []core.OCRBlock
}

// PinTextSelector provides on-demand hit-testing and sub-block character-interpolated
// drag text selection over an OCRResult in normalized [0..1] top-left coordinates.
type PinTextSelector struct {
	lines  []selectorLine
	blocks []selectorBlock
}

type selectorBlock struct {
	block      core.OCRBlock
	lineIdx    int
	globalIdx  int
	runes      []rune
	cumWeights []float64
	totalW     float64
}

type selectorLine struct {
	y         float64
	bottom    float64
	centerY   float64
	minX      float64
	maxX      float64
	blockIdxs []int // indices into PinTextSelector.blocks
	regionIdx int
}

type textCursor struct {
	blockIdx int
	runeIdx  int
}

// NewPinTextSelector constructs a selector indexed in canonical reading order.
func NewPinTextSelector(res *core.OCRResult) *PinTextSelector {
	sel := &PinTextSelector{}
	if res == nil || len(res.Blocks) == 0 {
		return sel
	}
	cleaned := cleanBlocks(res.Blocks)
	if len(cleaned) == 0 {
		return sel
	}

	regions := splitRegions(cleaned)
	for regIdx, reg := range regions {
		lines := clusterLines(reg)
		for _, ln := range lines {
			lineIdx := len(sel.lines)
			sl := selectorLine{
				y:         ln.y,
				bottom:    ln.bottom,
				centerY:   ln.centerY,
				minX:      ln.x,
				maxX:      ln.right,
				regionIdx: regIdx,
			}
			for _, b := range ln.blocks {
				runes := []rune(strings.TrimRight(b.Text, "\r\n"))
				if len(runes) == 0 {
					continue
				}
				cum := make([]float64, len(runes)+1)
				for k, r := range runes {
					w := 1.0
					if isCJK(r) {
						w = 1.8
					}
					cum[k+1] = cum[k] + w
				}
				gIdx := len(sel.blocks)
				sel.blocks = append(sel.blocks, selectorBlock{
					block:      b,
					lineIdx:    lineIdx,
					globalIdx:  gIdx,
					runes:      runes,
					cumWeights: cum,
					totalW:     cum[len(runes)],
				})
				sl.blockIdxs = append(sl.blockIdxs, gIdx)
			}
			if len(sl.blockIdxs) > 0 {
				sel.lines = append(sel.lines, sl)
			}
		}
	}
	return sel
}

// HasText reports whether the selector has any indexed text blocks.
func (s *PinTextSelector) HasText() bool {
	return s != nil && len(s.blocks) > 0
}

// SelectAll selects all indexed text blocks in canonical reading order.
func (s *PinTextSelector) SelectAll() TextSelection {
	if s == nil || len(s.blocks) == 0 {
		return TextSelection{}
	}
	return s.SelectRange(0, 0, 1, 1)
}

// HitTest returns the OCRBlock containing the normalized point (x, y) in [0..1].
func (s *PinTextSelector) HitTest(x, y float64) (core.OCRBlock, bool) {
	if s == nil || len(s.blocks) == 0 {
		return core.OCRBlock{}, false
	}
	for _, sb := range s.blocks {
		b := sb.block.Box
		if x >= b.X && x <= b.X+b.W && y >= b.Y && y <= b.Y+b.H {
			return sb.block, true
		}
	}
	return core.OCRBlock{}, false
}

// HitTestRect returns all OCRBlocks intersecting the given normalized rectangle in reading order.
func (s *PinTextSelector) HitTestRect(r core.NormalizedRect) []core.OCRBlock {
	if s == nil || len(s.blocks) == 0 || r.W <= 0 || r.H <= 0 {
		return nil
	}
	var out []core.OCRBlock
	for _, sb := range s.blocks {
		if rectsOverlap(sb.block.Box, r) {
			out = append(out, sb.block)
		}
	}
	return out
}

// SelectRange computes highlighted normalized rectangles (with rune-level sub-range
// interpolation inside blocks) and extracted reading-order text between drag points
// (startX, startY) and (endX, endY) in [0..1].
func (s *PinTextSelector) SelectRange(startX, startY, endX, endY float64) TextSelection {
	if s == nil || len(s.blocks) == 0 {
		return TextSelection{}
	}

	sx := clamp01(startX)
	sy := clamp01(startY)
	ex := clamp01(endX)
	ey := clamp01(endY)

	// If drag is a tiny click with no block hit, return empty selection.
	if math.Hypot(ex-sx, ey-sy) < 1e-4 {
		if _, ok := s.HitTest(sx, sy); !ok {
			return TextSelection{}
		}
	}

	// Check if drag is completely outside vertical span of all lines.
	minY, maxY := s.verticalBounds()
	dragMinY := math.Min(sy, ey)
	dragMaxY := math.Max(sy, ey)
	if dragMaxY < minY || dragMinY > maxY {
		return TextSelection{}
	}

	c1 := s.cursorForPoint(sx, sy)
	c2 := s.cursorForPoint(ex, ey)

	// Normalize direction so c1 <= c2 in reading order.
	if c2.blockIdx < c1.blockIdx || (c2.blockIdx == c1.blockIdx && c2.runeIdx < c1.runeIdx) {
		c1, c2 = c2, c1
		sx, ex = ex, sx
		sy, ey = ey, sy
	}

	// Guard against horizontal drags completely outside text on a single line.
	l1 := s.blocks[c1.blockIdx].lineIdx
	l2 := s.blocks[c2.blockIdx].lineIdx
	if l1 == l2 {
		ln := s.lines[l1]
		dragMinX := math.Min(sx, ex)
		dragMaxX := math.Max(sx, ex)
		if dragMaxX < ln.minX || dragMinX > ln.maxX {
			return TextSelection{}
		}
		// Also if vertical band doesn't overlap the line at all.
		if dragMaxY < ln.y || dragMinY > ln.bottom {
			return TextSelection{}
		}
	}

	var rects []core.NormalizedRect
	var blocks []core.OCRBlock
	var lineTexts []string
	curLineIdx := -1
	var curLineBuf strings.Builder
	var prevLineLastBlock *selectorBlock

	for bi := c1.blockIdx; bi <= c2.blockIdx; bi++ {
		sb := s.blocks[bi]
		rStart := 0
		rEnd := len(sb.runes)
		if bi == c1.blockIdx {
			rStart = c1.runeIdx
		}
		if bi == c2.blockIdx {
			rEnd = c2.runeIdx
		}
		if rEnd <= rStart {
			continue
		}

		subText := string(sb.runes[rStart:rEnd])
		subBox := s.subBoxForRunes(sb, rStart, rEnd)

		if sb.lineIdx != curLineIdx {
			if curLineBuf.Len() > 0 {
				lineTexts = append(lineTexts, curLineBuf.String())
				curLineBuf.Reset()
			}
			curLineIdx = sb.lineIdx
			prevLineLastBlock = nil
		}

		if curLineBuf.Len() > 0 && prevLineLastBlock != nil {
			gapX := sb.block.Box.X - (prevLineLastBlock.block.Box.X + prevLineLastBlock.block.Box.W)
			sep := smartJoinSeparator(curLineBuf.String(), subText, gapX, sb.block.Box.H)
			curLineBuf.WriteString(sep)
		}
		curLineBuf.WriteString(subText)
		prevLineLastBlock = &sb

		rects = append(rects, subBox)
		blocks = append(blocks, core.OCRBlock{
			Text:       subText,
			Confidence: sb.block.Confidence,
			Box:        subBox,
		})
	}
	if curLineBuf.Len() > 0 {
		lineTexts = append(lineTexts, curLineBuf.String())
	}

	if len(rects) == 0 {
		return TextSelection{}
	}

	return TextSelection{
		Rects:  mergeSameLineRects(rects),
		Text:   strings.Join(lineTexts, "\n"),
		Blocks: blocks,
	}
}

func (s *PinTextSelector) verticalBounds() (minY, maxY float64) {
	minY = math.Inf(1)
	maxY = math.Inf(-1)
	for _, ln := range s.lines {
		if ln.y < minY {
			minY = ln.y
		}
		if ln.bottom > maxY {
			maxY = ln.bottom
		}
	}
	return minY, maxY
}

func (s *PinTextSelector) cursorForPoint(x, y float64) textCursor {
	// 1. Find candidate lines containing y vertically; if none, pick nearest line vertically
	// (preferring a region whose X span covers x if multiple regions overlap y).
	var verticalHits []int
	for i, ln := range s.lines {
		if y >= ln.y && y <= ln.bottom {
			verticalHits = append(verticalHits, i)
		}
	}

	chosenLine := -1
	if len(verticalHits) == 1 {
		chosenLine = verticalHits[0]
	} else if len(verticalHits) > 1 {
		// Multi-column hit at same Y: choose the line nearest to x horizontally.
		bestDist := math.Inf(1)
		for _, idx := range verticalHits {
			d := horizDistToRange(x, s.lines[idx].minX, s.lines[idx].maxX)
			if d < bestDist {
				bestDist = d
				chosenLine = idx
			}
		}
	} else {
		// Not directly inside any line vertically: pick closest line, preferring matching column.
		bestScore := math.Inf(1)
		for i, ln := range s.lines {
			dy := vertDistToRange(y, ln.y, ln.bottom)
			dx := horizDistToRange(x, ln.minX, ln.maxX)
			score := dy*4.0 + dx
			if score < bestScore {
				bestScore = score
				chosenLine = i
			}
		}
	}

	ln := s.lines[chosenLine]
	firstIdx := ln.blockIdxs[0]
	lastIdx := ln.blockIdxs[len(ln.blockIdxs)-1]

	if x <= s.blocks[firstIdx].block.Box.X {
		return textCursor{blockIdx: firstIdx, runeIdx: 0}
	}
	lastBlock := s.blocks[lastIdx]
	if x >= lastBlock.block.Box.X+lastBlock.block.Box.W {
		return textCursor{blockIdx: lastIdx, runeIdx: len(lastBlock.runes)}
	}

	// Find block on this line containing or closest to x.
	bestIdx := firstIdx
	bestDx := math.Inf(1)
	for _, bIdx := range ln.blockIdxs {
		b := s.blocks[bIdx].block.Box
		if x >= b.X && x <= b.X+b.W {
			bestIdx = bIdx
			bestDx = 0
			break
		}
		dx := horizDistToRange(x, b.X, b.X+b.W)
		if dx < bestDx {
			bestDx = dx
			bestIdx = bIdx
		}
	}

	sb := s.blocks[bestIdx]
	runeIdx := runeIndexAtX(sb, x)
	return textCursor{blockIdx: bestIdx, runeIdx: runeIdx}
}

func runeIndexAtX(sb selectorBlock, x float64) int {
	n := len(sb.runes)
	if n == 0 || sb.block.Box.W <= 0 || sb.totalW <= 0 {
		return 0
	}
	frac := (x - sb.block.Box.X) / sb.block.Box.W
	if frac <= 0 {
		return 0
	}
	if frac >= 1 {
		return n
	}
	targetW := frac * sb.totalW
	// Find closest rune boundary.
	idx := sort.Search(len(sb.cumWeights), func(i int) bool {
		return sb.cumWeights[i] >= targetW
	})
	if idx <= 0 {
		return 0
	}
	if idx >= len(sb.cumWeights) {
		return n
	}
	// Snap to whichever boundary (idx-1 or idx) is closer.
	if math.Abs(targetW-sb.cumWeights[idx-1]) < math.Abs(sb.cumWeights[idx]-targetW) {
		return idx - 1
	}
	return idx
}

func (s *PinTextSelector) subBoxForRunes(sb selectorBlock, rStart, rEnd int) core.NormalizedRect {
	if rStart <= 0 && rEnd >= len(sb.runes) {
		return sb.block.Box
	}
	if sb.totalW <= 0 || sb.block.Box.W <= 0 {
		return sb.block.Box
	}
	f0 := sb.cumWeights[rStart] / sb.totalW
	f1 := sb.cumWeights[rEnd] / sb.totalW
	x0 := sb.block.Box.X + sb.block.Box.W*f0
	x1 := sb.block.Box.X + sb.block.Box.W*f1
	return core.NormalizedRect{
		X: x0,
		Y: sb.block.Box.Y,
		W: math.Max(0, x1-x0),
		H: sb.block.Box.H,
	}
}

func mergeSameLineRects(rects []core.NormalizedRect) []core.NormalizedRect {
	if len(rects) <= 1 {
		return rects
	}
	out := make([]core.NormalizedRect, 0, len(rects))
	cur := rects[0]
	for i := 1; i < len(rects); i++ {
		next := rects[i]
		// Merge if vertically aligned on the same line and horizontally close (e.g. across word space).
		minH := math.Min(cur.H, next.H)
		overlapY := math.Min(cur.Y+cur.H, next.Y+next.H) - math.Max(cur.Y, next.Y)
		gapX := next.X - (cur.X + cur.W)
		if overlapY >= 0.5*minH && gapX >= -0.02 && gapX <= math.Max(0.04, 1.5*minH) {
			y0 := math.Min(cur.Y, next.Y)
			y1 := math.Max(cur.Y+cur.H, next.Y+next.H)
			x1 := math.Max(cur.X+cur.W, next.X+next.W)
			cur = core.NormalizedRect{
				X: cur.X,
				Y: y0,
				W: x1 - cur.X,
				H: y1 - y0,
			}
			continue
		}
		out = append(out, cur)
		cur = next
	}
	out = append(out, cur)
	return out
}

func rectsOverlap(a, b core.NormalizedRect) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

func horizDistToRange(x, minX, maxX float64) float64 {
	if x < minX {
		return minX - x
	}
	if x > maxX {
		return x - maxX
	}
	return 0
}

func vertDistToRange(y, minY, maxY float64) float64 {
	if y < minY {
		return minY - y
	}
	if y > maxY {
		return y - maxY
	}
	return 0
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
