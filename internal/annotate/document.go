package annotate

import (
	"math"
	"strings"
	"sync"

	"github.com/10166/pingo/internal/core"
)

type command interface {
	undo(d *Document)
	redo(d *Document)
}

// Document stores non-destructive vector annotation items and an infinite undo/redo stack.
type Document struct {
	mu        sync.RWMutex
	items     []core.AnnotationItem
	nextID    uint64
	undoStack []command
	redoStack []command
}

// NewDocument creates an empty vector annotation document.
func NewDocument() *Document {
	return &Document{
		nextID: 1,
	}
}

func clonePoints(pts []core.LogicalPoint) []core.LogicalPoint {
	if len(pts) == 0 {
		return nil
	}
	cp := make([]core.LogicalPoint, len(pts))
	copy(cp, pts)
	return cp
}

func cloneItem(item core.AnnotationItem) core.AnnotationItem {
	item.Points = clonePoints(item.Points)
	return item
}

func normalizeLogicalRect(r core.LogicalRect) core.LogicalRect {
	if r.W < 0 {
		r.X += r.W
		r.W = -r.W
	}
	if r.H < 0 {
		r.Y += r.H
		r.H = -r.H
	}
	return r
}

func rectFromTwoPoints(a, b core.LogicalPoint) core.LogicalRect {
	return normalizeLogicalRect(core.LogicalRect{
		X: a.X,
		Y: a.Y,
		W: b.X - a.X,
		H: b.Y - a.Y,
	})
}

// ConstrainAspect applies Shift-key aspect/angle constraints for interactive dragging.
//   - Rect / RoundRect / Ellipse / Mosaic / Blur: locks 1:1 square/circle when shift is true.
//   - Line / Arrow: snaps angle to nearest 45-degree increment when shift is true.
func ConstrainAspect(tool core.ToolType, start, end core.LogicalPoint, shift bool) (core.LogicalRect, core.LogicalPoint) {
	if !shift {
		return rectFromTwoPoints(start, end), end
	}

	dx := end.X - start.X
	dy := end.Y - start.Y

	switch tool {
	case core.ToolRect, core.ToolRoundRect, core.ToolEllipse, core.ToolMosaic, core.ToolBlur:
		side := math.Max(math.Abs(dx), math.Abs(dy))
		sx := 1.0
		if dx < 0 {
			sx = -1.0
		}
		sy := 1.0
		if dy < 0 {
			sy = -1.0
		}
		snappedEnd := core.LogicalPoint{
			X: start.X + sx*side,
			Y: start.Y + sy*side,
		}
		return rectFromTwoPoints(start, snappedEnd), snappedEnd

	case core.ToolLine, core.ToolArrow:
		dist := math.Hypot(dx, dy)
		if dist == 0 {
			return core.LogicalRect{X: start.X, Y: start.Y}, start
		}
		angle := math.Atan2(dy, dx)
		step := math.Pi / 4.0
		snappedAngle := math.Round(angle/step) * step
		snappedEnd := core.LogicalPoint{
			X: start.X + dist*math.Cos(snappedAngle),
			Y: start.Y + dist*math.Sin(snappedAngle),
		}
		return rectFromTwoPoints(start, snappedEnd), snappedEnd

	default:
		return rectFromTwoPoints(start, end), end
	}
}

func (d *Document) indexOfLocked(id uint64) int {
	for i := range d.items {
		if d.items[i].ID == id {
			return i
		}
	}
	return -1
}

func (d *Document) nextStepNumLocked() int {
	maxStep := 0
	for i := range d.items {
		if d.items[i].Tool == core.ToolStepNumber && d.items[i].StepNum > maxStep {
			maxStep = d.items[i].StepNum
		}
	}
	return maxStep + 1
}

// NextStepNum returns the next auto-incrementing step badge number (starting at 1).
func (d *Document) NextStepNum() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.nextStepNumLocked()
}

// Items returns defensive copies of all annotation items in Z-order (bottom to top).
func (d *Document) Items() []core.AnnotationItem {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.items) == 0 {
		return nil
	}
	out := make([]core.AnnotationItem, len(d.items))
	for i := range d.items {
		out[i] = cloneItem(d.items[i])
	}
	return out
}

// GetItem returns a defensive copy of the item with the given ID.
func (d *Document) GetItem(id uint64) (core.AnnotationItem, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	idx := d.indexOfLocked(id)
	if idx < 0 {
		return core.AnnotationItem{}, false
	}
	return cloneItem(d.items[idx]), true
}

// Count returns the current number of annotation items in the document.
func (d *Document) Count() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.items)
}

type addItemCmd struct {
	item core.AnnotationItem
}

func (c *addItemCmd) undo(d *Document) {
	idx := d.indexOfLocked(c.item.ID)
	if idx >= 0 {
		d.items = append(d.items[:idx], d.items[idx+1:]...)
	}
}

func (c *addItemCmd) redo(d *Document) {
	d.items = append(d.items, cloneItem(c.item))
}

// AddItem appends an annotation item to the document and records an undoable command.
// If item.ID is 0, a unique ID is assigned. For ToolStepNumber, StepNum <= 0 auto-assigns NextStepNum().
func (d *Document) AddItem(item core.AnnotationItem) uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()

	cp := cloneItem(item)
	if cp.ID == 0 {
		cp.ID = d.nextID
		d.nextID++
	} else if cp.ID >= d.nextID {
		d.nextID = cp.ID + 1
	}

	if cp.Tool == core.ToolRect || cp.Tool == core.ToolRoundRect || cp.Tool == core.ToolEllipse ||
		cp.Tool == core.ToolMosaic || cp.Tool == core.ToolBlur {
		cp.Bounds = normalizeLogicalRect(cp.Bounds)
	}
	if cp.Tool == core.ToolStepNumber && cp.StepNum <= 0 {
		cp.StepNum = d.nextStepNumLocked()
	}

	cmd := &addItemCmd{item: cloneItem(cp)}
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	d.redoStack = nil
	return cp.ID
}

type deleteItemCmd struct {
	index int
	item  core.AnnotationItem
}

func (c *deleteItemCmd) undo(d *Document) {
	idx := c.index
	if idx < 0 {
		idx = 0
	}
	if idx > len(d.items) {
		idx = len(d.items)
	}
	d.items = append(d.items, core.AnnotationItem{})
	copy(d.items[idx+1:], d.items[idx:])
	d.items[idx] = cloneItem(c.item)
}

func (c *deleteItemCmd) redo(d *Document) {
	idx := d.indexOfLocked(c.item.ID)
	if idx >= 0 {
		d.items = append(d.items[:idx], d.items[idx+1:]...)
	}
}

// DeleteItem removes the item with id from the document and records an undoable command.
func (d *Document) DeleteItem(id uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx := d.indexOfLocked(id)
	if idx < 0 {
		return false
	}
	cmd := &deleteItemCmd{
		index: idx,
		item:  cloneItem(d.items[idx]),
	}
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	d.redoStack = nil
	return true
}

type modifyItemCmd struct {
	before core.AnnotationItem
	after  core.AnnotationItem
}

func (c *modifyItemCmd) undo(d *Document) {
	if idx := d.indexOfLocked(c.before.ID); idx >= 0 {
		d.items[idx] = cloneItem(c.before)
	}
}

func (c *modifyItemCmd) redo(d *Document) {
	if idx := d.indexOfLocked(c.after.ID); idx >= 0 {
		d.items[idx] = cloneItem(c.after)
	}
}

// MoveItem translates an item's Bounds and Points by (dx, dy) as an undoable command.
func (d *Document) MoveItem(id uint64, dx, dy float64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx := d.indexOfLocked(id)
	if idx < 0 {
		return false
	}
	before := cloneItem(d.items[idx])
	after := cloneItem(before)
	after.Bounds.X += dx
	after.Bounds.Y += dy
	for i := range after.Points {
		after.Points[i].X += dx
		after.Points[i].Y += dy
	}

	cmd := &modifyItemCmd{before: before, after: cloneItem(after)}
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	d.redoStack = nil
	return true
}

// ResizeItem updates an item's Bounds (and Points if non-nil) as an undoable command.
func (d *Document) ResizeItem(id uint64, newBounds core.LogicalRect, newPoints []core.LogicalPoint) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx := d.indexOfLocked(id)
	if idx < 0 {
		return false
	}
	before := cloneItem(d.items[idx])
	after := cloneItem(before)
	if after.Tool == core.ToolLine || after.Tool == core.ToolArrow {
		after.Bounds = newBounds
	} else {
		after.Bounds = normalizeLogicalRect(newBounds)
	}
	if newPoints != nil {
		after.Points = clonePoints(newPoints)
	}

	cmd := &modifyItemCmd{before: before, after: cloneItem(after)}
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	d.redoStack = nil
	return true
}

// ModifyItem replaces an existing item (matched by item.ID) as an undoable command.
func (d *Document) ModifyItem(item core.AnnotationItem) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx := d.indexOfLocked(item.ID)
	if idx < 0 {
		return false
	}
	before := cloneItem(d.items[idx])
	after := cloneItem(item)
	cmd := &modifyItemCmd{before: before, after: cloneItem(after)}
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	d.redoStack = nil
	return true
}

// UpdateStyle updates the visual style of an existing item as an undoable command.
func (d *Document) UpdateStyle(id uint64, style core.AnnotationStyle) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	idx := d.indexOfLocked(id)
	if idx < 0 {
		return false
	}
	before := cloneItem(d.items[idx])
	after := cloneItem(before)
	after.Style = style

	cmd := &modifyItemCmd{before: before, after: cloneItem(after)}
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	d.redoStack = nil
	return true
}

type stepChange struct {
	id      uint64
	oldStep int
	newStep int
}

type renumberStepsCmd struct {
	changes []stepChange
}

func (c *renumberStepsCmd) undo(d *Document) {
	for _, ch := range c.changes {
		if idx := d.indexOfLocked(ch.id); idx >= 0 {
			d.items[idx].StepNum = ch.oldStep
		}
	}
}

func (c *renumberStepsCmd) redo(d *Document) {
	for _, ch := range c.changes {
		if idx := d.indexOfLocked(ch.id); idx >= 0 {
			d.items[idx].StepNum = ch.newStep
		}
	}
}

// RenumberSteps re-sequences all ToolStepNumber items sequentially starting from 1.
// Returns true if any item's step number changed.
func (d *Document) RenumberSteps() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	seq := 1
	var changes []stepChange
	for i := range d.items {
		if d.items[i].Tool != core.ToolStepNumber {
			continue
		}
		if d.items[i].StepNum != seq {
			changes = append(changes, stepChange{
				id:      d.items[i].ID,
				oldStep: d.items[i].StepNum,
				newStep: seq,
			})
		}
		seq++
	}
	if len(changes) == 0 {
		return false
	}
	cmd := &renumberStepsCmd{changes: changes}
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	d.redoStack = nil
	return true
}

// CanUndo reports whether there is at least one command on the undo stack.
func (d *Document) CanUndo() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.undoStack) > 0
}

// CanRedo reports whether there is at least one command on the redo stack.
func (d *Document) CanRedo() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.redoStack) > 0
}

// Undo reverts the most recent command and pushes it onto the redo stack.
func (d *Document) Undo() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	n := len(d.undoStack)
	if n == 0 {
		return false
	}
	cmd := d.undoStack[n-1]
	d.undoStack = d.undoStack[:n-1]
	cmd.undo(d)
	d.redoStack = append(d.redoStack, cmd)
	return true
}

// Redo re-applies the most recently undone command and pushes it back onto the undo stack.
func (d *Document) Redo() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	n := len(d.redoStack)
	if n == 0 {
		return false
	}
	cmd := d.redoStack[n-1]
	d.redoStack = d.redoStack[:n-1]
	cmd.redo(d)
	d.undoStack = append(d.undoStack, cmd)
	return true
}

// HitTest returns the topmost annotation ID at logical point pt, or (0, false) if none hit.
func (d *Document) HitTest(pt core.LogicalPoint) (uint64, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	for i := len(d.items) - 1; i >= 0; i-- {
		if itemHitsPoint(&d.items[i], pt) {
			return d.items[i].ID, true
		}
	}
	return 0, false
}

func effectiveStrokeWidth(item *core.AnnotationItem) float64 {
	sw := item.Style.StrokeWidth
	if sw <= 0 {
		if item.Tool == core.ToolHighlighter {
			return 16.0
		}
		return 2.0
	}
	return sw
}

func itemBoundsOrPoints(item *core.AnnotationItem) core.LogicalRect {
	r := normalizeLogicalRect(item.Bounds)
	if !r.Empty() {
		return r
	}
	if len(item.Points) >= 2 {
		return rectFromTwoPoints(item.Points[0], item.Points[1])
	}
	return r
}

func stepBadgeGeometry(item *core.AnnotationItem) (cx, cy, radius float64) {
	fontSize := item.Style.FontSize
	if fontSize <= 0 {
		fontSize = 16.0
	}
	radius = math.Max(11.0, fontSize*0.85)
	r := normalizeLogicalRect(item.Bounds)
	if !r.Empty() {
		cx = r.X + r.W/2
		cy = r.Y + r.H/2
		minHalf := math.Min(r.W, r.H) / 2
		if minHalf >= 6 {
			radius = minHalf
		}
		return cx, cy, radius
	}
	if len(item.Points) > 0 {
		return item.Points[0].X, item.Points[0].Y, radius
	}
	return 0, 0, radius
}

func textHitBounds(item *core.AnnotationItem) core.LogicalRect {
	r := normalizeLogicalRect(item.Bounds)
	if !r.Empty() {
		return r
	}
	if len(item.Points) == 0 {
		return core.LogicalRect{}
	}
	fontSize := item.Style.FontSize
	if fontSize <= 0 {
		fontSize = 16.0
	}
	lines := strings.Split(item.Text, "\n")
	maxRunes := 1
	for _, ln := range lines {
		n := len([]rune(ln))
		if n > maxRunes {
			maxRunes = n
		}
	}
	lineHeight := fontSize * 1.25
	return core.LogicalRect{
		X: item.Points[0].X,
		Y: item.Points[0].Y,
		W: float64(maxRunes) * fontSize * 0.65,
		H: float64(len(lines)) * lineHeight,
	}
}

func pointInExpandedRect(pt core.LogicalPoint, r core.LogicalRect, pad float64) bool {
	if r.W < 0 || r.H < 0 {
		r = normalizeLogicalRect(r)
	}
	return pt.X >= r.X-pad && pt.X <= r.Right()+pad && pt.Y >= r.Y-pad && pt.Y <= r.Bottom()+pad
}

func distPointToSegment(p, a, b core.LogicalPoint) float64 {
	dx := b.X - a.X
	dy := b.Y - a.Y
	lenSq := dx*dx + dy*dy
	if lenSq == 0 {
		return math.Hypot(p.X-a.X, p.Y-a.Y)
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	projX := a.X + t*dx
	projY := a.Y + t*dy
	return math.Hypot(p.X-projX, p.Y-projY)
}

func distPointToPolyline(pt core.LogicalPoint, pts []core.LogicalPoint) float64 {
	if len(pts) == 0 {
		return math.Inf(1)
	}
	if len(pts) == 1 {
		return math.Hypot(pt.X-pts[0].X, pt.Y-pts[0].Y)
	}
	minD := math.Inf(1)
	for i := 1; i < len(pts); i++ {
		d := distPointToSegment(pt, pts[i-1], pts[i])
		if d < minD {
			minD = d
		}
	}
	return minD
}

func sdRoundRect(px, py, cx, cy, hw, hh, r float64) float64 {
	if r < 0 {
		r = 0
	}
	maxR := math.Min(hw, hh)
	if r > maxR {
		r = maxR
	}
	dx := math.Abs(px-cx) - (hw - r)
	dy := math.Abs(py-cy) - (hh - r)
	outX := math.Max(dx, 0)
	outY := math.Max(dy, 0)
	outside := math.Hypot(outX, outY)
	inside := math.Min(math.Max(dx, dy), 0)
	return outside + inside - r
}

func distToEllipseBoundary(px, py, cx, cy, rx, ry float64) float64 {
	if rx <= 0 || ry <= 0 {
		return math.Inf(1)
	}
	dx := px - cx
	dy := py - cy
	nx := dx / rx
	ny := dy / ry
	val := nx*nx + ny*ny - 1.0
	gx := 2.0 * dx / (rx * rx)
	gy := 2.0 * dy / (ry * ry)
	grad := math.Hypot(gx, gy)
	if grad < 1e-9 {
		return math.Min(rx, ry)
	}
	return math.Abs(val) / grad
}

func arrowHeadPoints(start, end core.LogicalPoint, strokeWidth float64) (tip, left, right core.LogicalPoint, ok bool) {
	dx := end.X - start.X
	dy := end.Y - start.Y
	length := math.Hypot(dx, dy)
	if length < 1e-6 {
		return core.LogicalPoint{}, core.LogicalPoint{}, core.LogicalPoint{}, false
	}
	ux := dx / length
	uy := dy / length
	px := -uy
	py := ux

	headLen := math.Max(10.0, strokeWidth*3.8)
	if headLen > length*0.65 {
		headLen = length * 0.65
	}
	headHalfW := headLen * 0.45

	baseX := end.X - ux*headLen
	baseY := end.Y - uy*headLen
	return end,
		core.LogicalPoint{X: baseX + px*headHalfW, Y: baseY + py*headHalfW},
		core.LogicalPoint{X: baseX - px*headHalfW, Y: baseY - py*headHalfW},
		true
}

func pointInTriangle(p, a, b, c core.LogicalPoint) bool {
	sign := func(p1, p2, p3 core.LogicalPoint) float64 {
		return (p1.X-p3.X)*(p2.Y-p3.Y) - (p2.X-p3.X)*(p1.Y-p3.Y)
	}
	d1 := sign(p, a, b)
	d2 := sign(p, b, c)
	d3 := sign(p, c, a)
	hasNeg := (d1 < 0) || (d2 < 0) || (d3 < 0)
	hasPos := (d1 > 0) || (d2 > 0) || (d3 > 0)
	return !(hasNeg && hasPos)
}

func itemEndpoints(item *core.AnnotationItem) (core.LogicalPoint, core.LogicalPoint, bool) {
	if len(item.Points) >= 2 {
		return item.Points[0], item.Points[len(item.Points)-1], true
	}
	if !item.Bounds.Empty() || item.Bounds.W != 0 || item.Bounds.H != 0 {
		return core.LogicalPoint{X: item.Bounds.X, Y: item.Bounds.Y},
			core.LogicalPoint{X: item.Bounds.X + item.Bounds.W, Y: item.Bounds.Y + item.Bounds.H},
			true
	}
	return core.LogicalPoint{}, core.LogicalPoint{}, false
}

func itemHitsPoint(item *core.AnnotationItem, pt core.LogicalPoint) bool {
	sw := effectiveStrokeWidth(item)
	tol := math.Max(4.0, sw/2.0+3.0)

	switch item.Tool {
	case core.ToolSelect:
		return false

	case core.ToolRect:
		r := itemBoundsOrPoints(item)
		if r.W == 0 && r.H == 0 {
			return false
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		d := math.Abs(sdRoundRect(pt.X, pt.Y, cx, cy, r.W/2, r.H/2, 0))
		return d <= tol

	case core.ToolRoundRect:
		r := itemBoundsOrPoints(item)
		if r.W == 0 && r.H == 0 {
			return false
		}
		cr := math.Min(12.0, math.Min(r.W, r.H)*0.25)
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		d := math.Abs(sdRoundRect(pt.X, pt.Y, cx, cy, r.W/2, r.H/2, cr))
		return d <= tol

	case core.ToolEllipse:
		r := itemBoundsOrPoints(item)
		if r.W <= 0 || r.H <= 0 {
			return false
		}
		d := distToEllipseBoundary(pt.X, pt.Y, r.X+r.W/2, r.Y+r.H/2, r.W/2, r.H/2)
		return d <= tol

	case core.ToolLine:
		a, b, ok := itemEndpoints(item)
		if !ok {
			return false
		}
		return distPointToSegment(pt, a, b) <= tol

	case core.ToolArrow:
		a, b, ok := itemEndpoints(item)
		if !ok {
			return false
		}
		if distPointToSegment(pt, a, b) <= tol {
			return true
		}
		if tip, left, right, hasHead := arrowHeadPoints(a, b, sw); hasHead {
			if pointInTriangle(pt, tip, left, right) ||
				distPointToSegment(pt, tip, left) <= 3.0 ||
				distPointToSegment(pt, tip, right) <= 3.0 ||
				distPointToSegment(pt, left, right) <= 3.0 {
				return true
			}
		}
		return false

	case core.ToolBrush, core.ToolHighlighter:
		if len(item.Points) > 0 {
			return distPointToPolyline(pt, item.Points) <= tol
		}
		if !item.Bounds.Empty() {
			return pointInExpandedRect(pt, item.Bounds, tol)
		}
		return false

	case core.ToolText:
		r := textHitBounds(item)
		if r.Empty() {
			return false
		}
		return pointInExpandedRect(pt, r, 4.0)

	case core.ToolMosaic, core.ToolBlur:
		r := normalizeLogicalRect(item.Bounds)
		if !r.Empty() && pointInExpandedRect(pt, r, 2.0) {
			return true
		}
		if len(item.Points) > 0 {
			return distPointToPolyline(pt, item.Points) <= tol
		}
		return false

	case core.ToolStepNumber:
		cx, cy, radius := stepBadgeGeometry(item)
		return math.Hypot(pt.X-cx, pt.Y-cy) <= radius+2.0

	default:
		return false
	}
}
