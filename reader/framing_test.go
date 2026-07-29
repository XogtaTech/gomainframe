package reader

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"strings"
	"testing"
)

func rdwHdr(payloadLen int, partOfLen bool, flag byte) []byte {
	v := payloadLen
	if partOfLen {
		v += 4
	}
	b := make([]byte, 4)
	binary.BigEndian.PutUint16(b[0:2], uint16(v))
	b[2] = flag
	return b
}

func bdwHdr(blockLen int) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint16(b[0:2], uint16(blockLen))
	return b
}

func readAll(t *testing.T, rr *RecordReader) []string {
	t.Helper()
	var out []string
	for i := 0; ; i++ {
		if i > 64 {
			t.Fatal("reader did not terminate")
		}
		rec, err := rr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("after %v: %v", out, err)
		}
		out = append(out, string(rec))
	}
}

// A block's byte counter must be debited by the whole segment — descriptor plus
// payload — regardless of whether the RDW length value counts its own 4 bytes.
// Debiting only the value left the counter high and forced a phantom read past
// the end of a perfectly well-formed block.
func TestBlockedRDWNotPartOfLength(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(bdwHdr(24)) // BDW(4) + 2 * (RDW(4) + 6)
	buf.Write(rdwHdr(6, false, 0))
	buf.WriteString("AAAAAA")
	buf.Write(rdwHdr(6, false, 0))
	buf.WriteString("BBBBBB")

	cfg := DefaultConfig(VariableBlockedBDW, 0)
	cfg.RDWPartOfRecordLength = false
	got := readAll(t, NewWithConfig(bytes.NewReader(buf.Bytes()), cfg))
	want := []string{"AAAAAA", "BBBBBB"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestBlockedMultipleBlocks(t *testing.T) {
	var buf bytes.Buffer
	for _, payload := range []string{"AAA", "BBB"} {
		buf.Write(bdwHdr(4 + 4 + len(payload)))
		buf.Write(rdwHdr(len(payload), true, 0))
		buf.WriteString(payload)
	}
	got := readAll(t, NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableBlockedBDW, 0)))
	if len(got) != 2 || got[0] != "AAA" || got[1] != "BBB" {
		t.Errorf("got %v, want [AAA BBB]", got)
	}
}

// Byte 2 of the RDW is the segment control code. Ignoring it turned one logical
// record into several, silently.
func TestSpannedRecordReassembly(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(rdwHdr(4, true, 0x01)) // first
	buf.WriteString("ABCD")
	buf.Write(rdwHdr(4, true, 0x03)) // middle
	buf.WriteString("EFGH")
	buf.Write(rdwHdr(4, true, 0x02)) // last
	buf.WriteString("IJKL")
	buf.Write(rdwHdr(3, true, 0x00)) // a plain, complete record
	buf.WriteString("XYZ")

	got := readAll(t, NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableRDW, 0)))
	if len(got) != 2 || got[0] != "ABCDEFGHIJKL" || got[1] != "XYZ" {
		t.Errorf("got %v, want [ABCDEFGHIJKL XYZ]", got)
	}
}

func TestSpannedAcrossBlocks(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(bdwHdr(4 + 4 + 4))
	buf.Write(rdwHdr(4, true, 0x01))
	buf.WriteString("ABCD")
	buf.Write(bdwHdr(4 + 4 + 4))
	buf.Write(rdwHdr(4, true, 0x02))
	buf.WriteString("EFGH")

	got := readAll(t, NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableBlockedBDW, 0)))
	if len(got) != 1 || got[0] != "ABCDEFGH" {
		t.Errorf("VBS across blocks: got %v, want [ABCDEFGH]", got)
	}
}

func TestSpannedUnterminated(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(rdwHdr(4, true, 0x01))
	buf.WriteString("ABCD")
	rr := NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableRDW, 0))
	if _, err := rr.Next(); err == nil {
		t.Error("a spanned record with no last segment must be an error")
	}
}

func TestIgnoreSpannedFlag(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(rdwHdr(4, true, 0x01))
	buf.WriteString("ABCD")
	buf.Write(rdwHdr(4, true, 0x02))
	buf.WriteString("EFGH")
	cfg := DefaultConfig(VariableRDW, 0)
	cfg.IgnoreSpannedFlag = true
	got := readAll(t, NewWithConfig(bytes.NewReader(buf.Bytes()), cfg))
	if len(got) != 2 {
		t.Errorf("got %v, want two separate segments", got)
	}
}

// The text path is data-driven too: a file with no newline must be bounded by
// max_record_length rather than buffered whole and rejected afterwards.
func TestASCIILineBounded(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 1<<20)
	cfg := DefaultConfig(ASCIIText, 0)
	cfg.MaxRecordLength = 100
	rr := NewWithConfig(bytes.NewReader(data), cfg)
	rec, err := rr.Next()
	if err == nil {
		t.Fatalf("expected a limit error, got a %d-byte record", len(rec))
	}
	if !strings.Contains(err.Error(), "no line terminator") {
		t.Errorf("want the bounded-read error, got: %v", err)
	}
}

func TestASCIIEdgeCases(t *testing.T) {
	rr := NewWithConfig(strings.NewReader("one\r\n\ntwo"), DefaultConfig(ASCIIText, 0))
	got := readAll(t, rr)
	want := []string{"one", "", "two"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNewUsesDefaults(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(rdwHdr(4, true, 0))
	buf.WriteString("ABCD")
	got := readAll(t, New(bytes.NewReader(buf.Bytes()), VariableRDW, 0))
	if len(got) != 1 || got[0] != "ABCD" {
		t.Errorf("New(): got %v", got)
	}
}

func TestTruncatedDescriptors(t *testing.T) {
	cases := map[string][]byte{
		"half an RDW":      {0x00, 0x08},
		"RDW without body": {0x00, 0x40, 0x00, 0x00, 'A'},
		"half a BDW":       {0x00},
	}
	for name, data := range cases {
		format := VariableRDW
		if strings.Contains(name, "BDW") {
			format = VariableBlockedBDW
		}
		rr := NewWithConfig(bytes.NewReader(data), DefaultConfig(format, 0))
		if _, err := rr.Next(); err == nil || err == io.EOF {
			t.Errorf("%s: got err=%v, want a descriptive error", name, err)
		}
	}
}

func TestTransparentGzip(t *testing.T) {
	var plain bytes.Buffer
	plain.WriteString("AAAABBBB")

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(plain.Bytes())
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	got := readAll(t, New(bytes.NewReader(gz.Bytes()), Fixed, 4))
	if len(got) != 2 || got[0] != "AAAA" || got[1] != "BBBB" {
		t.Errorf("gzipped fixed records: got %v, want [AAAA BBBB]", got)
	}

	// Uncompressed input still reads as-is.
	got = readAll(t, New(bytes.NewReader(plain.Bytes()), Fixed, 4))
	if len(got) != 2 {
		t.Errorf("plain input: got %v", got)
	}

	// Opting out treats the gzip bytes as data.
	cfg := DefaultConfig(Fixed, 4)
	cfg.NoDecompress = true
	if rec, err := NewWithConfig(bytes.NewReader(gz.Bytes()), cfg).Next(); err != nil {
		t.Fatalf("no_decompress: %v", err)
	} else if rec[0] != 0x1F || rec[1] != 0x8B {
		t.Errorf("no_decompress should hand back the raw gzip bytes, got % x", rec)
	}

	// A truncated gzip header is reported, not panicked on.
	bad := append([]byte{0x1F, 0x8B}, 0x08, 0xFF)
	if _, err := New(bytes.NewReader(bad), Fixed, 4).Next(); err == nil {
		t.Error("a malformed gzip header must be an error")
	}
}
