package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cp-self/internal/model"
)

const (
	snapshotFileName = "index.snapshot.json"
	walFileName      = "index.wal"
	snapshotVersion  = 1
)

// Options configures a Store instance.
type Options struct {
	DataDir         string
	MaxClips        int
	MaxDays         int
	MaxBlobMB       int
	CompactAfterOps int
	NowFunc         func() time.Time
}

type snapshotFile struct {
	Version      int          `json:"version"`
	NextID       int64        `json:"next_id"`
	NextPinOrder int64        `json:"next_pin_order"`
	Clips        []model.Clip `json:"clips"`
}

// Store is a crash-safe, zero-dependency clipboard history store backed by
// an atomic JSON snapshot, an append-only JSONL WAL, and SHA-256 deduplicated blobs.
type Store struct {
	mu   sync.RWMutex
	opts Options

	snapshotPath string
	walPath      string
	blobs        *BlobStore
	wal          *WALWriter

	nextID       int64
	nextPinOrder int64
	clips        []*model.Clip
	byID         map[int64]*model.Clip
	byHash       map[string]*model.Clip
	walOps       int

	// Cached immutable read-only snapshot rebuilt lazily after mutations,
	// making UI search keystrokes O(1) with zero deep-copy allocations.
	cachedView []model.Clip
	viewDirty  bool

	onChange func()
}

// Open loads snapshot + WAL from opts.DataDir and prepares the store for use.
func Open(opts Options) (*Store, error) {
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errors.New("store DataDir is required")
	}
	if opts.MaxClips <= 0 {
		opts.MaxClips = 5000
	}
	if opts.MaxBlobMB <= 0 {
		opts.MaxBlobMB = 500
	}
	if opts.CompactAfterOps <= 0 {
		opts.CompactAfterOps = 500
	}
	if opts.NowFunc == nil {
		opts.NowFunc = time.Now
	}

	if err := os.MkdirAll(opts.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	blobs, err := NewBlobStore(filepath.Join(opts.DataDir, "blobs"))
	if err != nil {
		return nil, err
	}

	s := &Store{
		opts:         opts,
		snapshotPath: filepath.Join(opts.DataDir, snapshotFileName),
		walPath:      filepath.Join(opts.DataDir, walFileName),
		blobs:        blobs,
		nextID:       1,
		nextPinOrder: 1,
		byID:         make(map[int64]*model.Clip),
		byHash:       make(map[string]*model.Clip),
		viewDirty:    true,
	}

	if err := s.loadSnapshot(); err != nil {
		return nil, err
	}

	replayed, corruptedTail, err := replayWAL(s.walPath, s.applyWALRecord)
	if err != nil {
		return nil, err
	}
	s.walOps = replayed
	s.sortClipsLocked()

	w, err := openWALWriter(s.walPath)
	if err != nil {
		return nil, err
	}
	s.wal = w

	if corruptedTail {
		if compErr := s.compactLocked(); compErr != nil {
			_ = s.wal.Close()
			return nil, fmt.Errorf("compact after wal recovery: %w", compErr)
		}
	}

	return s, nil
}

// SetOnChange registers a callback invoked after mutations commit.
func (s *Store) SetOnChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// SetLimits updates retention limits at runtime (e.g., from settings dialog).
func (s *Store) SetLimits(maxClips, maxDays, maxBlobMB int) {
	s.mu.Lock()
	if maxClips > 0 {
		s.opts.MaxClips = maxClips
	}
	if maxDays >= 0 {
		s.opts.MaxDays = maxDays
	}
	if maxBlobMB > 0 {
		s.opts.MaxBlobMB = maxBlobMB
	}
	s.mu.Unlock()
}

// Close flushes and closes the WAL. If uncompacted operations exist, it compacts cleanly.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wal == nil {
		return nil
	}
	if s.walOps > 0 {
		_ = s.compactLocked()
	}
	return s.wal.Close()
}

func (s *Store) loadSnapshot() error {
	data, err := os.ReadFile(s.snapshotPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read snapshot: %w", err)
	}
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("parse snapshot: %w", err)
	}
	if snap.NextID > s.nextID {
		s.nextID = snap.NextID
	}
	if snap.NextPinOrder > s.nextPinOrder {
		s.nextPinOrder = snap.NextPinOrder
	}
	s.clips = make([]*model.Clip, 0, len(snap.Clips))
	for i := range snap.Clips {
		c := snap.Clips[i].Clone()
		ptr := &c
		s.clips = append(s.clips, ptr)
		s.byID[ptr.ID] = ptr
		if ptr.ContentHash != "" {
			s.byHash[ptr.ContentHash] = ptr
		}
		if ptr.ID >= s.nextID {
			s.nextID = ptr.ID + 1
		}
		if ptr.PinOrder >= s.nextPinOrder {
			s.nextPinOrder = ptr.PinOrder + 1
		}
	}
	return nil
}

func (s *Store) applyWALRecord(rec WALRecord) {
	s.viewDirty = true
	switch rec.Op {
	case OpAdd:
		if rec.Clip == nil {
			return
		}
		c := rec.Clip.Clone()
		ptr := &c
		if existing, ok := s.byID[ptr.ID]; ok {
			if existing.ContentHash != "" {
				delete(s.byHash, existing.ContentHash)
			}
			*existing = *ptr
			ptr = existing
		} else {
			s.clips = append(s.clips, ptr)
			s.byID[ptr.ID] = ptr
		}
		if ptr.ContentHash != "" {
			s.byHash[ptr.ContentHash] = ptr
		}
		if ptr.ID >= s.nextID {
			s.nextID = ptr.ID + 1
		}
		if ptr.PinOrder >= s.nextPinOrder {
			s.nextPinOrder = ptr.PinOrder + 1
		}

	case OpBump:
		c, ok := s.byID[rec.ID]
		if !ok {
			return
		}
		c.UpdatedAt = rec.UpdatedAt
		if rec.SourceApp != "" {
			c.SourceApp = rec.SourceApp
		}
		if rec.SourceTitle != "" {
			c.SourceTitle = rec.SourceTitle
		}

	case OpPin:
		c, ok := s.byID[rec.ID]
		if !ok {
			return
		}
		c.Pinned = true
		c.PinOrder = rec.PinOrder
		if rec.PinOrder >= s.nextPinOrder {
			s.nextPinOrder = rec.PinOrder + 1
		}

	case OpUnpin:
		c, ok := s.byID[rec.ID]
		if !ok {
			return
		}
		c.Pinned = false
		c.PinOrder = 0

	case OpTag:
		c, ok := s.byID[rec.ID]
		if !ok {
			return
		}
		c.QuickPasteTag = rec.Tag

	case OpEdit:
		if rec.Clip == nil {
			return
		}
		c, ok := s.byID[rec.Clip.ID]
		if !ok {
			return
		}
		if c.ContentHash != "" {
			delete(s.byHash, c.ContentHash)
		}
		updated := rec.Clip.Clone()
		*c = updated
		if c.ContentHash != "" {
			s.byHash[c.ContentHash] = c
		}

	case OpPaste:
		c, ok := s.byID[rec.ID]
		if !ok {
			return
		}
		c.LastPastedAt = rec.PastedAt
		if rec.BumpTime && rec.PastedAt > c.UpdatedAt {
			c.UpdatedAt = rec.PastedAt
		}

	case OpDelete:
		s.deleteInMemoryLocked(rec.ID)
	}
}

func (s *Store) deleteInMemoryLocked(id int64) bool {
	c, ok := s.byID[id]
	if !ok {
		return false
	}
	delete(s.byID, id)
	if c.ContentHash != "" && s.byHash[c.ContentHash] == c {
		delete(s.byHash, c.ContentHash)
	}
	for i, item := range s.clips {
		if item.ID == id {
			s.clips = append(s.clips[:i], s.clips[i+1:]...)
			break
		}
	}
	return true
}

func (s *Store) sortClipsLocked() {
	sort.Slice(s.clips, func(i, j int) bool {
		a, b := s.clips[i], s.clips[j]
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		if a.Pinned && b.Pinned {
			if a.PinOrder != b.PinOrder {
				return a.PinOrder > b.PinOrder
			}
		}
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		return a.ID > b.ID
	})
}

// AddOrBump inserts a new clip or bumps an existing duplicate clip to the top.
// payloads maps FormatEntry.Name to raw format bytes; thumbPNG is optional thumbnail PNG bytes.
func (s *Store) AddOrBump(clip model.Clip, payloads map[string][]byte, thumbPNG []byte) (model.Clip, bool, error) {
	now := s.opts.NowFunc().UnixMilli()
	if clip.CreatedAt == 0 {
		clip.CreatedAt = now
	}
	if clip.UpdatedAt == 0 {
		clip.UpdatedAt = now
	}

	// Fast path check for duplicate before writing blobs.
	s.mu.Lock()
	if clip.ContentHash != "" {
		if existing, ok := s.byHash[clip.ContentHash]; ok {
			rec := WALRecord{
				Op:          OpBump,
				ID:          existing.ID,
				UpdatedAt:   now,
				SourceApp:   clip.SourceApp,
				SourceTitle: clip.SourceTitle,
			}
			if err := s.wal.Append(rec); err != nil {
				s.mu.Unlock()
				return model.Clip{}, false, err
			}
			_ = s.wal.Sync()
			s.applyWALRecord(rec)
			s.sortClipsLocked()
			s.walOps++
			if s.walOps >= s.opts.CompactAfterOps {
				_ = s.compactLocked()
			}
			res := existing.Clone()
			cb := s.onChange
			s.mu.Unlock()
			if cb != nil {
				cb()
			}
			return res, true, nil
		}
	}
	s.mu.Unlock()

	// Write blobs outside the lock to keep reads snappy.
	formats := make([]model.FormatEntry, 0, len(payloads))
	formatNames := make([]string, 0, len(payloads))
	for name := range payloads {
		formatNames = append(formatNames, name)
	}
	sort.Strings(formatNames)
	for _, name := range formatNames {
		raw := payloads[name]
		hash, size, err := s.blobs.Put(raw, ExtForFormat(name))
		if err != nil {
			return model.Clip{}, false, fmt.Errorf("store format %s blob: %w", name, err)
		}
		formats = append(formats, model.FormatEntry{
			Name:     name,
			BlobHash: hash,
			Size:     size,
		})
	}
	clip.Formats = formats

	if len(thumbPNG) > 0 {
		hash, _, err := s.blobs.Put(thumbPNG, "png")
		if err != nil {
			return model.Clip{}, false, fmt.Errorf("store thumbnail blob: %w", err)
		}
		clip.ThumbHash = hash
	}

	s.mu.Lock()
	// Re-check duplicate under lock in case of concurrent insert.
	if clip.ContentHash != "" {
		if existing, ok := s.byHash[clip.ContentHash]; ok {
			rec := WALRecord{
				Op:          OpBump,
				ID:          existing.ID,
				UpdatedAt:   now,
				SourceApp:   clip.SourceApp,
				SourceTitle: clip.SourceTitle,
			}
			if err := s.wal.Append(rec); err != nil {
				s.mu.Unlock()
				return model.Clip{}, false, err
			}
			_ = s.wal.Sync()
			s.applyWALRecord(rec)
			s.sortClipsLocked()
			s.walOps++
			res := existing.Clone()
			cb := s.onChange
			s.mu.Unlock()
			if cb != nil {
				cb()
			}
			return res, true, nil
		}
	}

	clip.ID = s.nextID
	s.nextID++
	cp := clip.Clone()
	rec := WALRecord{
		Op:   OpAdd,
		Clip: &cp,
	}
	if err := s.wal.Append(rec); err != nil {
		s.mu.Unlock()
		return model.Clip{}, false, err
	}
	_ = s.wal.Sync()
	s.applyWALRecord(rec)
	s.sortClipsLocked()
	s.walOps++

	pruned := s.pruneLocked()
	if s.walOps >= s.opts.CompactAfterOps || pruned > 0 {
		_ = s.compactLocked()
	}

	res := s.byID[clip.ID].Clone()
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return res, false, nil
}

// Get returns a copy of clip metadata by ID.
func (s *Store) Get(id int64) (model.Clip, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.byID[id]
	if !ok {
		return model.Clip{}, false
	}
	return c.Clone(), true
}

// List returns all clips in display order (pinned first, then newest first).
// The returned slice is an isolated copy safe for callers to mutate.
func (s *Store) List() []model.Clip {
	snap := s.Snapshot()
	out := make([]model.Clip, len(snap))
	for i := range snap {
		out[i] = snap[i].Clone()
	}
	return out
}

// Snapshot returns a cached, read-only slice of all clips in display order.
// Callers must NOT mutate the returned slice or its Formats elements.
// Rebuilt only when the store mutates, providing O(1) zero-alloc reads during search.
func (s *Store) Snapshot() []model.Clip {
	s.mu.RLock()
	if !s.viewDirty {
		view := s.cachedView
		s.mu.RUnlock()
		return view
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.viewDirty {
		return s.cachedView
	}
	view := make([]model.Clip, len(s.clips))
	for i, c := range s.clips {
		view[i] = c.Clone()
	}
	s.cachedView = view
	s.viewDirty = false
	return view
}

// Blobs returns the underlying content-addressed BlobStore (used by bulk importers).
func (s *Store) Blobs() *BlobStore {
	return s.blobs
}

// BulkSession provides high-throughput batched insertion (e.g. migrating large external databases)
// without per-item WAL fsync or per-item re-sorting. Call Commit() to sort, compact, and notify.
type BulkSession struct {
	store    *Store
	imported int
	skipped  int
}

// BeginBulk starts a batched import session.
func (s *Store) BeginBulk() *BulkSession {
	return &BulkSession{store: s}
}

// AddWithPayloads writes raw format payloads via PutBulk and registers clip if its ContentHash
// does not already exist in the store. Returns (inserted, error).
func (b *BulkSession) AddWithPayloads(clip model.Clip, payloads map[string][]byte, thumbPNG []byte) (bool, error) {
	s := b.store
	if clip.ContentHash != "" {
		s.mu.RLock()
		_, dup := s.byHash[clip.ContentHash]
		s.mu.RUnlock()
		if dup {
			b.skipped++
			return false, nil
		}
	}

	formats := make([]model.FormatEntry, 0, len(payloads))
	formatNames := make([]string, 0, len(payloads))
	for name := range payloads {
		formatNames = append(formatNames, name)
	}
	sort.Strings(formatNames)
	for _, name := range formatNames {
		raw := payloads[name]
		hash, size, err := s.blobs.PutBulk(raw, ExtForFormat(name))
		if err != nil {
			return false, fmt.Errorf("bulk store format %s: %w", name, err)
		}
		formats = append(formats, model.FormatEntry{
			Name:     name,
			BlobHash: hash,
			Size:     size,
		})
	}
	clip.Formats = formats

	if len(thumbPNG) > 0 {
		hash, _, err := s.blobs.PutBulk(thumbPNG, "png")
		if err != nil {
			return false, fmt.Errorf("bulk store thumb: %w", err)
		}
		clip.ThumbHash = hash
	}

	return b.AddPrestored(clip), nil
}

// AddPrestored inserts a clip whose Formats and ThumbHash blobs have already been written via Blobs().PutBulk.
// Skips duplicates by ContentHash. Returns true if inserted.
func (b *BulkSession) AddPrestored(clip model.Clip) bool {
	s := b.store
	now := s.opts.NowFunc().UnixMilli()
	if clip.CreatedAt == 0 {
		clip.CreatedAt = now
	}
	if clip.UpdatedAt == 0 {
		clip.UpdatedAt = clip.CreatedAt
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if clip.ContentHash != "" {
		if _, dup := s.byHash[clip.ContentHash]; dup {
			b.skipped++
			return false
		}
	}

	clip.ID = s.nextID
	s.nextID++
	if clip.Pinned && clip.PinOrder == 0 {
		clip.PinOrder = s.nextPinOrder
		s.nextPinOrder++
	} else if clip.PinOrder >= s.nextPinOrder {
		s.nextPinOrder = clip.PinOrder + 1
	}

	cp := clip.Clone()
	ptr := &cp
	s.clips = append(s.clips, ptr)
	s.byID[ptr.ID] = ptr
	if ptr.ContentHash != "" {
		s.byHash[ptr.ContentHash] = ptr
	}
	s.viewDirty = true
	b.imported++
	return true
}

// Commit sorts the index, persists one atomic snapshot, resets the WAL, and triggers onChange.
func (b *BulkSession) Commit(applyPrune bool) (imported, skipped int, err error) {
	s := b.store
	s.mu.Lock()
	s.sortClipsLocked()
	if applyPrune {
		s.pruneLocked()
	}
	s.viewDirty = true
	err = s.compactLocked()
	cb := s.onChange
	s.mu.Unlock()
	if err == nil && cb != nil {
		cb()
	}
	return b.imported, b.skipped, err
}

// Count returns the total number of clips in the store.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.clips)
}

// SetPinned toggles a clip's pinned state.
func (s *Store) SetPinned(id int64, pinned bool) error {
	s.mu.Lock()
	c, ok := s.byID[id]
	if !ok {
		s.mu.Unlock()
		return os.ErrNotExist
	}
	if c.Pinned == pinned {
		s.mu.Unlock()
		return nil
	}
	rec := WALRecord{ID: id}
	if pinned {
		rec.Op = OpPin
		rec.PinOrder = s.nextPinOrder
		s.nextPinOrder++
	} else {
		rec.Op = OpUnpin
	}
	if err := s.wal.Append(rec); err != nil {
		s.mu.Unlock()
		return err
	}
	_ = s.wal.Sync()
	s.applyWALRecord(rec)
	s.sortClipsLocked()
	s.walOps++
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

// UpdateTag sets or clears a clip's QuickPasteTag note.
func (s *Store) UpdateTag(id int64, tag string) error {
	tag = strings.TrimSpace(tag)
	s.mu.Lock()
	if _, ok := s.byID[id]; !ok {
		s.mu.Unlock()
		return os.ErrNotExist
	}
	rec := WALRecord{
		Op:  OpTag,
		ID:  id,
		Tag: tag,
	}
	if err := s.wal.Append(rec); err != nil {
		s.mu.Unlock()
		return err
	}
	_ = s.wal.Sync()
	s.applyWALRecord(rec)
	s.walOps++
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

// UpdateText edits a text clip's plain text payload and updates its hash, summary, and blob.
func (s *Store) UpdateText(id int64, newText string) (model.Clip, error) {
	hash, size, err := s.blobs.Put([]byte(newText), ExtForFormat(model.FormatUnicodeText))
	if err != nil {
		return model.Clip{}, err
	}
	contentHash := HashText(newText)
	inline, truncated := model.TruncateInlineText(newText)
	desc := model.BuildTextDescription(newText, model.MaxDescriptionRunes)

	s.mu.Lock()
	c, ok := s.byID[id]
	if !ok {
		s.mu.Unlock()
		return model.Clip{}, os.ErrNotExist
	}
	updated := c.Clone()
	updated.Kind = model.KindText
	updated.ContentHash = contentHash
	updated.Description = desc
	updated.InlineText = inline
	updated.TextTruncated = truncated
	updated.UpdatedAt = s.opts.NowFunc().UnixMilli()
	updated.Formats = []model.FormatEntry{
		{
			Name:     model.FormatUnicodeText,
			BlobHash: hash,
			Size:     size,
		},
	}

	rec := WALRecord{
		Op:   OpEdit,
		Clip: &updated,
	}
	if err := s.wal.Append(rec); err != nil {
		s.mu.Unlock()
		return model.Clip{}, err
	}
	_ = s.wal.Sync()
	s.applyWALRecord(rec)
	s.sortClipsLocked()
	s.walOps++
	res := s.byID[id].Clone()
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return res, nil
}

// MarkPasted records LastPastedAt and optionally bumps UpdatedAt.
func (s *Store) MarkPasted(id int64, updateTimestamp bool) error {
	s.mu.Lock()
	if _, ok := s.byID[id]; !ok {
		s.mu.Unlock()
		return os.ErrNotExist
	}
	rec := WALRecord{
		Op:       OpPaste,
		ID:       id,
		PastedAt: s.opts.NowFunc().UnixMilli(),
		BumpTime: updateTimestamp,
	}
	if err := s.wal.Append(rec); err != nil {
		s.mu.Unlock()
		return err
	}
	_ = s.wal.Sync()
	s.applyWALRecord(rec)
	if updateTimestamp {
		s.sortClipsLocked()
	}
	s.walOps++
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

// Delete removes a clip by ID.
func (s *Store) Delete(id int64) error {
	_, err := s.DeleteBatch([]int64{id})
	return err
}

// DeleteBatch removes multiple clips by ID in one transaction and returns the
// cloned deleted clips (in caller-requested order) so callers can support undo.
func (s *Store) DeleteBatch(ids []int64) ([]model.Clip, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	var deleted []model.Clip
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		c, ok := s.byID[id]
		if !ok {
			continue
		}
		rec := WALRecord{Op: OpDelete, ID: id}
		if err := s.wal.Append(rec); err != nil {
			s.mu.Unlock()
			return deleted, err
		}
		deleted = append(deleted, c.Clone())
		s.applyWALRecord(rec)
		s.walOps++
	}
	if len(deleted) == 0 {
		s.mu.Unlock()
		return nil, nil
	}
	_ = s.wal.Sync()
	// Defer blob-GC compaction on DeleteBatch so immediate Ctrl+Z undo can restore
	// deleted clips (including image blobs) losslessly.
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return deleted, nil
}

// Restore re-inserts previously deleted clips (preserving their metadata, pin state,
// and blob references) for undo support. Clips whose ID already exists are skipped.
func (s *Store) Restore(clips []model.Clip) (int, error) {
	if len(clips) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	restored := 0
	for i := range clips {
		c := clips[i].Clone()
		if c.ID <= 0 {
			c.ID = s.nextID
			s.nextID++
		}
		if _, exists := s.byID[c.ID]; exists {
			continue
		}
		rec := WALRecord{Op: OpAdd, Clip: &c}
		if err := s.wal.Append(rec); err != nil {
			s.mu.Unlock()
			return restored, err
		}
		s.applyWALRecord(rec)
		s.walOps++
		restored++
	}
	if restored == 0 {
		s.mu.Unlock()
		return 0, nil
	}
	_ = s.wal.Sync()
	s.sortClipsLocked()
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return restored, nil
}

// ClearUnpinned removes all non-pinned clips and immediately compacts + GCs orphan blobs.
func (s *Store) ClearUnpinned() (int, error) {
	s.mu.Lock()
	removed := 0
	kept := make([]*model.Clip, 0, len(s.clips))
	for _, c := range s.clips {
		if c.Pinned {
			kept = append(kept, c)
			continue
		}
		delete(s.byID, c.ID)
		if c.ContentHash != "" && s.byHash[c.ContentHash] == c {
			delete(s.byHash, c.ContentHash)
		}
		removed++
	}
	s.clips = kept
	s.viewDirty = true
	if err := s.compactLocked(); err != nil {
		s.mu.Unlock()
		return removed, err
	}
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return removed, nil
}

// StorageStats summarizes clip counts and on-disk storage consumption of the portable data directory.
type StorageStats struct {
	TotalClips    int
	PinnedClips   int
	UnpinnedClips int
	BlobBytes     int64
	TotalBytes    int64
}

// Stats returns live clip counts and exact disk usage of DataDir and its blobs subdirectory.
func (s *Store) Stats() StorageStats {
	s.mu.RLock()
	st := StorageStats{
		TotalClips: len(s.clips),
	}
	for _, c := range s.clips {
		if c.Pinned {
			st.PinnedClips++
		} else {
			st.UnpinnedClips++
		}
	}
	dataDir := s.opts.DataDir
	blobRoot := s.blobs.root
	s.mu.RUnlock()

	_ = filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			sz := info.Size()
			st.TotalBytes += sz
			if strings.HasPrefix(path, blobRoot) {
				st.BlobBytes += sz
			}
		}
		return nil
	})
	return st
}

// ReadFormatBlob reads the raw payload for a specific clipboard format of clip.
func (s *Store) ReadFormatBlob(clip *model.Clip, formatName string) ([]byte, error) {
	if clip == nil {
		return nil, errors.New("nil clip")
	}
	entry, ok := clip.FindFormat(formatName)
	if !ok {
		return nil, fmt.Errorf("format %s: %w", formatName, os.ErrNotExist)
	}
	return s.blobs.Get(entry.BlobHash, ExtForFormat(formatName))
}

// ReadThumbBlob reads the cached PNG thumbnail for an image clip.
func (s *Store) ReadThumbBlob(clip *model.Clip) ([]byte, error) {
	if clip == nil || clip.ThumbHash == "" {
		return nil, os.ErrNotExist
	}
	return s.blobs.Get(clip.ThumbHash, "png")
}

// ReadFullText returns the full UTF-8 text of a clip, reading from the blob only if truncated.
func (s *Store) ReadFullText(clip *model.Clip) (string, error) {
	if clip == nil {
		return "", errors.New("nil clip")
	}
	if !clip.TextTruncated && clip.InlineText != "" {
		return clip.InlineText, nil
	}
	if data, err := s.ReadFormatBlob(clip, model.FormatUnicodeText); err == nil {
		return string(data), nil
	}
	if clip.InlineText != "" {
		return clip.InlineText, nil
	}
	return clip.Description, nil
}

// Compact atomically writes a clean snapshot, truncates the WAL, and garbage-collects orphan blobs.
func (s *Store) Compact() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compactLocked()
}

// Prune enforces MaxClips, MaxDays, and MaxBlobMB limits on non-pinned items and runs compaction if needed.
func (s *Store) Prune() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := s.pruneLocked()
	if removed > 0 {
		if err := s.compactLocked(); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (s *Store) pruneLocked() int {
	nowMs := s.opts.NowFunc().UnixMilli()
	var cutoffMs int64
	if s.opts.MaxDays > 0 {
		cutoffMs = nowMs - int64(s.opts.MaxDays)*24*int64(time.Hour/time.Millisecond)
	}

	removed := 0
	var kept []*model.Clip
	nonPinnedKept := 0
	for _, c := range s.clips {
		if c.Pinned {
			kept = append(kept, c)
			continue
		}
		if cutoffMs > 0 && c.UpdatedAt < cutoffMs {
			delete(s.byID, c.ID)
			if c.ContentHash != "" && s.byHash[c.ContentHash] == c {
				delete(s.byHash, c.ContentHash)
			}
			removed++
			continue
		}
		if s.opts.MaxClips > 0 && nonPinnedKept >= s.opts.MaxClips {
			delete(s.byID, c.ID)
			if c.ContentHash != "" && s.byHash[c.ContentHash] == c {
				delete(s.byHash, c.ContentHash)
			}
			removed++
			continue
		}
		nonPinnedKept++
		kept = append(kept, c)
	}
	s.clips = kept

	// Enforce MaxBlobMB budget by evicting oldest non-pinned clips.
	if s.opts.MaxBlobMB > 0 {
		maxBytes := int64(s.opts.MaxBlobMB) * 1024 * 1024
		var total int64
		for _, c := range s.clips {
			total += c.PrimarySize()
		}
		for i := len(s.clips) - 1; i >= 0 && total > maxBytes; i-- {
			c := s.clips[i]
			if c.Pinned {
				continue
			}
			total -= c.PrimarySize()
			delete(s.byID, c.ID)
			if c.ContentHash != "" && s.byHash[c.ContentHash] == c {
				delete(s.byHash, c.ContentHash)
			}
			s.clips = append(s.clips[:i], s.clips[i+1:]...)
			removed++
		}
	}

	if removed > 0 {
		s.viewDirty = true
	}
	return removed
}

func (s *Store) compactLocked() error {
	s.sortClipsLocked()
	snap := snapshotFile{
		Version:      snapshotVersion,
		NextID:       s.nextID,
		NextPinOrder: s.nextPinOrder,
		Clips:        make([]model.Clip, len(s.clips)),
	}
	referenced := make(map[string]struct{}, len(s.clips)*2)
	for i, c := range s.clips {
		snap.Clips[i] = c.Clone()
		if c.ThumbHash != "" {
			referenced[c.ThumbHash] = struct{}{}
		}
		for _, f := range c.Formats {
			if f.BlobHash != "" {
				referenced[f.BlobHash] = struct{}{}
			}
		}
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("marshal snapshot: %w", err)
	}

	tmp := s.snapshotPath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create temp snapshot: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("write temp snapshot: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("sync temp snapshot: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("close temp snapshot: %w", err)
	}
	if err := os.Rename(tmp, s.snapshotPath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace snapshot: %w", err)
	}

	if err := s.wal.Reset(); err != nil {
		return err
	}
	s.walOps = 0

	_, _, _ = s.blobs.GC(referenced)
	return nil
}

// HashText computes a canonical SHA-256 content hash for plain text clips.
func HashText(text string) string {
	h := sha256.New()
	h.Write([]byte("text:"))
	h.Write([]byte(text))
	return hex.EncodeToString(h.Sum(nil))
}

// HashFiles computes a canonical SHA-256 content hash for a file path list.
func HashFiles(paths []string) string {
	h := sha256.New()
	h.Write([]byte("files:"))
	for _, p := range paths {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
