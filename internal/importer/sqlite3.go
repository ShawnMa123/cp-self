package importer

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"unicode/utf16"
)

const (
	sqliteHeaderMagic = "SQLite format 3\x00"
	walMagicLE        = 0x377f0682
	walMagicBE        = 0x377f0683

	pageTypeInteriorTable = 0x05
	pageTypeLeafTable     = 0x0D

	encodingUTF8    = 1
	encodingUTF16LE = 2
	encodingUTF16BE = 3

	maxCachedPages = 256
)

// ValueKind identifies the dynamic SQLite storage class of a decoded column value.
type ValueKind uint8

const (
	ValNull ValueKind = iota
	ValInt
	ValFloat
	ValText
	ValBlob
)

// Value holds one decoded cell value from a SQLite 3 table record.
type Value struct {
	Kind  ValueKind
	Int   int64
	Float float64
	Text  string
	Blob  []byte
}

func (v Value) AsInt64() int64 {
	if v.Kind == ValInt {
		return v.Int
	}
	if v.Kind == ValFloat {
		return int64(v.Float)
	}
	return 0
}

func (v Value) AsString() string {
	switch v.Kind {
	case ValText:
		return v.Text
	case ValBlob:
		return string(v.Blob)
	default:
		return ""
	}
}

func (v Value) AsBytes() []byte {
	switch v.Kind {
	case ValBlob:
		return v.Blob
	case ValText:
		return []byte(v.Text)
	default:
		return nil
	}
}

type tableSchema struct {
	Name     string
	RootPage uint32
	Columns  []string
	ColIndex map[string]int
}

// SQLiteReader is a zero-dependency, read-only, streaming SQLite 3 file parser
// supporting standard Table B-Trees, multi-page overflow BLOBs, and WAL sidecar frames.
type SQLiteReader struct {
	dbFile     *os.File
	walFile    *os.File
	pageSize   int
	usableSize int
	encoding   uint32

	walPages map[uint32]int64 // pgno -> byte offset of page data in walFile

	// Small bounded page cache (~1MB) to keep interior B-Tree pages hot while streaming 2GB DBs.
	cacheOrder []uint32
	cache      map[uint32][]byte

	tables map[string]*tableSchema
}

// OpenSQLite opens a SQLite 3 database file read-only and parses sqlite_master.
// If a valid sidecar "<path>-wal" file exists, committed WAL frames are overlaid transparently.
func OpenSQLite(path string) (*SQLiteReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite file: %w", err)
	}

	var hdr [100]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("read sqlite header: %w", err)
	}
	if string(hdr[0:16]) != sqliteHeaderMagic {
		_ = f.Close()
		return nil, errors.New("not a valid SQLite 3 database file")
	}

	rawPageSize := int(binary.BigEndian.Uint16(hdr[16:18]))
	if rawPageSize == 1 {
		rawPageSize = 65536
	}
	if rawPageSize < 512 || rawPageSize > 65536 || (rawPageSize&(rawPageSize-1)) != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("invalid sqlite page size: %d", rawPageSize)
	}

	reserved := int(hdr[20])
	usable := rawPageSize - reserved
	if usable < 480 {
		_ = f.Close()
		return nil, fmt.Errorf("invalid sqlite usable page size: %d", usable)
	}

	enc := binary.BigEndian.Uint32(hdr[56:60])
	if enc == 0 {
		enc = encodingUTF8
	}

	r := &SQLiteReader{
		dbFile:     f,
		pageSize:   rawPageSize,
		usableSize: usable,
		encoding:   enc,
		walPages:   make(map[uint32]int64),
		cache:      make(map[uint32][]byte, maxCachedPages),
		tables:     make(map[string]*tableSchema),
	}

	// Best-effort overlay of committed frames from "<path>-wal" if present.
	r.loadWALSidecar(path + "-wal")

	if err := r.loadSchema(); err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}

// Close closes the underlying database (and optional WAL) file handles.
func (r *SQLiteReader) Close() error {
	var err1, err2 error
	if r.walFile != nil {
		err1 = r.walFile.Close()
		r.walFile = nil
	}
	if r.dbFile != nil {
		err2 = r.dbFile.Close()
		r.dbFile = nil
	}
	if err2 != nil {
		return err2
	}
	return err1
}

// TableColumns returns the lowercase-indexed column list for tableName.
func (r *SQLiteReader) TableSchema(tableName string) (*tableSchema, bool) {
	ts, ok := r.tables[strings.ToLower(tableName)]
	return ts, ok
}

func (r *SQLiteReader) loadWALSidecar(walPath string) {
	wf, err := os.Open(walPath)
	if err != nil {
		return
	}
	info, err := wf.Stat()
	if err != nil || info.Size() < int64(32+24+r.pageSize) {
		_ = wf.Close()
		return
	}

	var hdr [32]byte
	if _, err := io.ReadFull(wf, hdr[:]); err != nil {
		_ = wf.Close()
		return
	}
	magic := binary.BigEndian.Uint32(hdr[0:4])
	var bigEndianCksum bool
	switch magic {
	case walMagicLE:
		bigEndianCksum = false
	case walMagicBE:
		bigEndianCksum = true
	default:
		_ = wf.Close()
		return
	}

	walPageSize := int(binary.BigEndian.Uint32(hdr[8:12]))
	if walPageSize != r.pageSize {
		_ = wf.Close()
		return
	}

	salt1 := binary.BigEndian.Uint32(hdr[16:20])
	salt2 := binary.BigEndian.Uint32(hdr[20:24])
	wantS0 := binary.BigEndian.Uint32(hdr[24:28])
	wantS1 := binary.BigEndian.Uint32(hdr[28:32])
	s0, s1 := walChecksum(hdr[0:24], 0, 0, bigEndianCksum)
	if s0 != wantS0 || s1 != wantS1 {
		_ = wf.Close()
		return
	}

	type pendingFrame struct {
		pgno   uint32
		offset int64
	}
	var pending []pendingFrame
	frameHdr := make([]byte, 24)
	pageBuf := make([]byte, r.pageSize)
	offset := int64(32)
	frameTotal := int64(24 + r.pageSize)

	for offset+frameTotal <= info.Size() {
		if _, err := wf.ReadAt(frameHdr, offset); err != nil {
			break
		}
		fSalt1 := binary.BigEndian.Uint32(frameHdr[8:12])
		fSalt2 := binary.BigEndian.Uint32(frameHdr[12:16])
		if fSalt1 != salt1 || fSalt2 != salt2 {
			break
		}
		if _, err := wf.ReadAt(pageBuf, offset+24); err != nil {
			break
		}
		s0, s1 = walChecksum(frameHdr[0:8], s0, s1, bigEndianCksum)
		s0, s1 = walChecksum(pageBuf, s0, s1, bigEndianCksum)
		fS0 := binary.BigEndian.Uint32(frameHdr[16:20])
		fS1 := binary.BigEndian.Uint32(frameHdr[20:24])
		if s0 != fS0 || s1 != fS1 {
			break
		}

		pgno := binary.BigEndian.Uint32(frameHdr[0:4])
		commitSize := binary.BigEndian.Uint32(frameHdr[4:8])
		pending = append(pending, pendingFrame{pgno: pgno, offset: offset + 24})
		if commitSize > 0 {
			for _, pf := range pending {
				r.walPages[pf.pgno] = pf.offset
			}
			pending = pending[:0]
		}
		offset += frameTotal
	}

	if len(r.walPages) > 0 {
		r.walFile = wf
	} else {
		_ = wf.Close()
	}
}

func walChecksum(data []byte, s0, s1 uint32, bigEndian bool) (uint32, uint32) {
	for i := 0; i+8 <= len(data); i += 8 {
		var x0, x1 uint32
		if bigEndian {
			x0 = binary.BigEndian.Uint32(data[i : i+4])
			x1 = binary.BigEndian.Uint32(data[i+4 : i+8])
		} else {
			x0 = binary.LittleEndian.Uint32(data[i : i+4])
			x1 = binary.LittleEndian.Uint32(data[i+4 : i+8])
		}
		s0 += x0 + s1
		s1 += x1 + s0
	}
	return s0, s1
}

func (r *SQLiteReader) readPage(pgno uint32, cacheIt bool) ([]byte, error) {
	if pgno == 0 {
		return nil, errors.New("invalid sqlite page number 0")
	}
	if p, ok := r.cache[pgno]; ok {
		return p, nil
	}

	buf := make([]byte, r.pageSize)
	if walOff, ok := r.walPages[pgno]; ok && r.walFile != nil {
		if _, err := r.walFile.ReadAt(buf, walOff); err != nil {
			return nil, fmt.Errorf("read wal page %d: %w", pgno, err)
		}
	} else {
		off := int64(pgno-1) * int64(r.pageSize)
		if _, err := r.dbFile.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("read db page %d: %w", pgno, err)
		}
	}

	if cacheIt {
		if len(r.cacheOrder) >= maxCachedPages {
			evict := r.cacheOrder[0]
			r.cacheOrder = r.cacheOrder[1:]
			delete(r.cache, evict)
		}
		r.cacheOrder = append(r.cacheOrder, pgno)
		r.cache[pgno] = buf
	}
	return buf, nil
}

func (r *SQLiteReader) loadSchema() error {
	return r.walkTableBTree(1, 0, func(_ int64, vals []Value) error {
		if len(vals) < 5 {
			return nil
		}
		objType := strings.ToLower(vals[0].AsString())
		if objType != "table" {
			return nil
		}
		name := vals[1].AsString()
		rootPage := uint32(vals[3].AsInt64())
		createSQL := vals[4].AsString()
		if name == "" || rootPage == 0 {
			return nil
		}
		cols := parseCreateTableColumns(createSQL)
		idx := make(map[string]int, len(cols))
		for i, c := range cols {
			idx[strings.ToLower(c)] = i
		}
		r.tables[strings.ToLower(name)] = &tableSchema{
			Name:     name,
			RootPage: rootPage,
			Columns:  cols,
			ColIndex: idx,
		}
		return nil
	})
}

// StreamTable iterates every row in tableName in B-Tree order without loading the table into memory.
func (r *SQLiteReader) StreamTable(tableName string, fn func(rowid int64, cols []Value) error) error {
	ts, ok := r.tables[strings.ToLower(tableName)]
	if !ok {
		return fmt.Errorf("sqlite table %q not found", tableName)
	}
	return r.walkTableBTree(ts.RootPage, 0, fn)
}

func (r *SQLiteReader) walkTableBTree(pgno uint32, depth int, fn func(rowid int64, cols []Value) error) error {
	if depth > 64 {
		return fmt.Errorf("sqlite btree depth limit exceeded at page %d", pgno)
	}
	page, err := r.readPage(pgno, depth < 3)
	if err != nil {
		return err
	}

	hdrOff := 0
	if pgno == 1 {
		hdrOff = 100
	}
	if hdrOff+8 > len(page) {
		return fmt.Errorf("corrupt page %d header", pgno)
	}

	pageType := page[hdrOff]
	cellCount := int(binary.BigEndian.Uint16(page[hdrOff+3 : hdrOff+5]))

	switch pageType {
	case pageTypeInteriorTable:
		if hdrOff+12+cellCount*2 > len(page) {
			return fmt.Errorf("corrupt interior page %d cell pointers", pgno)
		}
		rightChild := binary.BigEndian.Uint32(page[hdrOff+8 : hdrOff+12])
		ptrBase := hdrOff + 12
		for i := 0; i < cellCount; i++ {
			cellOff := int(binary.BigEndian.Uint16(page[ptrBase+i*2 : ptrBase+i*2+2]))
			if cellOff+4 > len(page) {
				return fmt.Errorf("corrupt interior cell offset on page %d", pgno)
			}
			leftChild := binary.BigEndian.Uint32(page[cellOff : cellOff+4])
			if err := r.walkTableBTree(leftChild, depth+1, fn); err != nil {
				return err
			}
		}
		if rightChild != 0 {
			return r.walkTableBTree(rightChild, depth+1, fn)
		}
		return nil

	case pageTypeLeafTable:
		if hdrOff+8+cellCount*2 > len(page) {
			return fmt.Errorf("corrupt leaf page %d cell pointers", pgno)
		}
		ptrBase := hdrOff + 8
		for i := 0; i < cellCount; i++ {
			cellOff := int(binary.BigEndian.Uint16(page[ptrBase+i*2 : ptrBase+i*2+2]))
			if cellOff >= len(page) {
				continue
			}
			rowid, payload, err := r.readLeafCell(page, cellOff)
			if err != nil {
				return fmt.Errorf("page %d cell %d: %w", pgno, i, err)
			}
			vals, err := r.decodeRecord(payload)
			if err != nil {
				return fmt.Errorf("page %d rowid %d decode: %w", pgno, rowid, err)
			}
			if err := fn(rowid, vals); err != nil {
				return err
			}
		}
		return nil

	default:
		return fmt.Errorf("unexpected sqlite table page type 0x%02X on page %d", pageType, pgno)
	}
}

func (r *SQLiteReader) readLeafCell(page []byte, off int) (int64, []byte, error) {
	payloadSizeU, n1 := readVarint(page[off:])
	if n1 == 0 {
		return 0, nil, errors.New("truncated payload size varint")
	}
	off += n1

	rowidU, n2 := readVarint(page[off:])
	if n2 == 0 {
		return 0, nil, errors.New("truncated rowid varint")
	}
	off += n2

	p := int(payloadSizeU)
	rowid := int64(rowidU)
	if p < 0 || p > 512*1024*1024 {
		return 0, nil, fmt.Errorf("payload size out of bounds: %d", p)
	}

	// Official SQLite 3 table leaf local payload calculation.
	u := r.usableSize
	x := u - 35
	localLen := p
	if p > x {
		m := ((u - 12) * 32 / 255) - 23
		k := m + ((p - m) % (u - 4))
		if k <= x {
			localLen = k
		} else {
			localLen = m
		}
	}

	if off+localLen > len(page) {
		return 0, nil, errors.New("truncated local cell payload")
	}
	if localLen == p {
		return rowid, page[off : off+localLen], nil
	}

	// Multi-page overflow chain.
	if off+localLen+4 > len(page) {
		return 0, nil, errors.New("truncated overflow page pointer")
	}
	out := make([]byte, p)
	copy(out, page[off:off+localLen])
	written := localLen
	nextPg := binary.BigEndian.Uint32(page[off+localLen : off+localLen+4])

	maxChunk := u - 4
	hops := 0
	for written < p && nextPg != 0 {
		hops++
		if hops > 150000 {
			return 0, nil, errors.New("overflow page chain cycle detected")
		}
		ovPage, err := r.readPage(nextPg, false)
		if err != nil {
			return 0, nil, err
		}
		nextPg = binary.BigEndian.Uint32(ovPage[0:4])
		need := p - written
		if need > maxChunk {
			need = maxChunk
		}
		if 4+need > len(ovPage) {
			return 0, nil, errors.New("truncated overflow page payload")
		}
		copy(out[written:written+need], ovPage[4:4+need])
		written += need
	}
	if written < p {
		return 0, nil, fmt.Errorf("incomplete overflow payload: got %d/%d bytes", written, p)
	}
	return rowid, out, nil
}

func (r *SQLiteReader) decodeRecord(payload []byte) ([]Value, error) {
	if len(payload) == 0 {
		return nil, nil
	}
	hdrLenU, n := readVarint(payload)
	if n == 0 {
		return nil, errors.New("invalid record header varint")
	}
	hdrLen := int(hdrLenU)
	if hdrLen < n || hdrLen > len(payload) {
		return nil, fmt.Errorf("invalid record header length %d (payload %d)", hdrLen, len(payload))
	}

	var serialTypes []uint64
	pos := n
	for pos < hdrLen {
		st, consumed := readVarint(payload[pos:hdrLen])
		if consumed == 0 {
			return nil, errors.New("truncated serial type varint")
		}
		serialTypes = append(serialTypes, st)
		pos += consumed
	}

	vals := make([]Value, len(serialTypes))
	dataPos := hdrLen
	for i, st := range serialTypes {
		switch st {
		case 0:
			vals[i] = Value{Kind: ValNull}
		case 1:
			if dataPos+1 > len(payload) {
				return nil, errors.New("truncated int8")
			}
			vals[i] = Value{Kind: ValInt, Int: int64(int8(payload[dataPos]))}
			dataPos++
		case 2:
			if dataPos+2 > len(payload) {
				return nil, errors.New("truncated int16")
			}
			vals[i] = Value{Kind: ValInt, Int: int64(int16(binary.BigEndian.Uint16(payload[dataPos : dataPos+2])))}
			dataPos += 2
		case 3:
			if dataPos+3 > len(payload) {
				return nil, errors.New("truncated int24")
			}
			vals[i] = Value{Kind: ValInt, Int: decodeSignedBE(payload[dataPos : dataPos+3])}
			dataPos += 3
		case 4:
			if dataPos+4 > len(payload) {
				return nil, errors.New("truncated int32")
			}
			vals[i] = Value{Kind: ValInt, Int: int64(int32(binary.BigEndian.Uint32(payload[dataPos : dataPos+4])))}
			dataPos += 4
		case 5:
			if dataPos+6 > len(payload) {
				return nil, errors.New("truncated int48")
			}
			vals[i] = Value{Kind: ValInt, Int: decodeSignedBE(payload[dataPos : dataPos+6])}
			dataPos += 6
		case 6:
			if dataPos+8 > len(payload) {
				return nil, errors.New("truncated int64")
			}
			vals[i] = Value{Kind: ValInt, Int: int64(binary.BigEndian.Uint64(payload[dataPos : dataPos+8]))}
			dataPos += 8
		case 7:
			if dataPos+8 > len(payload) {
				return nil, errors.New("truncated float64")
			}
			bits := binary.BigEndian.Uint64(payload[dataPos : dataPos+8])
			vals[i] = Value{Kind: ValFloat, Float: math.Float64frombits(bits)}
			dataPos += 8
		case 8:
			vals[i] = Value{Kind: ValInt, Int: 0}
		case 9:
			vals[i] = Value{Kind: ValInt, Int: 1}
		default:
			if st >= 12 {
				length := int((st - 12) / 2)
				if st%2 == 1 {
					length = int((st - 13) / 2)
				}
				if dataPos+length > len(payload) {
					return nil, fmt.Errorf("truncated blob/text of length %d", length)
				}
				raw := payload[dataPos : dataPos+length]
				dataPos += length
				if st%2 == 0 {
					cp := make([]byte, len(raw))
					copy(cp, raw)
					vals[i] = Value{Kind: ValBlob, Blob: cp}
				} else {
					vals[i] = Value{Kind: ValText, Text: r.decodeText(raw)}
				}
			}
		}
	}
	return vals, nil
}

func (r *SQLiteReader) decodeText(raw []byte) string {
	switch r.encoding {
	case encodingUTF16LE:
		return decodeUTF16Bytes(raw, false)
	case encodingUTF16BE:
		return decodeUTF16Bytes(raw, true)
	default:
		return string(raw)
	}
}

func decodeUTF16Bytes(raw []byte, bigEndian bool) string {
	n := len(raw) / 2
	if n == 0 {
		return ""
	}
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		if bigEndian {
			u16[i] = binary.BigEndian.Uint16(raw[i*2 : i*2+2])
		} else {
			u16[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		}
	}
	return string(utf16.Decode(u16))
}

func decodeSignedBE(b []byte) int64 {
	var v int64
	if len(b) > 0 && b[0]&0x80 != 0 {
		v = -1
	}
	for _, by := range b {
		v = (v << 8) | int64(by)
	}
	return v
}

// readVarint decodes a SQLite 1..9 byte big-endian Huffman varint.
func readVarint(b []byte) (uint64, int) {
	if len(b) == 0 {
		return 0, 0
	}
	var v uint64
	for i := 0; i < 8 && i < len(b); i++ {
		by := b[i]
		v = (v << 7) | uint64(by&0x7F)
		if by&0x80 == 0 {
			return v, i + 1
		}
	}
	if len(b) < 9 {
		return 0, 0
	}
	v = (v << 8) | uint64(b[8])
	return v, 9
}

// parseCreateTableColumns extracts column names from a CREATE TABLE DDL statement.
func parseCreateTableColumns(sqlText string) []string {
	openIdx := strings.IndexByte(sqlText, '(')
	closeIdx := strings.LastIndexByte(sqlText, ')')
	if openIdx < 0 || closeIdx <= openIdx {
		return nil
	}
	body := sqlText[openIdx+1 : closeIdx]

	// Split by top-level commas (ignoring commas inside nested parens or quotes).
	var defs []string
	var cur bytes.Buffer
	depth := 0
	var quote byte
	for i := 0; i < len(body); i++ {
		ch := body[i]
		if quote != 0 {
			cur.WriteByte(ch)
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
			cur.WriteByte(ch)
		case '[':
			quote = ']'
			cur.WriteByte(ch)
		case '(':
			depth++
			cur.WriteByte(ch)
		case ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(ch)
		case ',':
			if depth == 0 {
				defs = append(defs, cur.String())
				cur.Reset()
			} else {
				cur.WriteByte(ch)
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		defs = append(defs, cur.String())
	}

	var cols []string
	for _, def := range defs {
		trimmed := strings.TrimSpace(def)
		if trimmed == "" {
			continue
		}
		upper := strings.ToUpper(trimmed)
		if strings.HasPrefix(upper, "PRIMARY KEY") ||
			strings.HasPrefix(upper, "FOREIGN KEY") ||
			strings.HasPrefix(upper, "UNIQUE") ||
			strings.HasPrefix(upper, "CHECK") ||
			strings.HasPrefix(upper, "CONSTRAINT") {
			continue
		}
		col := extractFirstIdentifier(trimmed)
		if col != "" {
			cols = append(cols, col)
		}
	}
	return cols
}

func extractFirstIdentifier(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	switch s[0] {
	case '"', '`', '\'':
		q := s[0]
		if end := strings.IndexByte(s[1:], q); end >= 0 {
			return s[1 : 1+end]
		}
	case '[':
		if end := strings.IndexByte(s[1:], ']'); end >= 0 {
			return s[1 : 1+end]
		}
	}
	i := 0
	for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\r' && s[i] != '\n' && s[i] != '(' {
		i++
	}
	return s[:i]
}
