package ocr

import (
	"math"
	"sort"
	"strings"
	"unicode"

	"github.com/10166/pingo/internal/core"
)

// FormatResult formats an OCRResult according to the requested TextLayoutMode.
// If no text blocks are present, it falls back to extracted barcode payloads or FullText.
func FormatResult(res *core.OCRResult, mode core.TextLayoutMode) string {
	if res == nil {
		return ""
	}
	if len(res.Blocks) > 0 {
		if formatted := FormatBlocks(res.Blocks, mode); formatted != "" {
			return formatted
		}
	}
	if barcodes := ExtractBarcodes(res); len(barcodes) > 0 {
		return FormatBarcodes(barcodes)
	}
	return strings.TrimSpace(res.FullText)
}

// ExtractBarcodes returns non-empty barcode results sorted in canonical reading order
// (top-to-bottom, left-to-right).
func ExtractBarcodes(res *core.OCRResult) []core.BarcodeResult {
	if res == nil || len(res.Barcodes) == 0 {
		return nil
	}
	out := make([]core.BarcodeResult, 0, len(res.Barcodes))
	for _, b := range res.Barcodes {
		if strings.TrimSpace(b.Payload) == "" {
			continue
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		cyI := out[i].Box.Y + out[i].Box.H*0.5
		cyJ := out[j].Box.Y + out[j].Box.H*0.5
		tol := 0.5 * math.Min(maxPos(out[i].Box.H, 0.01), maxPos(out[j].Box.H, 0.01))
		if math.Abs(cyI-cyJ) > tol {
			return cyI < cyJ
		}
		return out[i].Box.X < out[j].Box.X
	})
	return out
}

// FormatBarcodes joins extracted barcode payloads into a clean copyable string.
// Duplicate identical payloads are deduplicated while preserving reading order.
func FormatBarcodes(barcodes []core.BarcodeResult) string {
	if len(barcodes) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(barcodes))
	parts := make([]string, 0, len(barcodes))
	for _, b := range barcodes {
		p := strings.TrimSpace(b.Payload)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		parts = append(parts, p)
	}
	return strings.Join(parts, "\n")
}

// PreferBarcodeOrText prefers decoded barcode payloads when present in res,
// otherwise formatting recognized text blocks using mode.
func PreferBarcodeOrText(res *core.OCRResult, mode core.TextLayoutMode) (text string, isBarcode bool) {
	if res == nil {
		return "", false
	}
	if barcodes := ExtractBarcodes(res); len(barcodes) > 0 {
		return FormatBarcodes(barcodes), true
	}
	return FormatResult(res, mode), false
}

// FormatBlocks clusters OCR blocks into lines and columns, preserves code/list indentation,
// and applies either smart paragraph merging or line preservation.
func FormatBlocks(blocks []core.OCRBlock, mode core.TextLayoutMode) string {
	cleaned := cleanBlocks(blocks)
	if len(cleaned) == 0 {
		return ""
	}
	regions := splitRegions(cleaned)
	parts := make([]string, 0, len(regions))
	for _, reg := range regions {
		if s := formatRegion(reg, mode); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

type textLine struct {
	blocks       []core.OCRBlock
	x            float64
	right        float64
	y            float64
	bottom       float64
	height       float64
	centerY      float64
	text         string
	trimmed      string
	indentSpaces int
	hasWideGap   bool
}

func cleanBlocks(blocks []core.OCRBlock) []core.OCRBlock {
	out := make([]core.OCRBlock, 0, len(blocks))
	for _, b := range blocks {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		if b.Box.H <= 0 {
			b.Box.H = 0.02
		}
		if b.Box.W < 0 {
			b.Box.W = 0
		}
		out = append(out, b)
	}
	return out
}

// splitRegions detects multi-column blocks (including full-width headers/footers above or below columns)
// and returns ordered block slices in canonical reading order.
func splitRegions(blocks []core.OCRBlock) [][]core.OCRBlock {
	if len(blocks) <= 1 {
		if len(blocks) == 0 {
			return nil
		}
		return [][]core.OCRBlock{blocks}
	}

	medH := medianBlockHeight(blocks)
	gutterMin := math.Max(0.045, 2.0*medH)

	// 1. Check for a direct vertical gutter across all blocks in this group.
	if splitX, ok := findVerticalGutter(blocks, gutterMin); ok {
		left, right := partitionByX(blocks, splitX)
		if isMultiColumnSplit(left, right) {
			var res [][]core.OCRBlock
			res = append(res, splitRegions(left)...)
			res = append(res, splitRegions(right)...)
			return res
		}
	}

	// 2. Check if full-width header/footer blocks prevent a global vertical gutter.
	// Find horizontal band boundaries around blocks that span across narrower blocks.
	if len(blocks) >= 5 {
		minX, maxX := horizontalExtent(blocks)
		totalW := maxX - minX
		if totalW > 0 {
			var narrow []core.OCRBlock
			for _, b := range blocks {
				if b.Box.W <= 0.58*totalW {
					narrow = append(narrow, b)
				}
			}
			if len(narrow) >= 4 {
				if splitX, ok := findVerticalGutter(narrow, gutterMin); ok {
					var above, mid, below []core.OCRBlock
					// Find blocks crossing splitX; split into bands above/crossing/below.
					crossMinY := math.Inf(1)
					crossMaxY := math.Inf(-1)
					var crossing []core.OCRBlock
					for _, b := range blocks {
						if b.Box.X < splitX && b.Box.X+b.Box.W > splitX {
							crossing = append(crossing, b)
							if b.Box.Y < crossMinY {
								crossMinY = b.Box.Y
							}
							if b.Box.Y+b.Box.H > crossMaxY {
								crossMaxY = b.Box.Y + b.Box.H
							}
						}
					}
					if len(crossing) > 0 {
						// Partition blocks strictly above the lowest top-crossing block vs strictly below highest bottom-crossing block.
						// Specifically, find the Y interval of narrow multi-column blocks that have no crossing block inside.
						colMinY, colMaxY := findUnobstructedColumnBand(blocks, crossing, splitX)
						if colMaxY > colMinY {
							for _, b := range blocks {
								cy := b.Box.Y + b.Box.H*0.5
								if cy < colMinY {
									above = append(above, b)
								} else if cy > colMaxY {
									below = append(below, b)
								} else {
									mid = append(mid, b)
								}
							}
							if len(mid) >= 4 && (len(above) > 0 || len(below) > 0) {
								if _, okMid := findVerticalGutter(mid, gutterMin); okMid {
									var res [][]core.OCRBlock
									if len(above) > 0 {
										res = append(res, splitRegions(above)...)
									}
									res = append(res, splitRegions(mid)...)
									if len(below) > 0 {
										res = append(res, splitRegions(below)...)
									}
									return res
								}
							}
						}
					}
				}
			}
		}
	}

	return [][]core.OCRBlock{blocks}
}

func findUnobstructedColumnBand(all []core.OCRBlock, crossing []core.OCRBlock, splitX float64) (float64, float64) {
	// Sort crossing blocks by Y and examine gaps between them (plus before first and after last).
	sort.Slice(crossing, func(i, j int) bool {
		return crossing[i].Box.Y < crossing[j].Box.Y
	})
	type span struct{ y0, y1 float64 }
	var candidates []span
	prevY := -1.0
	for _, c := range crossing {
		if c.Box.Y > prevY {
			candidates = append(candidates, span{prevY, c.Box.Y})
		}
		if bot := c.Box.Y + c.Box.H; bot > prevY {
			prevY = bot
		}
	}
	candidates = append(candidates, span{prevY, 2.0})

	bestCount := 0
	var bestSpan span
	for _, sp := range candidates {
		var leftCount, rightCount int
		for _, b := range all {
			cy := b.Box.Y + b.Box.H*0.5
			if cy >= sp.y0 && cy <= sp.y1 {
				if b.Box.X+b.Box.W <= splitX {
					leftCount++
				} else if b.Box.X >= splitX {
					rightCount++
				}
			}
		}
		if leftCount >= 2 && rightCount >= 2 && leftCount+rightCount > bestCount {
			bestCount = leftCount + rightCount
			bestSpan = sp
		}
	}
	if bestCount == 0 {
		return 0, 0
	}
	return bestSpan.y0, bestSpan.y1
}

func findVerticalGutter(blocks []core.OCRBlock, minGap float64) (float64, bool) {
	if len(blocks) < 2 {
		return 0, false
	}
	sorted := make([]core.OCRBlock, len(blocks))
	copy(sorted, blocks)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Box.X != sorted[j].Box.X {
			return sorted[i].Box.X < sorted[j].Box.X
		}
		return sorted[i].Box.W < sorted[j].Box.W
	})

	maxRight := sorted[0].Box.X + sorted[0].Box.W
	bestGap := 0.0
	bestMid := 0.0
	for i := 1; i < len(sorted); i++ {
		if sorted[i].Box.X > maxRight {
			gap := sorted[i].Box.X - maxRight
			if gap >= minGap && gap > bestGap {
				bestGap = gap
				bestMid = maxRight + gap*0.5
			}
		}
		if r := sorted[i].Box.X + sorted[i].Box.W; r > maxRight {
			maxRight = r
		}
	}
	return bestMid, bestGap >= minGap
}

func partitionByX(blocks []core.OCRBlock, splitX float64) (left, right []core.OCRBlock) {
	for _, b := range blocks {
		if b.Box.X+b.Box.W <= splitX {
			left = append(left, b)
		} else {
			right = append(right, b)
		}
	}
	return left, right
}

func isMultiColumnSplit(left, right []core.OCRBlock) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	leftLines := clusterLines(left)
	rightLines := clusterLines(right)
	// A single row with two horizontal segments is a table/key-value row, not multi-column prose.
	if len(leftLines) <= 1 && len(rightLines) <= 1 {
		return false
	}
	// Require vertical overlap between the two columns so vertically stacked separate sections
	// (e.g. a narrow left-aligned heading above a right-aligned signature) aren't forced into columns.
	lTop, lBot := verticalExtent(left)
	rTop, rBot := verticalExtent(right)
	overlap := math.Min(lBot, rBot) - math.Max(lTop, rTop)
	return overlap > 0
}

func horizontalExtent(blocks []core.OCRBlock) (minX, maxX float64) {
	minX = math.Inf(1)
	maxX = math.Inf(-1)
	for _, b := range blocks {
		if b.Box.X < minX {
			minX = b.Box.X
		}
		if r := b.Box.X + b.Box.W; r > maxX {
			maxX = r
		}
	}
	return minX, maxX
}

func verticalExtent(blocks []core.OCRBlock) (minY, maxY float64) {
	minY = math.Inf(1)
	maxY = math.Inf(-1)
	for _, b := range blocks {
		if b.Box.Y < minY {
			minY = b.Box.Y
		}
		if bot := b.Box.Y + b.Box.H; bot > maxY {
			maxY = bot
		}
	}
	return minY, maxY
}

func medianBlockHeight(blocks []core.OCRBlock) float64 {
	if len(blocks) == 0 {
		return 0.02
	}
	hs := make([]float64, 0, len(blocks))
	for _, b := range blocks {
		if b.Box.H > 0 {
			hs = append(hs, b.Box.H)
		}
	}
	if len(hs) == 0 {
		return 0.02
	}
	sort.Float64s(hs)
	return hs[len(hs)/2]
}

// clusterLines groups blocks into visual horizontal lines sorted top-to-bottom,
// with blocks inside each line sorted left-to-right.
func clusterLines(blocks []core.OCRBlock) []textLine {
	if len(blocks) == 0 {
		return nil
	}
	sorted := make([]core.OCRBlock, len(blocks))
	copy(sorted, blocks)
	sort.SliceStable(sorted, func(i, j int) bool {
		cyI := sorted[i].Box.Y + sorted[i].Box.H*0.5
		cyJ := sorted[j].Box.Y + sorted[j].Box.H*0.5
		if cyI != cyJ {
			return cyI < cyJ
		}
		return sorted[i].Box.X < sorted[j].Box.X
	})

	type rawLine struct {
		blocks  []core.OCRBlock
		y       float64
		bottom  float64
		sumH    float64
		centerY float64
	}

	var rawLines []rawLine
	for _, b := range sorted {
		bBot := b.Box.Y + b.Box.H
		bCenter := b.Box.Y + b.Box.H*0.5
		placed := false
		bestIdx := -1
		bestDist := math.Inf(1)

		for i := len(rawLines) - 1; i >= 0; i-- {
			rl := &rawLines[i]
			avgH := rl.sumH / float64(len(rl.blocks))
			minH := math.Min(avgH, b.Box.H)
			if minH <= 0 {
				minH = 0.01
			}
			overlap := math.Min(rl.bottom, bBot) - math.Max(rl.y, b.Box.Y)
			centerDist := math.Abs(rl.centerY - bCenter)

			if overlap >= 0.45*minH || centerDist <= 0.45*minH {
				if centerDist < bestDist {
					bestDist = centerDist
					bestIdx = i
					placed = true
				}
			}
			// Early break if well above current block
			if rl.bottom < b.Box.Y-2.0*b.Box.H {
				break
			}
		}

		if placed {
			rl := &rawLines[bestIdx]
			rl.blocks = append(rl.blocks, b)
			if b.Box.Y < rl.y {
				rl.y = b.Box.Y
			}
			if bBot > rl.bottom {
				rl.bottom = bBot
			}
			rl.sumH += b.Box.H
			rl.centerY = (rl.y + rl.bottom) * 0.5
		} else {
			rawLines = append(rawLines, rawLine{
				blocks:  []core.OCRBlock{b},
				y:       b.Box.Y,
				bottom:  bBot,
				sumH:    b.Box.H,
				centerY: bCenter,
			})
		}
	}

	lines := make([]textLine, 0, len(rawLines))
	for _, rl := range rawLines {
		sort.SliceStable(rl.blocks, func(i, j int) bool {
			return rl.blocks[i].Box.X < rl.blocks[j].Box.X
		})
		lineH := rl.sumH / float64(len(rl.blocks))
		text, wideGap := joinLineBlocks(rl.blocks, lineH)
		first := rl.blocks[0]
		last := rl.blocks[len(rl.blocks)-1]
		right := last.Box.X + last.Box.W
		for _, b := range rl.blocks {
			if r := b.Box.X + b.Box.W; r > right {
				right = r
			}
		}
		lines = append(lines, textLine{
			blocks:     rl.blocks,
			x:          first.Box.X,
			right:      right,
			y:          rl.y,
			bottom:     rl.bottom,
			height:     lineH,
			centerY:    rl.centerY,
			text:       text,
			trimmed:    strings.TrimSpace(text),
			hasWideGap: wideGap,
		})
	}

	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].y != lines[j].y {
			return lines[i].y < lines[j].y
		}
		return lines[i].x < lines[j].x
	})

	return lines
}

func estimateCharWidth(lines []textLine, avgH float64) float64 {
	var totalW float64
	var totalUnits float64
	for _, l := range lines {
		for _, b := range l.blocks {
			t := strings.TrimSpace(b.Text)
			if t == "" || b.Box.W <= 0 {
				continue
			}
			units := visualCharUnits(t)
			if units > 0 {
				totalW += b.Box.W
				totalUnits += units
			}
		}
	}
	if totalUnits > 0 && totalW > 0 {
		w := totalW / totalUnits
		if w > 0.001 {
			return w
		}
	}
	if avgH > 0 {
		return avgH * 0.55
	}
	return 0.01
}

func visualCharUnits(s string) float64 {
	var u float64
	for _, r := range s {
		if isCJK(r) {
			u += 1.8
		} else {
			u += 1.0
		}
	}
	return u
}

func joinLineBlocks(blocks []core.OCRBlock, lineH float64) (string, bool) {
	if len(blocks) == 0 {
		return "", false
	}
	if len(blocks) == 1 {
		// Preserve internal leading/trailing structure of a single block only minimally;
		// Vision blocks typically trim line edges, so TrimRight keeps any intentional leading spaces.
		return strings.TrimRight(blocks[0].Text, " \t\r\n"), false
	}

	var bld strings.Builder
	firstText := strings.TrimRight(blocks[0].Text, " \t\r\n")
	bld.WriteString(firstText)
	wideGapDetected := false

	wideGapThresh := math.Max(0.06, 2.2*lineH)
	for i := 1; i < len(blocks); i++ {
		prev := blocks[i-1]
		curr := blocks[i]
		prevText := strings.TrimRight(bld.String(), " \t")
		currText := strings.TrimSpace(curr.Text)
		if currText == "" {
			continue
		}
		gapX := curr.Box.X - (prev.Box.X + prev.Box.W)
		if gapX >= wideGapThresh {
			wideGapDetected = true
			bld.Reset()
			bld.WriteString(prevText)
			bld.WriteString("\t")
			bld.WriteString(currText)
			continue
		}

		// Normal same-line segment join.
		sep := smartJoinSeparator(prevText, currText, gapX, lineH)
		bld.Reset()
		bld.WriteString(prevText)
		bld.WriteString(sep)
		bld.WriteString(currText)
	}
	return bld.String(), wideGapDetected
}

func formatRegion(blocks []core.OCRBlock, mode core.TextLayoutMode) string {
	lines := clusterLines(blocks)
	if len(lines) == 0 {
		return ""
	}

	// Compute region baseX, maxRight, avgLineH, and estimated charW.
	baseX := lines[0].x
	maxRight := lines[0].right
	var sumH float64
	for _, l := range lines {
		if l.x < baseX {
			baseX = l.x
		}
		if l.right > maxRight {
			maxRight = l.right
		}
		sumH += l.height
	}
	avgH := sumH / float64(len(lines))
	charW := estimateCharWidth(lines, avgH)
	colWidth := maxRight - baseX

	// Compute indentation spaces per line from geometric X offset.
	for i := range lines {
		offset := lines[i].x - baseX
		if offset > 0.75*charW {
			spaces := int(math.Round(offset / charW))
			if spaces > 32 {
				spaces = 32
			}
			if spaces > 0 {
				lines[i].indentSpaces = spaces
				// Only prepend if the OCR text didn't already include leading spaces.
				if !strings.HasPrefix(lines[i].text, " ") && !strings.HasPrefix(lines[i].text, "\t") {
					lines[i].text = strings.Repeat(" ", spaces) + strings.TrimLeft(lines[i].text, " ")
				}
			}
		}
	}

	if mode == core.LayoutPreserveLines {
		out := make([]string, 0, len(lines))
		for i, l := range lines {
			if i > 0 {
				gapY := l.y - lines[i-1].bottom
				refH := math.Max(lines[i-1].height, l.height)
				if refH <= 0 {
					refH = avgH
				}
				if gapY >= 1.1*refH {
					out = append(out, "")
				}
			}
			out = append(out, l.text)
		}
		return strings.Join(out, "\n")
	}

	// LayoutSmartMerge
	var paras []string
	var cur strings.Builder
	cur.WriteString(lines[0].text)
	curIndent := lines[0].indentSpaces

	for i := 1; i < len(lines); i++ {
		prev := lines[i-1]
		curr := lines[i]
		refH := (prev.height + curr.height) * 0.5
		if refH <= 0 {
			refH = avgH
		}
		gapY := curr.y - prev.bottom

		if gapY >= 1.15*refH {
			// Clear blank-line paragraph break.
			paras = append(paras, cur.String())
			paras = append(paras, "")
			cur.Reset()
			cur.WriteString(curr.text)
			curIndent = curr.indentSpaces
			continue
		}

		if shouldMergeLines(prev, curr, refH, charW, colWidth, curIndent) {
			existing := cur.String()
			sep := smartJoinSeparator(existing, curr.trimmed, 0, refH)
			cur.WriteString(sep)
			cur.WriteString(curr.trimmed)
		} else {
			paras = append(paras, cur.String())
			cur.Reset()
			cur.WriteString(curr.text)
			curIndent = curr.indentSpaces
		}
	}
	if cur.Len() > 0 {
		paras = append(paras, cur.String())
	}

	return strings.Join(paras, "\n")
}

func shouldMergeLines(prev, curr textLine, lineH, charW, colWidth float64, curIndent int) bool {
	if prev.hasWideGap || curr.hasWideGap {
		return false
	}
	gapY := curr.y - prev.bottom
	if gapY >= 0.6*lineH {
		return false
	}

	// Indentation alignment check:
	// - Any indent shift breaks merge (code blocks, nested lists, first-line indent).
	// - Indented code blocks (>= 2 spaces) stay line-by-line.
	if prev.indentSpaces != curr.indentSpaces || curIndent >= 2 || curr.indentSpaces >= 2 {
		return false
	}
	alignTol := math.Max(0.75*charW, 0.5*lineH)
	if math.Abs(curr.x-prev.x) > alignTol {
		return false
	}

	// Do not merge if previous line ends with hard sentence, colon, or code block punctuation.
	if endsWithHardBreak(prev.trimmed) {
		return false
	}

	// Do not merge into a new list item or heading-like marker.
	if startsWithListMarker(curr.trimmed) {
		return false
	}

	// If previous line is drastically shorter than the established column wrap width
	// (e.g. a short title/heading above a full paragraph), avoid merging them.
	if colWidth > 0.25 && (prev.right-prev.x) < 0.52*colWidth {
		return false
	}

	return true
}

func endsWithHardBreak(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	var last rune
	for _, r := range s {
		last = r
	}
	switch last {
	case '.', '!', '?', ':', ';', '。', '！', '？', '：', '；', '…', '{', '}':
		return true
	}
	return false
}

func startsWithListMarker(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, prefix := range []string{"- ", "* ", "• ", "· "} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	// Numbered list: e.g. "1. ", "2) "
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(s) && (s[i] == '.' || s[i] == ')') && s[i+1] == ' ' {
		return true
	}
	return false
}

func smartJoinSeparator(prev, next string, gapX, lineH float64) string {
	if prev == "" || next == "" {
		return ""
	}
	var last rune
	for _, r := range prev {
		last = r
	}
	var first rune
	for _, r := range next {
		first = r
		break
	}

	if unicode.IsSpace(last) || unicode.IsSpace(first) {
		return ""
	}
	if isOpeningPunct(last) || isClosingPunct(first) {
		return ""
	}
	if isCJK(last) && isCJK(first) {
		// If there was a deliberate wide horizontal gap on the same line, still keep a space.
		if gapX > 0.6*lineH {
			return " "
		}
		return ""
	}
	return " "
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) ||
		(r >= 0x3000 && r <= 0x303F) || // CJK Symbols and Punctuation
		(r >= 0xFF00 && r <= 0xFFEF) // Fullwidth ASCII/punctuation
}

func isOpeningPunct(r rune) bool {
	switch r {
	case '(', '[', '{', '（', '【', '「', '『', '《', '〈', '“', '‘':
		return true
	}
	return false
}

func isClosingPunct(r rune) bool {
	switch r {
	case ',', '.', '!', '?', ':', ';', ')', ']', '}',
		'，', '。', '！', '？', '：', '；', '、', '）', '】', '」', '』', '》', '〉', '”', '’':
		return true
	}
	return false
}

func maxPos(v, floor float64) float64 {
	if v > floor {
		return v
	}
	return floor
}
