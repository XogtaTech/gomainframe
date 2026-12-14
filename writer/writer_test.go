package writer

import (
	"bytes"
	"io"
	"testing"

	"github.com/xogtatech/gomainframe/reader"
)

func readAll(t *testing.T, data []byte, cfg reader.Config) [][]byte {
	t.Helper()
	cfg.NoDecompress = true
	rr := reader.NewWithConfig(bytes.NewReader(data), cfg)
	var out [][]byte
	for {
		r, err := rr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("read back: %v", err)
		}
		out = append(out, r)
	}
}

func write(t *testing.T, cfg Config, recs ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := New(&buf, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if err := w.Write(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal("second Close:", err)
	}
	if w.Records() != int64(len(recs)) {
		t.Fatalf("records %d", w.Records())
	}
	return buf.Bytes()
}

var recs = [][]byte{[]byte("ABCDE"), []byte("FG"), []byte("HIJKLMNO"), {}}

// TestWriterReadsBack writes records under every framing the reader takes and
// reads them back with the same reader.Config.
func TestWriterReadsBack(t *testing.T) {
	cfgs := map[string]Config{
		"rdw":         {Config: reader.DefaultConfig(reader.VariableRDW, 0)},
		"rdw-le-adj":  {Config: reader.Config{Format: reader.VariableRDW, RDWAdjustment: -4, RDWPartOfRecordLength: true}},
		"rdw-excl":    {Config: reader.Config{Format: reader.VariableRDW, RDWBigEndian: true}},
		"rdw-offsets": {Config: reader.Config{Format: reader.VariableRDW, RDWBigEndian: true, RDWPartOfRecordLength: true, RecordStartOffset: 2, RecordEndOffset: 1}, Pad: 0x40},
		"bdw":         {Config: reader.DefaultConfig(reader.VariableBlockedBDW, 0)},
		"bdw-small":   {Config: reader.DefaultConfig(reader.VariableBlockedBDW, 0), BlockSize: 20},
		"bdw-le":      {Config: reader.Config{Format: reader.VariableBlockedBDW, RDWPartOfRecordLength: true, BDWAdjustment: 2}, BlockSize: 24},
		"text":        {Config: reader.Config{Format: reader.ASCIIText}},
	}
	for name, cfg := range cfgs {
		data := write(t, cfg, recs...)
		got := readAll(t, data, cfg.Config)
		if len(got) != len(recs) {
			t.Fatalf("%s: %d records, want %d (% X)", name, len(got), len(recs), data)
		}
		for i := range recs {
			if !bytes.Equal(got[i], recs[i]) {
				t.Fatalf("%s record %d: %q want %q", name, i, got[i], recs[i])
			}
		}
	}
}

func TestWriterFixed(t *testing.T) {
	cfg := Config{Config: reader.DefaultConfig(reader.Fixed, 6), Pad: 0x40}
	data := write(t, cfg, []byte("ABCDEF"), []byte("GH"))
	if string(data) != "ABCDEFGH\x40\x40\x40\x40" {
		t.Fatalf("% X", data)
	}
	var buf bytes.Buffer
	w, _ := New(&buf, cfg)
	if err := w.Write([]byte("TOOLONG")); err == nil {
		t.Fatal("long record accepted")
	}
	cfg.RecordStartOffset, cfg.RecordEndOffset = 1, 1
	data = write(t, cfg, []byte("ABCD"))
	if string(data) != "\x40ABCD\x40" {
		t.Fatalf("% X", data)
	}
	if got := readAll(t, data, cfg.Config); string(got[0]) != "ABCD" {
		t.Fatal(got)
	}
}

func TestWriterBlockLayout(t *testing.T) {
	cfg := Config{Config: reader.DefaultConfig(reader.VariableBlockedBDW, 0), BlockSize: 20}
	data := write(t, cfg, []byte("ABCD"), []byte("EFGH"), []byte("IJ"))
	// Two 8-byte records fill a 20-byte block (4 + 16); the third starts another.
	want := "\x00\x14\x00\x00\x00\x08\x00\x00ABCD\x00\x08\x00\x00EFGH\x00\x0A\x00\x00\x00\x06\x00\x00IJ"
	if string(data) != want {
		t.Fatalf("% X", data)
	}
}

func TestWriterErrors(t *testing.T) {
	bad := []Config{
		{Config: reader.Config{Format: reader.Fixed}},
		{Config: reader.Config{Format: reader.Fixed, RecordLength: 2, RecordStartOffset: 1, RecordEndOffset: 1}},
		{Config: reader.Config{Format: reader.VariableBlockedBDW}, BlockSize: 5},
		{Config: reader.Config{Format: reader.Format(9)}},
		{Config: reader.Config{Format: reader.VariableRDW, RecordStartOffset: -1}},
	}
	for i, c := range bad {
		if _, err := New(io.Discard, c); err == nil {
			t.Errorf("config %d accepted", i)
		}
	}
	w, _ := New(io.Discard, Config{Config: reader.DefaultConfig(reader.VariableRDW, 0)})
	if err := w.Write(make([]byte, 70000)); err == nil {
		t.Fatal("record past the RDW limit accepted")
	}
	w, _ = New(io.Discard, Config{Config: reader.DefaultConfig(reader.VariableBlockedBDW, 0), BlockSize: 16})
	if err := w.Write(make([]byte, 9)); err == nil {
		t.Fatal("record larger than a block accepted")
	}
	w, _ = New(io.Discard, Config{Config: reader.Config{Format: reader.ASCIIText}})
	if err := w.Write([]byte("a\nb")); err == nil {
		t.Fatal("newline in a text record accepted")
	}
	w, _ = New(io.Discard, Config{Config: reader.Config{Format: reader.VariableRDW, MinRecordLength: 3, MaxRecordLength: 4}})
	if w.Write([]byte("ab")) == nil || w.Write([]byte("abcde")) == nil {
		t.Fatal("min/max not enforced")
	}
	_ = w.Close()
	if err := w.Write([]byte("abc")); err == nil {
		t.Fatal("write after close accepted")
	}
	w, _ = New(io.Discard, Config{Unframed: true})
	if err := w.Write([]byte("raw")); err != nil || w.Flush() != nil {
		t.Fatal(err)
	}
}
