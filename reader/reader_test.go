package reader

import (
	"bytes"
	"io"
	"reflect"
	"testing"
)

func collect(t *testing.T, rr *RecordReader) [][]byte {
	t.Helper()
	var out [][]byte
	for {
		rec, err := rr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		out = append(out, append([]byte(nil), rec...))
	}
}

func TestFixed(t *testing.T) {
	rr := NewWithConfig(bytes.NewReader([]byte("abcdef")), DefaultConfig(Fixed, 3))
	got := collect(t, rr)
	want := [][]byte{[]byte("abc"), []byte("def")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fixed: got %q want %q", got, want)
	}
}

func TestRDW(t *testing.T) {
	// descriptor value = payload + 4 (RDWPartOfRecordLength), big-endian.
	var buf bytes.Buffer
	buf.Write([]byte{0x00, 0x07, 0x00, 0x00}) // payload 3
	buf.WriteString("abc")
	buf.Write([]byte{0x00, 0x06, 0x00, 0x00}) // payload 2
	buf.WriteString("de")
	rr := NewWithConfig(bytes.NewReader(buf.Bytes()), DefaultConfig(VariableRDW, 0))
	got := collect(t, rr)
	want := [][]byte{[]byte("abc"), []byte("de")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rdw: got %q want %q", got, want)
	}
}

func TestASCIILines(t *testing.T) {
	for _, in := range []string{"abc\ndef\n", "abc\ndef", "abc\r\ndef\r\n"} {
		rr := NewWithConfig(bytes.NewReader([]byte(in)), Config{Format: ASCIIText})
		got := collect(t, rr)
		want := [][]byte{[]byte("abc"), []byte("def")}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ascii %q: got %q want %q", in, got, want)
		}
	}
}

func TestLengthFieldAllocGuard(t *testing.T) {
	// A corrupt prefix claims a 2 GiB record. The reader must reject it before
	// allocating, rather than trying to make a 2 GiB buffer.
	data := []byte{0x01, 0x02, 0x03, 0x04, 'a'}
	cfg := Config{
		Format:           Fixed,
		LengthPrefixSize: 4,
		LengthResolver:   func(p []byte) (int, error) { return 2 << 30, nil }, // 2 GiB
	}
	rr := NewWithConfig(bytes.NewReader(data), cfg)
	if _, err := rr.Next(); err == nil {
		t.Fatal("expected allocation guard to reject an oversized declared length")
	}

	// With an explicit MaxRecordLength, the same claim is rejected against it.
	cfg.MaxRecordLength = 16
	rr = NewWithConfig(bytes.NewReader(data), cfg)
	if _, err := rr.Next(); err == nil {
		t.Fatal("expected rejection against MaxRecordLength")
	}
}

func TestLengthField(t *testing.T) {
	// prefix byte carries the total record length (incl. the prefix).
	data := []byte{0x03, 'x', 'y', 0x04, 'p', 'q', 'r'}
	cfg := Config{
		Format:           Fixed,
		LengthPrefixSize: 1,
		LengthResolver:   func(p []byte) (int, error) { return int(p[0]), nil },
	}
	rr := NewWithConfig(bytes.NewReader(data), cfg)
	got := collect(t, rr)
	want := [][]byte{{0x03, 'x', 'y'}, {0x04, 'p', 'q', 'r'}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("length-field: got %v want %v", got, want)
	}
}
