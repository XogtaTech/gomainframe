// Package reader splits a raw mainframe byte stream into individual records.
// It supports fixed-length records, variable-length records prefixed with a
// 4-byte Record Descriptor Word (RDW), and blocked variable records that add a
// Block Descriptor Word (BDW) in front of each block. Framing is configurable
// (endianness, length adjustment, whether the descriptor counts itself, and
// per-record leading/trailing offsets) to match the range of real mainframe
// extracts.
package reader

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
)

// Format is how records are delimited in the byte stream.
type Format int

// The supported record formats. Fixed is the zero value.
const (
	Fixed              Format = iota // FB: every record is recLen bytes
	VariableRDW                      // V/VB deblocked: each record has an RDW
	VariableBlockedBDW               // VB: BDW per block, RDW per record
	ASCIIText                        // D/D2/T: newline-delimited ASCII text records
)

// defaultMaxRecordBytes bounds a single data-derived record allocation when the
// caller has not set MaxRecordLength. A corrupt length prefix or descriptor
// could otherwise claim a multi-gigabyte record and force a huge allocation (or
// OOM) before the post-read min/max check runs. 256 MiB is far above any real
// mainframe record; callers needing more must set MaxRecordLength explicitly.
const defaultMaxRecordBytes = 256 << 20

// Config controls record framing.
type Config struct {
	Format       Format
	RecordLength int // Fixed only

	RDWBigEndian          bool
	BDWBigEndian          bool
	RDWAdjustment         int
	BDWAdjustment         int
	RDWPartOfRecordLength bool // descriptor length value includes its own 4 bytes

	RecordStartOffset int // bytes to drop from the front of each record payload
	RecordEndOffset   int // bytes to drop from the end of each record payload
	MinRecordLength   int // 0 = unset
	MaxRecordLength   int // 0 = unset

	// IgnoreSpannedFlag disables VS/VBS spanned-record reassembly. By default
	// byte 2 of each RDW is read as the segment control code (0x00 complete,
	// 0x01 first, 0x03 middle, 0x02 last) and the segments of one logical
	// record are concatenated. Files that are not spanned carry 0x00 throughout
	// and are unaffected; set this only for an extract that puts something other
	// than a segment code in that byte.
	IgnoreSpannedFlag bool

	// NoDecompress disables transparent gzip. By default a stream whose first two
	// bytes are the gzip magic (1f 8b) is decompressed before framing, so a
	// gzipped extract can be fed straight in. Set this if a raw record could
	// legitimately begin with those bytes.
	NoDecompress bool

	// record_length_field / record_length_map support: when LengthResolver is
	// set, each record's length is derived from a field in its header. The
	// reader reads LengthPrefixSize bytes, calls LengthResolver to get the total
	// record length, then reads the remainder.
	LengthPrefixSize int
	LengthResolver   func(prefix []byte) (int, error)
}

// DefaultConfig returns standard IBM framing defaults.
func DefaultConfig(format Format, recLen int) Config {
	return Config{
		Format:                format,
		RecordLength:          recLen,
		RDWBigEndian:          true,
		BDWBigEndian:          true,
		RDWPartOfRecordLength: true,
	}
}

// RecordReader yields records via Next until io.EOF.
type RecordReader struct {
	r              *bufio.Reader
	cfg            Config
	blockRemaining int
	initErr        error // deferred from NewWithConfig, which returns no error
}

// New builds a RecordReader with standard framing defaults (kept for callers
// that don't need the framing knobs).
func New(r io.Reader, format Format, recLen int) *RecordReader {
	return NewWithConfig(r, DefaultConfig(format, recLen))
}

// NewWithConfig builds a RecordReader from a full framing Config. When the
// stream begins with the gzip magic it is decompressed transparently, unless
// cfg.NoDecompress is set; a malformed gzip header is reported from the first
// call to Next.
func NewWithConfig(r io.Reader, cfg Config) *RecordReader {
	br := bufio.NewReaderSize(r, 1<<20)
	rr := &RecordReader{r: br, cfg: cfg}
	if cfg.NoDecompress {
		return rr
	}
	magic, err := br.Peek(2)
	if err != nil || magic[0] != 0x1F || magic[1] != 0x8B {
		return rr // short, empty or not gzipped: read it as-is
	}
	zr, zerr := gzip.NewReader(br)
	if zerr != nil {
		rr.initErr = fmt.Errorf("reader: gzip: %w", zerr)
		return rr
	}
	rr.r = bufio.NewReaderSize(zr, 1<<20)
	return rr
}

// Next returns the next record's payload bytes, or io.EOF at a clean end.
func (rr *RecordReader) Next() ([]byte, error) {
	if rr.initErr != nil {
		return nil, rr.initErr
	}
	if rr.cfg.LengthResolver != nil {
		raw, err := rr.nextLengthField()
		if err != nil {
			return nil, err
		}
		return rr.trimAndCheck(raw)
	}
	var raw []byte
	var err error
	switch rr.cfg.Format {
	case Fixed:
		raw, err = rr.nextFixed()
	case VariableRDW:
		raw, err = rr.nextRDW()
	case VariableBlockedBDW:
		raw, err = rr.nextBlocked()
	case ASCIIText:
		raw, err = rr.nextASCIILine()
	default:
		return nil, fmt.Errorf("reader: unknown record format")
	}
	if err != nil {
		return nil, err
	}
	return rr.trimAndCheck(raw)
}

// checkAllocLen validates a data-derived record length *before* it is used to
// allocate, so a corrupt length field or descriptor cannot force an oversized
// allocation ahead of the post-read min/max validation. It enforces
// MaxRecordLength when set, otherwise a hard safety cap.
func (rr *RecordReader) checkAllocLen(n int) error {
	if n < 0 {
		return fmt.Errorf("reader: negative record length %d", n)
	}
	limit := rr.cfg.MaxRecordLength
	if limit <= 0 {
		limit = defaultMaxRecordBytes
	}
	if n > limit {
		return fmt.Errorf("reader: declared record length %d exceeds limit %d (set max_record_length to raise it)", n, limit)
	}
	return nil
}

// trimAndCheck applies per-record offsets and min/max validation.
func (rr *RecordReader) trimAndCheck(raw []byte) ([]byte, error) {
	s, e := rr.cfg.RecordStartOffset, rr.cfg.RecordEndOffset
	if s < 0 || e < 0 || s+e > len(raw) {
		return nil, fmt.Errorf("reader: record offsets [%d,%d] exceed record length %d", s, e, len(raw))
	}
	payload := raw[s : len(raw)-e]
	if rr.cfg.MinRecordLength > 0 && len(payload) < rr.cfg.MinRecordLength {
		return nil, fmt.Errorf("reader: record length %d below minimum %d", len(payload), rr.cfg.MinRecordLength)
	}
	if rr.cfg.MaxRecordLength > 0 && len(payload) > rr.cfg.MaxRecordLength {
		return nil, fmt.Errorf("reader: record length %d above maximum %d", len(payload), rr.cfg.MaxRecordLength)
	}
	return payload, nil
}

func (rr *RecordReader) nextLengthField() ([]byte, error) {
	if rr.cfg.LengthPrefixSize <= 0 {
		return nil, fmt.Errorf("reader: length-field mode requires a positive prefix size")
	}
	prefix := make([]byte, rr.cfg.LengthPrefixSize)
	n, err := io.ReadFull(rr.r, prefix)
	switch {
	case err == io.EOF:
		return nil, io.EOF
	case err == io.ErrUnexpectedEOF:
		return nil, fmt.Errorf("reader: truncated record header (%d of %d bytes)", n, rr.cfg.LengthPrefixSize)
	case err != nil:
		return nil, err
	}
	total, err := rr.cfg.LengthResolver(prefix)
	if err != nil {
		return nil, fmt.Errorf("reader: resolving record length: %w", err)
	}
	if total < len(prefix) {
		return nil, fmt.Errorf("reader: resolved record length %d shorter than header %d", total, len(prefix))
	}
	if err := rr.checkAllocLen(total); err != nil {
		return nil, err
	}
	full := make([]byte, total)
	copy(full, prefix)
	if _, err := io.ReadFull(rr.r, full[len(prefix):]); err != nil {
		return nil, fmt.Errorf("reader: short length-field record: %w", err)
	}
	return full, nil
}

// nextASCIILine reads one newline-delimited record. The line length is bounded
// the same way a data-derived record length is: a file with no newline (or a
// pathologically long line) must not be buffered in full before the limit is
// reported.
func (rr *RecordReader) nextASCIILine() ([]byte, error) {
	limit := rr.cfg.MaxRecordLength
	if limit <= 0 {
		limit = defaultMaxRecordBytes
	}
	// The trailing delimiter is not part of the payload, so allow for \r\n.
	limit += 2

	var line []byte
	for {
		b, err := rr.r.ReadByte()
		if err == io.EOF {
			if len(line) == 0 {
				return nil, io.EOF
			}
			break
		}
		if err != nil {
			return nil, err
		}
		line = append(line, b)
		if b == '\n' {
			break
		}
		if len(line) > limit {
			return nil, fmt.Errorf("reader: text record exceeds limit %d bytes with no line terminator (set max_record_length to raise it)", limit-2)
		}
	}
	// strip trailing \n and optional \r
	return trimEOL(line), nil
}

func trimEOL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func (rr *RecordReader) nextFixed() ([]byte, error) {
	if rr.cfg.RecordLength <= 0 {
		return nil, fmt.Errorf("reader: fixed format requires a positive record length")
	}
	buf := make([]byte, rr.cfg.RecordLength)
	n, err := io.ReadFull(rr.r, buf)
	switch {
	case err == io.EOF:
		return nil, io.EOF
	case err == io.ErrUnexpectedEOF:
		return nil, fmt.Errorf("reader: truncated final record (%d of %d bytes)", n, rr.cfg.RecordLength)
	case err != nil:
		return nil, err
	}
	return buf, nil
}

func (rr *RecordReader) descLen(b []byte, bigEndian bool) int {
	if bigEndian {
		return int(binary.BigEndian.Uint16(b))
	}
	return int(binary.LittleEndian.Uint16(b))
}

// payloadFromDescriptor applies adjustment and part-of-length semantics.
func (rr *RecordReader) payloadFromDescriptor(descValue, adjustment int, partOfLen bool) int {
	eff := descValue + adjustment
	if partOfLen {
		return eff - 4
	}
	return eff
}

// RDW segment control codes (byte 2 of the descriptor).
const (
	segComplete = 0x00
	segFirst    = 0x01
	segLast     = 0x02
	segMiddle   = 0x03
)

// readRDWSegment reads one RDW plus its payload, returning the payload and the
// segment control code. inBlock also debits the enclosing block's byte counter.
func (rr *RecordReader) readRDWSegment(inBlock bool) ([]byte, byte, error) {
	var rdw [4]byte
	_, err := io.ReadFull(rr.r, rdw[:])
	if err == io.EOF {
		// Inside a block, the input running out is not the end of the file:
		// the BDW said how many bytes this block holds, and they are not
		// there. A transfer cut short after a block header would otherwise
		// read as a complete unload — plain EOF is what a caller takes for
		// "that was all of it".
		//
		// The same truncation one field later already reported
		// ErrUnexpectedEOF, from io.ReadFull's own partial read, so the two
		// halves of one failure were reported two different ways depending on
		// where the input happened to stop.
		if inBlock && rr.blockRemaining > 0 {
			return nil, 0, fmt.Errorf(
				"reader: block ends %d bytes early: the BDW promised them and the input stopped: %w",
				rr.blockRemaining, io.ErrUnexpectedEOF)
		}
		return nil, 0, io.EOF
	}
	if err != nil {
		if inBlock {
			return nil, 0, fmt.Errorf("reader: reading RDW inside block: %w", err)
		}
		return nil, 0, fmt.Errorf("reader: reading RDW: %w", err)
	}
	val := rr.descLen(rdw[0:2], rr.cfg.RDWBigEndian)
	n := rr.payloadFromDescriptor(val, rr.cfg.RDWAdjustment, rr.cfg.RDWPartOfRecordLength)
	if n < 0 {
		return nil, 0, fmt.Errorf("reader: invalid RDW payload length %d (rdw=%d)", n, val)
	}
	if err := rr.checkAllocLen(n); err != nil {
		return nil, 0, err
	}
	// A segment cannot be longer than the block that contains it. Without
	// this, a corrupt or misread RDW claiming more bytes than the block holds
	// was simply read: the reader consumed the next block's BDW and the
	// records behind it as though they were this record's payload, and the
	// block counter went negative. The output was a record built from parts of
	// two blocks, with nothing to say so — which is worse than a short read,
	// because it looks like data.
	if inBlock && 4+n > rr.blockRemaining {
		return nil, 0, fmt.Errorf(
			"reader: RDW claims a %d-byte payload but only %d bytes remain in the block",
			n, rr.blockRemaining-4)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(rr.r, buf); err != nil {
		if inBlock {
			return nil, 0, fmt.Errorf("reader: short blocked record: %w", err)
		}
		return nil, 0, fmt.Errorf("reader: short RDW record: %w", err)
	}
	if inBlock {
		// The block counts every byte the segment occupies: the 4 descriptor
		// bytes plus the payload. Deriving that from the payload length keeps
		// the accounting right whatever rdw_part_of_record_length says.
		rr.blockRemaining -= 4 + n
	}
	return buf, rdw[2] & 0x03, nil
}

// joinSegments concatenates the remaining segments of a spanned (VS/VBS) logical
// record onto first. flag is first's segment control code.
func (rr *RecordReader) joinSegments(first []byte, flag byte, inBlock bool) ([]byte, error) {
	out := first
	for flag == segFirst || flag == segMiddle {
		if inBlock && rr.blockRemaining <= 0 {
			// The record continues in the next block (VBS).
			if err := rr.nextBlockHeader(); err != nil {
				if err == io.EOF {
					return nil, fmt.Errorf("reader: unterminated spanned record at end of input (%d bytes so far)", len(out))
				}
				return nil, err
			}
		}
		next, f, err := rr.readRDWSegment(inBlock)
		if err == io.EOF {
			return nil, fmt.Errorf("reader: unterminated spanned record at end of input (%d bytes so far)", len(out))
		}
		if err != nil {
			return nil, err
		}
		// Only a middle or a last segment may continue a record. A "first"
		// here is the start of a different record and a "complete" is a whole
		// one, and appending either produced a single record made of two —
		// silently, since the loop simply ended on a complete segment after
		// swallowing it.
		if f != segMiddle && f != segLast {
			return nil, fmt.Errorf(
				"reader: segment control %#02x cannot continue a spanned record "+
					"(%d bytes so far); expected a middle or last segment", f, len(out))
		}
		if err := rr.checkAllocLen(len(out) + len(next)); err != nil {
			return nil, err
		}
		out = append(out, next...)
		flag = f
	}
	return out, nil
}

func (rr *RecordReader) nextRDW() ([]byte, error) {
	buf, flag, err := rr.readRDWSegment(false)
	if err != nil {
		return nil, err
	}
	if rr.cfg.IgnoreSpannedFlag || flag == segComplete || flag == segLast {
		return buf, nil
	}
	return rr.joinSegments(buf, flag, false)
}

// nextBlockHeader consumes one BDW and arms the block byte counter.
func (rr *RecordReader) nextBlockHeader() error {
	var bdw [4]byte
	_, err := io.ReadFull(rr.r, bdw[:])
	if err == io.EOF {
		return io.EOF
	}
	if err != nil {
		return fmt.Errorf("reader: reading BDW: %w", err)
	}
	val := rr.descLen(bdw[0:2], rr.cfg.BDWBigEndian)
	blk := rr.payloadFromDescriptor(val, rr.cfg.BDWAdjustment, true)
	if blk < 0 {
		return fmt.Errorf("reader: invalid BDW block length %d", val)
	}
	rr.blockRemaining = blk
	return nil
}

func (rr *RecordReader) nextBlocked() ([]byte, error) {
	for rr.blockRemaining <= 0 {
		if err := rr.nextBlockHeader(); err != nil {
			return nil, err
		}
	}
	buf, flag, err := rr.readRDWSegment(true)
	if err != nil {
		return nil, err
	}
	if rr.cfg.IgnoreSpannedFlag || flag == segComplete || flag == segLast {
		return buf, nil
	}
	return rr.joinSegments(buf, flag, true)
}
