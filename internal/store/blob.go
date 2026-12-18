package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"cp-self/internal/model"
)

// BlobStore manages content-addressed binary payloads under <dataDir>/blobs/<sha256[:2]>/<sha256>.<ext>.
type BlobStore struct {
	root        string
	shardMu     sync.RWMutex
	createdDirs map[string]struct{}
}

// NewBlobStore initializes a BlobStore at root.
func NewBlobStore(root string) (*BlobStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create blob dir: %w", err)
	}
	return &BlobStore{
		root:        root,
		createdDirs: make(map[string]struct{}, 256),
	}, nil
}

func (b *BlobStore) ensureShardDir(dir string) error {
	b.shardMu.RLock()
	_, ok := b.createdDirs[dir]
	b.shardMu.RUnlock()
	if ok {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b.shardMu.Lock()
	b.createdDirs[dir] = struct{}{}
	b.shardMu.Unlock()
	return nil
}

// ExtForFormat maps canonical clipboard format names to readable blob file extensions.
func ExtForFormat(formatName string) string {
	switch formatName {
	case model.FormatUnicodeText:
		return "txt"
	case model.FormatPNG, "thumb":
		return "png"
	case model.FormatHTML:
		return "html"
	case model.FormatRTF:
		return "rtf"
	case model.FormatHDROP:
		return "hdrop"
	case model.FormatDIB, model.FormatDIBV5:
		return "dib"
	default:
		return "bin"
	}
}

func (b *BlobStore) blobPath(hash, ext string) string {
	shard := "00"
	if len(hash) >= 2 {
		shard = hash[:2]
	}
	if ext == "" {
		ext = "bin"
	}
	return filepath.Join(b.root, shard, hash+"."+ext)
}

// Put stores data content-addressed by its SHA-256 hex digest with full fsync durability.
// Existing identical blobs are deduplicated without rewriting.
func (b *BlobStore) Put(data []byte, ext string) (string, int64, error) {
	return b.putInternal(data, ext, true)
}

// PutBulk stores data content-addressed without per-file fsync for high-throughput bulk imports.
// Callers must follow a bulk session with Store.Compact() to commit durable metadata.
func (b *BlobStore) PutBulk(data []byte, ext string) (string, int64, error) {
	return b.putInternal(data, ext, false)
}

func (b *BlobStore) putInternal(data []byte, ext string, doSync bool) (string, int64, error) {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	size := int64(len(data))

	dst := b.blobPath(hash, ext)
	if _, err := os.Stat(dst); err == nil {
		return hash, size, nil
	}

	dir := filepath.Dir(dst)
	if err := b.ensureShardDir(dir); err != nil {
		return "", 0, fmt.Errorf("create blob shard dir: %w", err)
	}

	tmp, err := os.CreateTemp(dir, hash+".*.tmp")
	if err != nil {
		return "", 0, fmt.Errorf("create temp blob: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("write temp blob: %w", err)
	}
	if doSync {
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return "", 0, fmt.Errorf("sync temp blob: %w", err)
		}
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("close temp blob: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		if _, statErr := os.Stat(dst); statErr == nil {
			return hash, size, nil
		}
		return "", 0, fmt.Errorf("commit blob: %w", err)
	}
	return hash, size, nil
}

// Get loads the raw bytes of a blob by hash and optional extension hint.
func (b *BlobStore) Get(hash, ext string) ([]byte, error) {
	if len(hash) < 2 {
		return nil, fmt.Errorf("invalid blob hash %q", hash)
	}
	if ext != "" {
		data, err := os.ReadFile(b.blobPath(hash, ext))
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}

	// Fallback: search the shard directory for <hash>.*
	shardDir := filepath.Join(b.root, hash[:2])
	entries, err := os.ReadDir(shardDir)
	if err != nil {
		return nil, fmt.Errorf("read blob %s: %w", hash, err)
	}
	prefix := hash + "."
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && !strings.HasSuffix(e.Name(), ".tmp") {
			return os.ReadFile(filepath.Join(shardDir, e.Name()))
		}
	}
	return nil, fmt.Errorf("blob %s: %w", hash, os.ErrNotExist)
}

// GC deletes unreferenced blobs and stale temp files, returning removed count and freed bytes.
func (b *BlobStore) GC(referenced map[string]struct{}) (int, int64, error) {
	var removed int
	var freed int64

	err := filepath.WalkDir(b.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".tmp") {
			if info, statErr := d.Info(); statErr == nil {
				freed += info.Size()
			}
			_ = os.Remove(path)
			removed++
			return nil
		}
		stem := name
		if dot := strings.IndexByte(name, '.'); dot > 0 {
			stem = name[:dot]
		}
		if _, ok := referenced[stem]; ok {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			freed += info.Size()
		}
		if rmErr := os.Remove(path); rmErr == nil {
			removed++
		}
		return nil
	})
	return removed, freed, err
}

// TotalBytes computes the total disk usage of blobs under root.
func (b *BlobStore) TotalBytes() int64 {
	var total int64
	_ = filepath.WalkDir(b.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
