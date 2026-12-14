package stitch

import (
	"errors"
	"image"
	"math"
	"sort"

	"github.com/10166/pingo/internal/core"
)

var (
	// ErrNoOverlap is returned when consecutive frames share insufficient overlapping content (e.g. scrolled too fast).
	ErrNoOverlap = errors.New("stitch: no overlapping region found (scrolled too fast)")
	// ErrReverseScroll is returned when the new frame appears scrolled upward relative to the previous frame.
	ErrReverseScroll = errors.New("stitch: reverse scroll detected")
	// ErrSizeMismatch is returned when a pushed frame's width or height differs from the first frame.
	ErrSizeMismatch = errors.New("stitch: frame dimensions do not match initial frame")
	// ErrNoFrames is returned when Finalize is called before any frame has been pushed.
	ErrNoFrames = errors.New("stitch: no frames pushed")
	// ErrInvalidFrame is returned when a nil or empty frame is pushed.
	ErrInvalidFrame = errors.New("stitch: nil or empty frame")
	// ErrMaxHeightExceeded is returned when appending rows would exceed the configured MaxHeight.
	ErrMaxHeightExceeded = errors.New("stitch: maximum stitched height exceeded")
)

var _ core.Stitcher = (*RollingStitcher)(nil)

const (
	numSigBands         = 8
	defaultMinOverlap   = 16
	defaultMaxAvgDiff   = 2.5
	defaultStickyTol    = uint8(1)
	maxCandidateChecks  = 16
	maxActiveSampleRows = 64
)

type options struct {
	edgeInset      int
	minOverlapRows int
	maxAvgDiff     float64
	stickyTol      uint8
	includeFooter  bool
	maxHeight      int
}

func defaultOptions() options {
	return options{
		minOverlapRows: defaultMinOverlap,
		maxAvgDiff:     defaultMaxAvgDiff,
		stickyTol:      defaultStickyTol,
		includeFooter:  true,
		maxHeight:      0,
	}
}

// Option configures a RollingStitcher.
type Option func(*options)

// WithMinOverlapRows sets the minimum number of overlapping body rows required to accept a match.
func WithMinOverlapRows(rows int) Option {
	return func(o *options) {
		if rows > 0 {
			o.minOverlapRows = rows
		}
	}
}

// WithMaxAvgDiff sets the maximum mean per-channel RGB difference [0..255] allowed for a valid overlap match.
func WithMaxAvgDiff(diff float64) Option {
	return func(o *options) {
		if diff >= 0 {
			o.maxAvgDiff = diff
		}
	}
}

// WithEdgeRetry retries a failed match without the narrow side strips where
// scrollbars animate. All pixels are retained in the output.
func WithEdgeRetry(pixels int) Option {
	return func(o *options) { o.edgeInset = max(0, pixels) }
}

// WithStickyTolerance sets the per-channel tolerance [0..255] when detecting static sticky header/footer rows.
func WithStickyTolerance(tol uint8) Option {
	return func(o *options) {
		o.stickyTol = tol
	}
}

// WithIncludeFooter controls whether a detected sticky footer is appended once at the bottom of Preview/Finalize.
func WithIncludeFooter(include bool) Option {
	return func(o *options) {
		o.includeFooter = include
	}
}

// WithMaxHeight sets an optional upper bound (in physical pixels) on the stitched output height (0 = unlimited).
func WithMaxHeight(maxH int) Option {
	return func(o *options) {
		if maxH >= 0 {
			o.maxHeight = maxH
		}
	}
}

type rowSig struct {
	r    [numSigBands]uint8
	g    [numSigBands]uint8
	b    [numSigBands]uint8
	grad [numSigBands]uint16
	totG uint32
}

type shiftCand struct {
	shift int
	score uint64
}

// RollingStitcher implements core.Stitcher with bounded memory: it retains only
// the previous comparison frame and confirmed incremental output strips.
type RollingStitcher struct {
	opts     options
	viewport core.LogicalRect

	width      int
	height     int
	rowBytes   int
	frameCount int

	stickyTop int
	stickyBot int

	prevPix   []byte // width * height * 4 (single comparison frame)
	outPix    []byte // confirmed header + body strips (width * outRows * 4)
	footerPix []byte // latest sticky footer rows (width * stickyBot * 4)

	sigLeft, sigRight int // column range covered by prevSigs
	prevSigs          []rowSig
	currSigs          []rowSig
	active            []int
	fwdCands          []shiftCand
	revCands          []shiftCand
}

// NewRollingStitcher constructs a new RollingStitcher with the given options.
func NewRollingStitcher(opts ...Option) *RollingStitcher {
	cfg := defaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &RollingStitcher{
		opts: cfg,
	}
}

// Viewport returns the logical viewport passed to Reset.
func (s *RollingStitcher) Viewport() core.LogicalRect {
	return s.viewport
}

// StickyHeaderHeight returns the number of detected sticky top rows (in pixels).
func (s *RollingStitcher) StickyHeaderHeight() int {
	return s.stickyTop
}

// StickyFooterHeight returns the number of detected sticky bottom rows (in pixels).
func (s *RollingStitcher) StickyFooterHeight() int {
	return s.stickyBot
}

// FrameCount returns the number of successfully stitched frames.
func (s *RollingStitcher) FrameCount() int {
	return s.frameCount
}

// Reset clears any accumulated state and starts a new stitching session for viewport.
func (s *RollingStitcher) Reset(viewport core.LogicalRect) {
	s.Release()
	s.viewport = viewport
}

// Release immediately clears all pixel buffers and internal scratch slices.
// Safe to call multiple times.
func (s *RollingStitcher) Release() {
	s.width = 0
	s.height = 0
	s.rowBytes = 0
	s.frameCount = 0
	s.stickyTop = 0
	s.stickyBot = 0
	s.prevPix = nil
	s.outPix = nil
	s.footerPix = nil
	s.sigLeft, s.sigRight = 0, 0
	s.prevSigs = nil
	s.currSigs = nil
	s.active = nil
	s.fwdCands = nil
	s.revCands = nil
}

// PushFrame aligns frame against the previous frame, detects and excludes sticky
// top/bottom bars, and appends only the newly revealed scrolling body rows.
func (s *RollingStitcher) PushFrame(frame *image.NRGBA) (int, error) {
	if frame == nil || frame.Bounds().Empty() {
		return 0, ErrInvalidFrame
	}
	bounds := frame.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	if len(frame.Pix) == 0 || frame.Stride < w*4 {
		return 0, ErrInvalidFrame
	}
	if s.opts.maxHeight > 0 && s.frameCount == 0 && h > s.opts.maxHeight {
		return 0, ErrMaxHeightExceeded
	}

	// First frame establishes dimensions and initializes the rolling state.
	if s.frameCount == 0 {
		s.width = w
		s.height = h
		s.rowBytes = w * 4

		frameBytes := h * s.rowBytes
		s.prevPix = make([]byte, frameBytes)
		copyNRGBARows(s.prevPix, s.rowBytes, frame)

		s.outPix = make([]byte, frameBytes)
		copy(s.outPix, s.prevPix)

		s.footerPix = s.footerPix[:0]
		s.stickyTop = 0
		s.stickyBot = 0

		s.prevSigs = make([]rowSig, h)
		s.currSigs = make([]rowSig, h)

		s.frameCount = 1
		return h, nil
	}

	if w != s.width || h != s.height {
		return 0, ErrSizeMismatch
	}

	// A whole window can include a sidebar, browser chrome and docked
	// tools. Use only moving content to estimate the scroll distance.
	body := s.changedRegion(frame, 0, w)
	// A scrollbar thumb moving or fading on its own is not a scroll.
	if body.Empty() || body.Dx() <= min(s.opts.edgeInset, w/12) {
		return 0, nil
	}
	dy, err := s.matchRegion(frame, body)
	if inset := min(s.opts.edgeInset, body.Dx()/12); err == ErrNoOverlap && inset > 0 {
		// Scrollbars may sit inside the selection, next to a fixed sidebar.
		inner := s.changedRegion(frame, body.Min.X+inset, body.Max.X-inset)
		if inner.Empty() {
			return 0, nil
		}
		dy, err = s.matchRegion(frame, inner)
		body.Min.Y, body.Max.Y = inner.Min.Y, inner.Max.Y
	}
	topSame, bodyBot := body.Min.Y, body.Max.Y
	botSame := h - bodyBot
	if err != nil {
		return 0, err
	}
	if dy == 0 {
		return 0, nil
	}

	// Enforce optional max height before mutating output buffers.
	if s.opts.maxHeight > 0 {
		curTotalRows := len(s.outPix)/s.rowBytes + len(s.footerPix)/s.rowBytes
		if curTotalRows+dy > s.opts.maxHeight {
			return 0, ErrMaxHeightExceeded
		}
	}

	// Reconcile held sticky footer rows if stickyBot changed between consecutive frames.
	if botSame > s.stickyBot {
		extra := botSame - s.stickyBot
		trimBytes := extra * s.rowBytes
		if len(s.outPix) >= trimBytes {
			s.outPix = s.outPix[:len(s.outPix)-trimBytes]
		}
	} else if botSame < s.stickyBot {
		commitRows := s.stickyBot - botSame
		commitBytes := commitRows * s.rowBytes
		if commitBytes <= len(s.footerPix) {
			s.outPix = append(s.outPix, s.footerPix[:commitBytes]...)
		}
	}

	// Append the dy newly revealed rows immediately above the sticky footer.
	appendStartRow := bodyBot - dy
	appendNRGBARows(&s.outPix, frame, appendStartRow, dy, s.rowBytes)
	// Keep fixed controls once at their original position. Extend the
	// bottom edge of each static margin through the new rows.
	if body.Min.X > 0 || body.Max.X < w {
		left, right := body.Min.X*4, body.Max.X*4
		edge := currRowSlice(frame, bounds, bodyBot-1, s.rowBytes)
		for i := len(s.outPix) - dy*s.rowBytes; i < len(s.outPix); i += s.rowBytes {
			copy(s.outPix[i:i+left], edge[:left])
			copy(s.outPix[i+right:i+s.rowBytes], edge[right:])
		}
	}

	// Update sticky header/footer metadata and latest footer buffer.
	s.stickyTop = topSame
	s.stickyBot = botSame
	if botSame > 0 {
		need := botSame * s.rowBytes
		if cap(s.footerPix) < need {
			s.footerPix = make([]byte, need)
		} else {
			s.footerPix = s.footerPix[:need]
		}
		copyNRGBARowsRange(s.footerPix, s.rowBytes, frame, h-botSame, botSame)
	} else {
		s.footerPix = s.footerPix[:0]
	}

	// Rotate comparison frame and row signatures in-place (zero allocation).
	copyNRGBARows(s.prevPix, s.rowBytes, frame)
	s.prevSigs, s.currSigs = s.currSigs, s.prevSigs
	s.frameCount++

	return dy, nil
}

// Preview returns an independent snapshot of the stitched image assembled so far.
// Returns nil if no frames have been pushed yet.
func (s *RollingStitcher) Preview() *image.NRGBA {
	if s.frameCount == 0 || len(s.outPix) == 0 || s.width <= 0 {
		return nil
	}
	return s.buildOutputImage()
}

// Thumbnail samples the accumulated strips directly. Its cost is bounded
// by the HUD dimensions even for a very long document.
func (s *RollingStitcher) Thumbnail(maxW, maxH int) (*image.NRGBA, int, int) {
	if s.frameCount == 0 || maxW <= 0 || maxH <= 0 {
		return nil, 0, 0
	}
	w, h := s.width, len(s.outPix)/s.rowBytes
	if s.opts.includeFooter {
		h += len(s.footerPix) / s.rowBytes
	}
	scale := min(1.0, float64(maxW)/float64(w), float64(maxH)/float64(h))
	tw, th := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	thumb := image.NewNRGBA(image.Rect(0, 0, tw, th))
	for y := range th {
		off := (y * h / th) * s.rowBytes
		src := s.outPix
		if off >= len(src) {
			off -= len(src)
			src = s.footerPix
		}
		row := src[off : off+s.rowBytes]
		for x := range tw {
			i, j := (x*w/tw)*4, y*thumb.Stride+x*4
			copy(thumb.Pix[j:j+4], row[i:i+4])
		}
	}
	return thumb, w, h
}

// Finalize returns the complete stitched *image.NRGBA image.
func (s *RollingStitcher) Finalize() (*image.NRGBA, error) {
	if s.frameCount == 0 || len(s.outPix) == 0 || s.width <= 0 {
		return nil, ErrNoFrames
	}
	return s.buildOutputImage(), nil
}

func (s *RollingStitcher) buildOutputImage() *image.NRGBA {
	outRows := len(s.outPix) / s.rowBytes
	footerRows := 0
	if s.opts.includeFooter && len(s.footerPix) > 0 {
		footerRows = len(s.footerPix) / s.rowBytes
	}
	totalH := outRows + footerRows
	img := image.NewNRGBA(image.Rect(0, 0, s.width, totalH))
	copy(img.Pix[:len(s.outPix)], s.outPix)
	if footerRows > 0 {
		copy(img.Pix[len(s.outPix):], s.footerPix)
	}
	return img
}

func (s *RollingStitcher) effectiveMinOverlap(bodyH int) int {
	minOv := s.opts.minOverlapRows
	if minOv <= 0 {
		minOv = defaultMinOverlap
	}
	if bodyH <= 4 {
		return 1
	}
	if minOv >= bodyH {
		minOv = bodyH / 2
		if minOv < 1 {
			minOv = 1
		}
	}
	return minOv
}

// changedRegion returns frame-relative coordinates. Scan only the margins
// outside the changes found so far when locating the two vertical edges.
func (s *RollingStitcher) changedRegion(curr *image.NRGBA, x0, x1 int) image.Rectangle {
	b, tol := curr.Bounds(), s.opts.stickyTol
	same := func(y int) bool {
		prev := s.prevPix[y*s.rowBytes+x0*4 : y*s.rowBytes+x1*4]
		row := currRowSlice(curr, b, y, s.rowBytes)[x0*4 : x1*4]
		return rowsSimilar(prev, row, x1-x0, tol)
	}
	top, bot := 0, s.height
	for top < bot && same(top) {
		top++
	}
	if top == bot {
		return image.Rectangle{}
	}
	for bot > top && same(bot-1) {
		bot--
	}

	// A tiny change (e.g. a caret) needs surrounding context for the
	// stationary-frame test. Don't limit real fixed bars to a percentage.
	if bot-top < 2*s.effectiveMinOverlap(s.height) {
		return image.Rect(x0, min(top, s.height*2/5), x1, max(bot, s.height-s.height*2/5))
	}
	left, right := x1, x0
	for y := top; y < bot && (left > x0 || right < x1); y++ {
		prev := s.prevPix[y*s.rowBytes : (y+1)*s.rowBytes]
		row := currRowSlice(curr, b, y, s.rowBytes)
		for x := x0; x < left; x++ {
			if !rowsSimilar(prev[x*4:], row[x*4:], 1, tol) {
				left = x
				break
			}
		}
		for x := x1 - 1; x >= right; x-- {
			if !rowsSimilar(prev[x*4:], row[x*4:], 1, tol) {
				right = x + 1
				break
			}
		}
	}
	return image.Rect(left, top, right, bot)
}

// Compare a horizontal slice without packing either image or altering the
// full-width pixels kept for export. Reuse signatures while the edges hold.
func (s *RollingStitcher) matchRegion(frame *image.NRGBA, body image.Rectangle) (int, error) {
	b := frame.Bounds()
	b.Min.X, b.Max.X = b.Min.X+body.Min.X, b.Min.X+body.Max.X
	curr := frame.SubImage(b).(*image.NRGBA)
	view := *s
	view.width = body.Dx()
	view.prevPix = s.prevPix[body.Min.X*4:]
	if s.sigLeft != body.Min.X || s.sigRight != body.Max.X {
		computeRowSigs(view.prevPix, s.rowBytes, view.width, s.height, s.prevSigs)
		s.sigLeft, s.sigRight = body.Min.X, body.Max.X
	}
	computeRowSigsFromImage(curr, s.currSigs)
	dy, err := view.findShift(curr, body.Min.Y, body.Max.Y)
	s.active, s.fwdCands, s.revCands = view.active, view.fwdCands, view.revCands
	return dy, err
}

func (s *RollingStitcher) findShift(curr *image.NRGBA, bodyTop, bodyBot int) (int, error) {
	bodyH := bodyBot - bodyTop
	minOverlap := s.effectiveMinOverlap(bodyH)
	if bodyH <= minOverlap {
		return 0, ErrNoOverlap
	}
	maxShift := bodyH - minOverlap

	// Check dy == 0 first. If pixel-identical, no scroll occurred.
	// If localized changes exist (e.g. blinking cursor OR a small 1px scroll on a sparse viewport),
	// keep dy == 0 as a candidate and compare against forward/reverse shifts so a genuine scroll
	// with strictly lower SAD is never short-circuited away.
	zeroDiff, zeroInliers := s.evalOverlapPixelSAD(curr, bodyTop, bodyBot, 0, true)
	if zeroDiff == 0 {
		return 0, nil
	}
	zeroCandidateValid := zeroDiff <= math.Min(1.0, s.opts.maxAvgDiff) && zeroInliers >= 0.96

	// Gather informative high-gradient rows in curr and prev body regions.
	currActive := s.collectActiveRows(s.currSigs, bodyTop, bodyBot)
	s.fwdCands = s.rankSignatureShifts(s.currSigs, s.prevSigs, currActive, bodyTop, bodyBot, maxShift, true, s.fwdCands[:0])

	prevActive := s.collectActiveRows(s.prevSigs, bodyTop, bodyBot)
	s.revCands = s.rankSignatureShifts(s.prevSigs, s.currSigs, prevActive, bodyTop, bodyBot, maxShift, true, s.revCands[:0])

	bestFwdDy, bestFwdDiff, fwdOK := s.verifyCandidates(curr, bodyTop, bodyBot, s.fwdCands, true)
	bestRevDy, bestRevDiff, revOK := s.verifyCandidates(curr, bodyTop, bodyBot, s.revCands, false)

	if zeroCandidateValid {
		// Accept stationary dy == 0 unless a forward or reverse shift achieves strictly lower SAD.
		fwdBetter := fwdOK && bestFwdDiff < zeroDiff
		revBetter := revOK && bestRevDiff < zeroDiff
		if !fwdBetter && !revBetter {
			return 0, nil
		}
		if fwdBetter && (!revBetter || bestFwdDiff <= bestRevDiff*1.25) {
			return bestFwdDy, nil
		}
		if revBetter {
			_ = bestRevDy
			return 0, ErrReverseScroll
		}
		return 0, nil
	}

	if fwdOK && (!revOK || bestFwdDiff <= bestRevDiff*1.25) {
		return bestFwdDy, nil
	}
	if revOK && (!fwdOK || bestRevDiff < bestFwdDiff*0.75) {
		_ = bestRevDy
		return 0, ErrReverseScroll
	}
	if fwdOK {
		return bestFwdDy, nil
	}
	return 0, ErrNoOverlap
}

func (s *RollingStitcher) collectActiveRows(sigs []rowSig, bodyTop, bodyBot int) []int {
	bodyH := bodyBot - bodyTop
	s.active = s.active[:0]
	for y := bodyTop; y < bodyBot; y++ {
		if sigs[y].totG > 0 {
			s.active = append(s.active, y)
		}
	}
	if len(s.active) > maxActiveSampleRows {
		// Keep top maxActiveSampleRows by gradient strength, then re-sort by y ascending.
		sort.Slice(s.active, func(i, j int) bool {
			return sigs[s.active[i]].totG > sigs[s.active[j]].totG
		})
		s.active = s.active[:maxActiveSampleRows]
		sort.Ints(s.active)
	} else if len(s.active) == 0 && bodyH > 0 {
		step := bodyH / 16
		if step < 1 {
			step = 1
		}
		for y := bodyTop; y < bodyBot; y += step {
			s.active = append(s.active, y)
		}
	}
	return s.active
}

// rankSignatureShifts evaluates candidate vertical shifts d in [1..maxShift] using
// row/block gradient signatures and returns the top candidates sorted by lowest score.
func (s *RollingStitcher) rankSignatureShifts(
	srcSigs, dstSigs []rowSig,
	srcActive []int,
	bodyTop, bodyBot, maxShift int,
	_ bool,
	dst []shiftCand,
) []shiftCand {
	for d := 1; d <= maxShift; d++ {
		overlapLen := (bodyBot - bodyTop) - d
		limitY := bodyBot - d

		var total uint64
		var count uint64

		// Sample up to 16 high-gradient rows inside [bodyTop, limitY).
		used := 0
		if len(srcActive) > 0 {
			step := 1
			// Count how many active rows lie before limitY via binary search.
			nAvail := sort.Search(len(srcActive), func(i int) bool {
				return srcActive[i] >= limitY
			})
			if nAvail > 16 {
				step = nAvail / 16
			}
			for i := 0; i < nAvail && used < 16; i += step {
				y := srcActive[i]
				total += sigDistance(srcSigs[y], dstSigs[y+d])
				count++
				used++
			}
		}

		// Always mix in evenly spaced rows across [bodyTop, limitY) to catch color bands.
		const evenSamples = 8
		for k := 0; k < evenSamples; k++ {
			y := bodyTop + (k*overlapLen)/evenSamples
			if y >= limitY {
				break
			}
			total += sigDistance(srcSigs[y], dstSigs[y+d])
			count++
		}

		if count == 0 {
			continue
		}
		avg := total / count
		dst = append(dst, shiftCand{shift: d, score: avg})
	}

	sort.Slice(dst, func(i, j int) bool {
		if dst[i].score != dst[j].score {
			return dst[i].score < dst[j].score
		}
		return dst[i].shift < dst[j].shift
	})
	if len(dst) > maxCandidateChecks {
		dst = dst[:maxCandidateChecks]
	}
	return dst
}

func (s *RollingStitcher) verifyCandidates(
	curr *image.NRGBA,
	bodyTop, bodyBot int,
	cands []shiftCand,
	forward bool,
) (bestShift int, bestDiff float64, ok bool) {
	bestDiff = math.MaxFloat64
	for _, c := range cands {
		if ok && bestDiff == 0 && c.shift >= bestShift {
			continue
		}
		avgDiff, inlierRatio := s.evalOverlapPixelSAD(curr, bodyTop, bodyBot, c.shift, forward)
		valid := avgDiff <= s.opts.maxAvgDiff || (inlierRatio >= 0.92 && avgDiff <= s.opts.maxAvgDiff*2.0)
		if !valid {
			continue
		}
		// Prefer lower diff; on near-exact ties prefer smaller shift (larger overlap).
		if !ok || avgDiff < bestDiff-0.05 || (math.Abs(avgDiff-bestDiff) <= 0.05 && c.shift < bestShift) {
			bestShift = c.shift
			bestDiff = avgDiff
			ok = true
		}
	}
	return bestShift, bestDiff, ok
}

// evalOverlapPixelSAD computes mean per-channel RGB difference and fraction of low-diff rows
// over the full vertical overlap region for a given shift.
// When forward == true:  curr[y] vs prev[y+shift] for y in [bodyTop, bodyBot-shift).
// When forward == false: prev[y] vs curr[y+shift] for y in [bodyTop, bodyBot-shift).
func (s *RollingStitcher) evalOverlapPixelSAD(
	curr *image.NRGBA,
	bodyTop, bodyBot, shift int,
	forward bool,
) (avgDiff float64, inlierRatio float64) {
	overlapH := (bodyBot - bodyTop) - shift
	if overlapH <= 0 {
		return math.MaxFloat64, 0
	}

	w := s.width
	colStep := 1
	if w > 512 {
		colStep = w / 512
	}
	sampledCols := (w + colStep - 1) / colStep
	rowInlierThresh := uint64(float64(sampledCols*3) * math.Max(2.0, s.opts.maxAvgDiff))

	b := curr.Bounds()
	var totalSAD uint64
	var totalSamples uint64
	inliers := 0
	// Even perfect remaining rows cannot rescue a candidate above this sum.
	maxSAD := float64(overlapH*sampledCols*3) * s.opts.maxAvgDiff * 2

	for i := 0; i < overlapH; i++ {
		y := bodyTop + i
		var prevRow, currRow []byte
		if forward {
			prevRow = s.prevPix[(y+shift)*s.rowBytes : (y+shift)*s.rowBytes+w*4]
			currRow = currRowSlice(curr, b, y, w*4)
		} else {
			prevRow = s.prevPix[y*s.rowBytes : y*s.rowBytes+w*4]
			currRow = currRowSlice(curr, b, y+shift, w*4)
		}

		var rowSAD uint64
		var rowCols uint64
		startX := 0
		if colStep > 1 {
			startX = i % colStep
		}
		for x := startX; x < w; x += colStep {
			off := x * 4
			dr := int(prevRow[off+0]) - int(currRow[off+0])
			if dr < 0 {
				dr = -dr
			}
			dg := int(prevRow[off+1]) - int(currRow[off+1])
			if dg < 0 {
				dg = -dg
			}
			db := int(prevRow[off+2]) - int(currRow[off+2])
			if db < 0 {
				db = -db
			}
			rowSAD += uint64(dr + dg + db)
			rowCols++
		}
		totalSAD += rowSAD
		if shift > 0 && float64(totalSAD) > maxSAD {
			return math.MaxFloat64, 0
		}
		totalSamples += rowCols * 3
		if rowSAD <= rowInlierThresh {
			inliers++
		}
	}

	if totalSamples == 0 {
		return math.MaxFloat64, 0
	}
	return float64(totalSAD) / float64(totalSamples), float64(inliers) / float64(overlapH)
}

func computeRowSigs(pix []byte, stride, w, h int, out []rowSig) {
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+w*4]
		out[y] = computeSingleRowSig(row, w)
	}
}

func computeRowSigsFromImage(img *image.NRGBA, out []rowSig) {
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	rowBytes := w * 4
	for y := 0; y < h; y++ {
		row := currRowSlice(img, b, y, rowBytes)
		out[y] = computeSingleRowSig(row, w)
	}
}

func computeSingleRowSig(row []byte, w int) rowSig {
	var sig rowSig
	colStep := 1
	if w > 512 {
		colStep = w / 512
	}

	for band := 0; band < numSigBands; band++ {
		x0 := (band * w) / numSigBands
		x1 := ((band + 1) * w) / numSigBands
		if x1 <= x0 {
			continue
		}
		var sumR, sumG, sumB, sumGrad uint32
		var cnt uint32
		prevLuma := -1
		for x := x0; x < x1; x += colStep {
			off := x * 4
			r := int(row[off+0])
			g := int(row[off+1])
			b := int(row[off+2])
			sumR += uint32(r)
			sumG += uint32(g)
			sumB += uint32(b)
			luma := (r*77 + g*150 + b*29) >> 8
			if prevLuma >= 0 {
				d := luma - prevLuma
				if d < 0 {
					d = -d
				}
				sumGrad += uint32(d)
			}
			prevLuma = luma
			cnt++
		}
		if cnt > 0 {
			sig.r[band] = uint8(sumR / cnt)
			sig.g[band] = uint8(sumG / cnt)
			sig.b[band] = uint8(sumB / cnt)
			meanGrad := sumGrad / cnt
			if meanGrad > math.MaxUint16 {
				meanGrad = math.MaxUint16
			}
			sig.grad[band] = uint16(meanGrad)
			sig.totG += sumGrad
		}
	}
	return sig
}

func sigDistance(a, b rowSig) uint64 {
	var d uint64
	for i := 0; i < numSigBands; i++ {
		dr := int(a.r[i]) - int(b.r[i])
		if dr < 0 {
			dr = -dr
		}
		dg := int(a.g[i]) - int(b.g[i])
		if dg < 0 {
			dg = -dg
		}
		db := int(a.b[i]) - int(b.b[i])
		if db < 0 {
			db = -db
		}
		dgr := int(a.grad[i]) - int(b.grad[i])
		if dgr < 0 {
			dgr = -dgr
		}
		d += uint64(dr + dg + db + dgr)
	}
	return d
}

func rowsSimilar(a, b []byte, w int, tol uint8) bool {
	if tol == 0 {
		for i := 0; i < w*4; i += 4 {
			if a[i] != b[i] || a[i+1] != b[i+1] || a[i+2] != b[i+2] {
				return false
			}
		}
		return true
	}
	t := int(tol)
	for i := 0; i < w*4; i += 4 {
		dr := int(a[i]) - int(b[i])
		if dr < 0 {
			dr = -dr
		}
		dg := int(a[i+1]) - int(b[i+1])
		if dg < 0 {
			dg = -dg
		}
		db := int(a[i+2]) - int(b[i+2])
		if db < 0 {
			db = -db
		}
		if dr > t || dg > t || db > t {
			return false
		}
	}
	return true
}

func currRowSlice(img *image.NRGBA, b image.Rectangle, y, rowBytes int) []byte {
	off := img.PixOffset(b.Min.X, b.Min.Y+y)
	return img.Pix[off : off+rowBytes]
}

func copyNRGBARows(dst []byte, rowBytes int, src *image.NRGBA) {
	copyNRGBARowsRange(dst, rowBytes, src, 0, src.Bounds().Dy())
}

func copyNRGBARowsRange(dst []byte, rowBytes int, src *image.NRGBA, startY, count int) {
	b := src.Bounds()
	for y := 0; y < count; y++ {
		srcOff := src.PixOffset(b.Min.X, b.Min.Y+startY+y)
		dstOff := y * rowBytes
		copy(dst[dstOff:dstOff+rowBytes], src.Pix[srcOff:srcOff+rowBytes])
	}
}

func appendNRGBARows(dst *[]byte, src *image.NRGBA, startY, count, rowBytes int) {
	if count <= 0 {
		return
	}
	b := src.Bounds()
	oldLen := len(*dst)
	addBytes := count * rowBytes
	needLen := oldLen + addBytes
	if cap(*dst) < needLen {
		newCap := cap(*dst) * 2
		if newCap < needLen {
			newCap = needLen
		}
		grown := make([]byte, needLen, newCap)
		copy(grown, *dst)
		*dst = grown
	} else {
		*dst = (*dst)[:needLen]
	}
	for y := 0; y < count; y++ {
		srcOff := src.PixOffset(b.Min.X, b.Min.Y+startY+y)
		dstOff := oldLen + y*rowBytes
		copy((*dst)[dstOff:dstOff+rowBytes], src.Pix[srcOff:srcOff+rowBytes])
	}
}
