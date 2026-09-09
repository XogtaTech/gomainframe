package reader

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// A block that ends early is truncation, not the end of the file.
//
// The two halves of one failure were reported two different ways. A BDW
// promising three hundred bytes with the input stopping immediately after it
// returned plain io.EOF — which every caller reads as "that was all of it" —
// while the same truncation one field later, in the middle of an RDW, returned
// ErrUnexpectedEOF from io.ReadFull's own partial read.
//
// The difference matters for the thing this library is for. A mainframe unload
// arrives over a transfer that can be cut short, and a file that stopped in the
// middle of a block must not look like a file that ended at a record boundary.
func TestABlockThatEndsEarlyIsNotACleanEnd(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []byte
	}{
		{"the input stops right after a BDW", []byte{0x01, 0x2c, 0x00, 0x00}},
		{"the input stops inside an RDW", []byte{0x01, 0x2c, 0x00, 0x00, 0x00, 0x08}},
		{"the input stops inside a payload", []byte{0x01, 0x2c, 0x00, 0x00, 0x00, 0x0c, 0x00, 0x00, 0x41}},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := DefaultConfig(VariableBlockedBDW, 0)
			cfg.NoDecompress = true
			rr := NewWithConfig(bytes.NewReader(c.in), cfg)
			_, err := rr.Next()
			if err == nil {
				t.Fatal("a truncated block read as a record")
			}
			if errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("truncation reported as a clean end (%v); a transfer cut short would "+
					"look like a complete unload", err)
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("err = %v, want it to wrap io.ErrUnexpectedEOF", err)
			}
		})
	}
}

// And a file that really does end at a boundary still ends cleanly, or every
// complete unload would look truncated.
func TestACompleteFileStillEndsCleanly(t *testing.T) {
	// One block of twelve bytes: its BDW, one RDW of eight (which counts its
	// own four), and four bytes of payload.
	block := []byte{0x00, 0x0c, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 'A', 'B', 'C', 'D'}
	cfg := DefaultConfig(VariableBlockedBDW, 0)
	cfg.NoDecompress = true
	rr := NewWithConfig(bytes.NewReader(block), cfg)
	rec, err := rr.Next()
	if err != nil {
		t.Fatalf("the one record did not read: %v", err)
	}
	if string(rec) != "ABCD" {
		t.Fatalf("record = %q, want ABCD", rec)
	}
	if _, err := rr.Next(); !errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("the end of a complete file reported as %v, want a clean EOF", err)
	}
}
