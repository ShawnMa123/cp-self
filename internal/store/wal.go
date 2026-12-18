package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"cp-self/internal/model"
)

// WALOp identifies a mutation event recorded in index.wal.
type WALOp string

const (
	OpAdd    WALOp = "ADD"
	OpBump   WALOp = "BUMP"
	OpPin    WALOp = "PIN"
	OpUnpin  WALOp = "UNPIN"
	OpEdit   WALOp = "EDIT"
	OpTag    WALOp = "TAG"
	OpPaste  WALOp = "PASTE"
	OpDelete WALOp = "DELETE"
)

// WALRecord represents one JSONL entry in index.wal.
type WALRecord struct {
	Op          WALOp       `json:"op"`
	ID          int64       `json:"id,omitempty"`
	Clip        *model.Clip `json:"clip,omitempty"`
	UpdatedAt   int64       `json:"updated_at,omitempty"`
	PinOrder    int64       `json:"pin_order,omitempty"`
	Tag         string      `json:"tag,omitempty"`
	SourceApp   string      `json:"source_app,omitempty"`
	SourceTitle string      `json:"source_title,omitempty"`
	PastedAt    int64       `json:"pasted_at,omitempty"`
	BumpTime    bool        `json:"bump_time,omitempty"`
}

// WALWriter appends JSONL records to index.wal.
type WALWriter struct {
	path string
	file *os.File
}

func openWALWriter(path string) (*WALWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create wal dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open wal: %w", err)
	}
	return &WALWriter{path: path, file: f}, nil
}

func (w *WALWriter) Append(rec WALRecord) error {
	if w.file == nil {
		return errors.New("wal closed")
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal wal record: %w", err)
	}
	data = append(data, '\n')
	if _, err := w.file.Write(data); err != nil {
		return fmt.Errorf("write wal record: %w", err)
	}
	return nil
}

func (w *WALWriter) Sync() error {
	if w.file == nil {
		return nil
	}
	return w.file.Sync()
}

func (w *WALWriter) Reset() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("reset wal: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync reset wal: %w", err)
	}
	w.file = f
	return nil
}

func (w *WALWriter) Close() error {
	if w.file == nil {
		return nil
	}
	err := w.file.Sync()
	closeErr := w.file.Close()
	w.file = nil
	if err != nil {
		return err
	}
	return closeErr
}

// replayWAL reads JSONL records sequentially. A partially written or corrupted trailing line
// (e.g. due to sudden power loss) is tolerated safely without failing startup.
func replayWAL(path string, apply func(WALRecord)) (ops int, corruptedTail bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("open wal for replay: %w", err)
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var rec WALRecord
			if uerr := json.Unmarshal(trimmed, &rec); uerr != nil {
				// Tolerate a truncated/corrupted trailing entry.
				if errors.Is(readErr, io.EOF) {
					corruptedTail = true
					break
				}
				// Check if remaining bytes are whitespace only; if so, still tail corruption.
				rest, _ := io.ReadAll(reader)
				if len(bytes.TrimSpace(rest)) == 0 {
					corruptedTail = true
					break
				}
				// Skip unreadable middle line rather than losing all history.
				corruptedTail = true
			} else {
				apply(rec)
				ops++
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return ops, corruptedTail, fmt.Errorf("read wal: %w", readErr)
		}
	}
	return ops, corruptedTail, nil
}
