package reader

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"
)

// Every framing error path has to produce a descriptive error rather than a
// panic, a silent truncation or a bare EOF.

func TestUnknownFormat(t *testing.T) {
	rr := NewWithConfig(bytes.NewReader([]byte("data")), Config{Format: Format(99)})
	if _, err := rr.Next(); err == nil || !strings.Contains(err.Error(), "unknown record format") {
		t.Errorf("got %v", err)
	}
}

func TestFixedRequiresPositiveLength(t *testing.T) {
	rr := NewWithConfig(bytes.NewReader([]byte("data")), Config{Format: Fixed})
	if _, err := rr.Next(); err == nil || !strings.Contains(err.Error(), "positive record length") {
		t.Errorf("got %v", err)
	}
}

func TestRecordOffsetsAndBounds(t *testing.T) {
	data := []byte("AAAABBBB")

	// Offsets that consume more than the record.
	cfg := DefaultConfig(Fixed, 4)
	cfg.RecordStartOffset, cfg.RecordEndOffset = 3, 3
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "exceed record length") {
		t.Errorf("over-long offsets: got %v", err)
	}
	// A negative offset is equally invalid.
	cfg = DefaultConfig(Fixed, 4)
	cfg.RecordStartOffset = -1
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil {
		t.Error("a negative offset must be rejected")
	}
	// Trimming that leaves a payload below the minimum.
	cfg = DefaultConfig(Fixed, 4)
	cfg.MinRecordLength = 5
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "below minimum") {
		t.Errorf("min length: got %v", err)
	}
	// ...and above the maximum.
	cfg = DefaultConfig(Fixed, 4)
	cfg.MaxRecordLength = 3
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "above maximum") {
		t.Errorf("max length: got %v", err)
	}
	// Offsets that do fit are applied.
	cfg = DefaultConfig(Fixed, 4)
	cfg.RecordStartOffset, cfg.RecordEndOffset = 1, 1
	rec, err := NewWithConfig(bytes.NewReader(data), cfg).Next()
	if err != nil || string(rec) != "AA" {
		t.Errorf("trimmed record = %q, %v", rec, err)
	}
}

func TestLengthFieldErrors(t *testing.T) {
	data := []byte("00080123456789")

	// A resolver with no prefix size.
	cfg := DefaultConfig(Fixed, 0)
	cfg.LengthResolver = func([]byte) (int, error) { return 8, nil }
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "positive prefix size") {
		t.Errorf("missing prefix size: got %v", err)
	}

	base := func(resolve func([]byte) (int, error)) Config {
		c := DefaultConfig(Fixed, 0)
		c.LengthPrefixSize = 4
		c.LengthResolver = resolve
		return c
	}
	// The resolver itself fails.
	cfg = base(func([]byte) (int, error) { return 0, io.ErrUnexpectedEOF })
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "resolving record length") {
		t.Errorf("resolver error: got %v", err)
	}
	// A length shorter than the header it already consumed.
	cfg = base(func([]byte) (int, error) { return 2, nil })
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "shorter than header") {
		t.Errorf("short length: got %v", err)
	}
	// A length the file cannot satisfy.
	cfg = base(func([]byte) (int, error) { return 400, nil })
	if _, err := NewWithConfig(bytes.NewReader(data), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "short length-field record") {
		t.Errorf("truncated body: got %v", err)
	}
	// A header that is itself truncated.
	cfg = base(func([]byte) (int, error) { return 8, nil })
	if _, err := NewWithConfig(bytes.NewReader([]byte("00")), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "truncated record header") {
		t.Errorf("truncated header: got %v", err)
	}
	// A clean end of input is io.EOF, not an error.
	cfg = base(func([]byte) (int, error) { return 8, nil })
	rr := NewWithConfig(bytes.NewReader(data[:8]), cfg)
	if _, err := rr.Next(); err != nil {
		t.Fatalf("first record: %v", err)
	}
	if _, err := rr.Next(); err != io.EOF {
		t.Errorf("clean end: got %v, want io.EOF", err)
	}
}

func TestRDWInvalidLengths(t *testing.T) {
	// An RDW value below its own 4 bytes yields a negative payload length.
	bad := []byte{0x00, 0x02, 0x00, 0x00, 'A', 'B'}
	if _, err := NewWithConfig(bytes.NewReader(bad), DefaultConfig(VariableRDW, 0)).Next(); err == nil ||
		!strings.Contains(err.Error(), "invalid RDW payload length") {
		t.Errorf("short RDW value: got %v", err)
	}
	// A record the file cannot satisfy.
	short := []byte{0x00, 0x40, 0x00, 0x00, 'A'}
	if _, err := NewWithConfig(bytes.NewReader(short), DefaultConfig(VariableRDW, 0)).Next(); err == nil ||
		!strings.Contains(err.Error(), "short RDW record") {
		t.Errorf("truncated RDW body: got %v", err)
	}
	// A declared length beyond the allocation guard.
	huge := []byte{0xFF, 0xFF, 0x00, 0x00}
	cfg := DefaultConfig(VariableRDW, 0)
	cfg.MaxRecordLength = 16
	if _, err := NewWithConfig(bytes.NewReader(huge), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "exceeds limit") {
		t.Errorf("alloc guard: got %v", err)
	}
}

func TestBlockedErrorPaths(t *testing.T) {
	// A BDW value below its own 4 bytes.
	bad := []byte{0x00, 0x02, 0x00, 0x00}
	if _, err := NewWithConfig(bytes.NewReader(bad), DefaultConfig(VariableBlockedBDW, 0)).Next(); err == nil ||
		!strings.Contains(err.Error(), "invalid BDW block length") {
		t.Errorf("short BDW: got %v", err)
	}
	// A truncated RDW inside an otherwise valid block.
	var buf bytes.Buffer
	buf.Write(bdwHdr(12))
	buf.Write([]byte{0x00, 0x08}) // half an RDW
	if _, err := NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableBlockedBDW, 0)).Next(); err == nil ||
		!strings.Contains(err.Error(), "RDW inside block") {
		t.Errorf("truncated in-block RDW: got %v", err)
	}
	// A record inside a block that the file cannot satisfy.
	buf.Reset()
	buf.Write(bdwHdr(20))
	buf.Write(rdwHdr(12, true, 0))
	buf.WriteString("AB")
	if _, err := NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableBlockedBDW, 0)).Next(); err == nil ||
		!strings.Contains(err.Error(), "short blocked record") {
		t.Errorf("truncated blocked body: got %v", err)
	}
}

func TestSpannedAllocGuardAndBlockEnd(t *testing.T) {
	// Reassembling segments must respect max_record_length in total, not just
	// per segment.
	var buf bytes.Buffer
	for i := 0; i < 4; i++ {
		flag := byte(0x03)
		if i == 0 {
			flag = 0x01
		}
		buf.Write(rdwHdr(8, true, flag))
		buf.Write(bytes.Repeat([]byte{'X'}, 8))
	}
	cfg := DefaultConfig(VariableRDW, 0)
	cfg.MaxRecordLength = 20
	if _, err := NewWithConfig(bytes.NewReader(buf.Bytes()), cfg).Next(); err == nil ||
		!strings.Contains(err.Error(), "exceeds limit") {
		t.Errorf("spanned alloc guard: got %v", err)
	}

	// A spanned record whose continuation block never arrives.
	buf.Reset()
	buf.Write(bdwHdr(4 + 4 + 4))
	buf.Write(rdwHdr(4, true, 0x01))
	buf.WriteString("ABCD")
	if _, err := NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableBlockedBDW, 0)).Next(); err == nil ||
		!strings.Contains(err.Error(), "unterminated spanned record") {
		t.Errorf("missing continuation block: got %v", err)
	}

	// A malformed BDW on the continuation block surfaces as that error.
	buf.Reset()
	buf.Write(bdwHdr(4 + 4 + 4))
	buf.Write(rdwHdr(4, true, 0x01))
	buf.WriteString("ABCD")
	buf.Write([]byte{0x00, 0x02, 0x00, 0x00}) // BDW shorter than itself
	if _, err := NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableBlockedBDW, 0)).Next(); err == nil ||
		!strings.Contains(err.Error(), "invalid BDW block length") {
		t.Errorf("bad continuation BDW: got %v", err)
	}
}

func TestFixedReadErrorPropagates(t *testing.T) {
	rr := NewWithConfig(errAfter{n: 2}, DefaultConfig(Fixed, 4))
	if _, err := rr.Next(); err == nil {
		t.Error("an underlying read error must surface")
	}
}

// errAfter yields n bytes and then a non-EOF error.
type errAfter struct{ n int }

func (e errAfter) Read(p []byte) (int, error) {
	if e.n <= 0 {
		return 0, io.ErrClosedPipe
	}
	k := copy(p, bytes.Repeat([]byte{'A'}, e.n))
	return k, io.ErrClosedPipe
}

func TestDescriptorEndianness(t *testing.T) {
	// A little-endian RDW is read as such when configured.
	h := make([]byte, 4)
	binary.LittleEndian.PutUint16(h[0:2], 8)
	data := append(h, []byte("ABCD")...)
	cfg := DefaultConfig(VariableRDW, 0)
	cfg.RDWBigEndian = false
	rec, err := NewWithConfig(bytes.NewReader(data), cfg).Next()
	if err != nil || string(rec) != "ABCD" {
		t.Errorf("little-endian RDW: %q, %v", rec, err)
	}
}

// checkAllocLen is the last guard before a data-derived length is used to
// allocate. Every caller validates first, so its own negative branch is only
// reachable directly — but it stays because removing it would turn a future
// caller's oversight into a panic in make().
func TestCheckAllocLen(t *testing.T) {
	rr := NewWithConfig(bytes.NewReader(nil), DefaultConfig(Fixed, 4))
	if err := rr.checkAllocLen(-1); err == nil ||
		!strings.Contains(err.Error(), "negative record length") {
		t.Errorf("negative: got %v", err)
	}
	if err := rr.checkAllocLen(1024); err != nil {
		t.Errorf("a reasonable length must pass: %v", err)
	}
	if err := rr.checkAllocLen(defaultMaxRecordBytes + 1); err == nil ||
		!strings.Contains(err.Error(), "exceeds limit") {
		t.Errorf("default cap: got %v", err)
	}
	rr.cfg.MaxRecordLength = 8
	if err := rr.checkAllocLen(9); err == nil {
		t.Error("an explicit max must be enforced")
	}
}

// A non-EOF read error must surface from every framing path, not be mistaken
// for a clean end of input.
func TestUnderlyingReadErrors(t *testing.T) {
	cfg := DefaultConfig(Fixed, 0)
	cfg.LengthPrefixSize = 4
	cfg.LengthResolver = func([]byte) (int, error) { return 8, nil }
	if _, err := NewWithConfig(errAfter{n: 2}, cfg).Next(); err == nil {
		t.Error("length-field header: an underlying read error must surface")
	}
	if _, err := NewWithConfig(errAfter{n: 2}, DefaultConfig(ASCIIText, 0)).Next(); err == nil {
		t.Error("text line: an underlying read error must surface")
	}
}
