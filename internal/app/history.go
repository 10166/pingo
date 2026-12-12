package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/10166/pingo/internal/core"
)

const maxThumbnailEdge = 240

var _ core.HistoryStore = (*DiskHistoryStore)(nil)

type historyIndex struct {
	Entries []core.HistoryEntry `json:"entries"`
}

// DiskHistoryStore implements core.HistoryStore using disk-backed full PNGs,
// <=240px aspect-preserved thumbnail PNGs, and an atomic history.json index.
// Zero full-size or thumbnail images are cached in memory.
type DiskHistoryStore struct {
	mu         sync.RWMutex
	dir        string
	imagesDir  string
	thumbsDir  string
	indexPath  string
	maxEntries int
	entries    []core.HistoryEntry
	seq        atomic.Uint64
}

// NewDiskHistoryStore initializes or loads a disk-backed LRU history store at dir.
func NewDiskHistoryStore(dir string, maxEntries int) (*DiskHistoryStore, error) {
	if dir == "" {
		return nil, errors.New("history directory cannot be empty")
	}
	if maxEntries < 0 {
		maxEntries = 0
	}
	imagesDir := filepath.Join(dir, "images")
	thumbsDir := filepath.Join(dir, "thumbs")
	if err := os.MkdirAll(imagesDir, 0o755); err != nil {
		return nil, fmt.Errorf("create history images dir: %w", err)
	}
	if err := os.MkdirAll(thumbsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create history thumbs dir: %w", err)
	}

	s := &DiskHistoryStore{
		dir:        dir,
		imagesDir:  imagesDir,
		thumbsDir:  thumbsDir,
		indexPath:  filepath.Join(dir, "history.json"),
		maxEntries: maxEntries,
	}
	if err := s.loadIndex(); err != nil {
		return nil, err
	}
	if err := s.evictExcessLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// MaxEntries returns the configured maximum number of retained entries.
func (s *DiskHistoryStore) MaxEntries() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.maxEntries
}

// SetMaxEntries updates the LRU capacity and immediately evicts older entries if needed.
func (s *DiskHistoryStore) SetMaxEntries(maxEntries int) error {
	if maxEntries < 0 {
		maxEntries = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxEntries = maxEntries
	return s.evictExcessLocked()
}

// Add persists img and a max-240px thumbnail to disk, prepends metadata to the LRU index,
// and evicts oldest entries exceeding MaxEntries.
func (s *DiskHistoryStore) Add(img *image.NRGBA, appName string) (core.HistoryEntry, error) {
	if img == nil || img.Bounds().Empty() {
		return core.HistoryEntry{}, errors.New("cannot add nil or empty image to history")
	}

	now := time.Now().UTC()
	seq := s.seq.Add(1)
	id := fmt.Sprintf("%d_%06d", now.UnixNano(), seq)
	fullPath := filepath.Join(s.imagesDir, id+".png")
	thumbPath := filepath.Join(s.thumbsDir, id+".png")

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	thumb := resizeThumbnail(img, maxThumbnailEdge)

	// Encode and write PNG files outside the store mutex so concurrent callers don't stall on PNG compression.
	byteSize, err := writePNGAtomic(fullPath, img)
	if err != nil {
		return core.HistoryEntry{}, fmt.Errorf("write full history png: %w", err)
	}
	if _, err := writePNGAtomic(thumbPath, thumb); err != nil {
		_ = os.Remove(fullPath)
		return core.HistoryEntry{}, fmt.Errorf("write thumbnail history png: %w", err)
	}

	entry := core.HistoryEntry{
		ID:        id,
		CreatedAt: now,
		Width:     w,
		Height:    h,
		FilePath:  fullPath,
		ThumbPath: thumbPath,
		ByteSize:  byteSize,
		AppName:   appName,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.maxEntries == 0 {
		_ = os.Remove(fullPath)
		_ = os.Remove(thumbPath)
		return entry, nil
	}

	s.entries = append([]core.HistoryEntry{entry}, s.entries...)
	if err := s.evictExcessLocked(); err != nil {
		return entry, err
	}
	return entry, nil
}

// List returns a copy of stored history metadata (most recent first).
func (s *DiskHistoryStore) List() ([]core.HistoryEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]core.HistoryEntry, len(s.entries))
	copy(out, s.entries)
	return out, nil
}

// LoadThumbnail decodes the thumbnail PNG from disk on demand without caching it in memory.
func (s *DiskHistoryStore) LoadThumbnail(id string) (*image.NRGBA, error) {
	path, err := s.lookupPath(id, true)
	if err != nil {
		return nil, err
	}
	return decodePNGAsNRGBA(path)
}

// LoadFull decodes the full-resolution PNG from disk on demand without caching it in memory.
func (s *DiskHistoryStore) LoadFull(id string) (*image.NRGBA, error) {
	path, err := s.lookupPath(id, false)
	if err != nil {
		return nil, err
	}
	return decodePNGAsNRGBA(path)
}

// Delete removes a single history entry and deletes its disk image files.
func (s *DiskHistoryStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i, e := range s.entries {
		if e.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("history entry %q not found", id)
	}

	removed := s.entries[idx]
	s.entries = append(s.entries[:idx], s.entries[idx+1:]...)
	if err := s.saveIndexLocked(); err != nil {
		return err
	}
	removeEntryFiles(removed)
	return nil
}

// Clear removes all history entries and deletes all persisted image and thumbnail files.
func (s *DiskHistoryStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	old := s.entries
	s.entries = nil
	if err := s.saveIndexLocked(); err != nil {
		return err
	}
	for _, e := range old {
		removeEntryFiles(e)
	}
	return nil
}

func (s *DiskHistoryStore) lookupPath(id string, thumb bool) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, e := range s.entries {
		if e.ID == id {
			if thumb {
				return e.ThumbPath, nil
			}
			return e.FilePath, nil
		}
	}
	return "", fmt.Errorf("history entry %q not found", id)
}

func (s *DiskHistoryStore) loadIndex() error {
	data, err := os.ReadFile(s.indexPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.entries = nil
			return nil
		}
		return fmt.Errorf("read history index: %w", err)
	}
	if len(data) == 0 {
		s.entries = nil
		return nil
	}
	var idx historyIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return fmt.Errorf("parse history index: %w", err)
	}
	s.entries = idx.Entries
	return nil
}

func (s *DiskHistoryStore) evictExcessLocked() error {
	var evicted []core.HistoryEntry
	if len(s.entries) > s.maxEntries {
		evicted = append(evicted, s.entries[s.maxEntries:]...)
		s.entries = append([]core.HistoryEntry(nil), s.entries[:s.maxEntries]...)
	}
	if err := s.saveIndexLocked(); err != nil {
		return err
	}
	for _, e := range evicted {
		removeEntryFiles(e)
	}
	return nil
}

func (s *DiskHistoryStore) saveIndexLocked() error {
	idx := historyIndex{Entries: s.entries}
	if idx.Entries == nil {
		idx.Entries = []core.HistoryEntry{}
	}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal history index: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(s.dir, ".history-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create temp history index: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp history index: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp history index: %w", err)
	}
	if err := os.Rename(tmpPath, s.indexPath); err != nil {
		return fmt.Errorf("rename history index: %w", err)
	}
	cleanup = false
	return nil
}

func removeEntryFiles(e core.HistoryEntry) {
	if e.FilePath != "" {
		_ = os.Remove(e.FilePath)
	}
	if e.ThumbPath != "" {
		_ = os.Remove(e.ThumbPath)
	}
}

func writePNGAtomic(path string, img image.Image) (int64, error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".img-*.png.tmp")
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(tmp, img); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	info, statErr := tmp.Stat()
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return 0, err
	}
	cleanup = false
	if statErr == nil {
		return info.Size(), nil
	}
	return 0, nil
}

func decodePNGAsNRGBA(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open history png %q: %w", path, err)
	}
	defer f.Close()

	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode history png %q: %w", path, err)
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba, nil
	}
	b := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst, nil
}

// resizeThumbnail downscales src to fit within maxEdge x maxEdge while preserving aspect ratio.
func resizeThumbnail(src *image.NRGBA, maxEdge int) *image.NRGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}
	if sw <= maxEdge && sh <= maxEdge {
		dst := image.NewNRGBA(image.Rect(0, 0, sw, sh))
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
		return dst
	}

	var dw, dh int
	if sw >= sh {
		dw = maxEdge
		dh = int(math.Round(float64(sh) * float64(maxEdge) / float64(sw)))
	} else {
		dh = maxEdge
		dw = int(math.Round(float64(sw) * float64(maxEdge) / float64(sh)))
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}

	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	scaleX := float64(sw) / float64(dw)
	scaleY := float64(sh) / float64(dh)

	for y := 0; y < dh; y++ {
		sy0 := int(math.Floor(float64(y) * scaleY))
		sy1 := int(math.Ceil(float64(y+1) * scaleY))
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > sh {
			sy1 = sh
		}
		for x := 0; x < dw; x++ {
			sx0 := int(math.Floor(float64(x) * scaleX))
			sx1 := int(math.Ceil(float64(x+1) * scaleX))
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > sw {
				sx1 = sw
			}
			var rSum, gSum, bSum, aSum, count int
			for sy := sy0; sy < sy1; sy++ {
				rowOff := (b.Min.Y + sy - src.Rect.Min.Y) * src.Stride
				for sx := sx0; sx < sx1; sx++ {
					off := rowOff + (b.Min.X+sx-src.Rect.Min.X)*4
					rSum += int(src.Pix[off])
					gSum += int(src.Pix[off+1])
					bSum += int(src.Pix[off+2])
					aSum += int(src.Pix[off+3])
					count++
				}
			}
			dOff := y*dst.Stride + x*4
			if count > 0 {
				dst.Pix[dOff] = uint8(rSum / count)
				dst.Pix[dOff+1] = uint8(gSum / count)
				dst.Pix[dOff+2] = uint8(bSum / count)
				dst.Pix[dOff+3] = uint8(aSum / count)
			}
		}
	}
	return dst
}
