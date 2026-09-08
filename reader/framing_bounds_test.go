package reader

import (
	"bytes"
	"strings"
	"testing"
)

// A segment cannot be longer than the block that holds it.
//
// Without the bound, a corrupt RDW claiming more bytes than remain simply read
// them: the reader consumed the next block's BDW and the records behind it as
// this record's payload, and the block counter went negative. The output was a
// record assembled from two blocks with nothing to say so — data-shaped, and
// wrong.
func TestARDWLongerThanItsBlockIsRefused(t *testing.T) {
	var buf bytes.Buffer
	// A block declaring 4 + 4 + 6 bytes, whose RDW claims a 40-byte payload.
	buf.Write(bdwHdr(14))
	buf.Write(rdwHdr(40, false, 0))
	buf.WriteString("AAAAAA")
	// A well-formed block behind it, which the overlong read would have eaten.
	buf.Write(bdwHdr(4 + 4 + 6))
	buf.Write(rdwHdr(6, false, 0))
	buf.WriteString("BBBBBB")

	cfg := DefaultConfig(VariableBlockedBDW, 0)
	cfg.RDWPartOfRecordLength = false
	rr := NewWithConfig(bytes.NewReader(buf.Bytes()), cfg)

	_, err := rr.Next()
	if err == nil {
		t.Fatal("an RDW longer than its block must be refused, not read across the boundary")
	}
	if !strings.Contains(err.Error(), "remain in the block") {
		t.Errorf("the error should say what did not fit: %v", err)
	}
}

// Only a middle or a last segment continues a spanned record. A "first" is the
// start of a different record and a "complete" is a whole one; appending either
// produced one record made of two, and the loop ended quietly on the complete
// segment after swallowing it.
func TestASpannedRecordRefusesAnInvalidContinuation(t *testing.T) {
	for _, c := range []struct {
		name string
		flag byte
	}{
		{"a first segment cannot continue a record", segFirst},
		{"a complete record cannot continue one", segComplete},
	} {
		var buf bytes.Buffer
		block := 4 + (4 + 3) + (4 + 3)
		buf.Write(bdwHdr(block))
		buf.Write(rdwHdr(3, false, segFirst))
		buf.WriteString("AAA")
		buf.Write(rdwHdr(3, false, c.flag))
		buf.WriteString("BBB")

		cfg := DefaultConfig(VariableBlockedBDW, 0)
		cfg.RDWPartOfRecordLength = false
		rr := NewWithConfig(bytes.NewReader(buf.Bytes()), cfg)

		got, err := rr.Next()
		if err == nil {
			t.Errorf("%s: got %q, want an error", c.name, got)

			continue
		}
		if !strings.Contains(err.Error(), "cannot continue a spanned record") {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// The valid sequence still assembles: first, middle, last.
func TestAWellFormedSpannedRecordStillJoins(t *testing.T) {
	var buf bytes.Buffer
	block := 4 + 3*(4+3)
	buf.Write(bdwHdr(block))
	buf.Write(rdwHdr(3, false, segFirst))
	buf.WriteString("AAA")
	buf.Write(rdwHdr(3, false, segMiddle))
	buf.WriteString("BBB")
	buf.Write(rdwHdr(3, false, segLast))
	buf.WriteString("CCC")

	cfg := DefaultConfig(VariableBlockedBDW, 0)
	cfg.RDWPartOfRecordLength = false
	rr := NewWithConfig(bytes.NewReader(buf.Bytes()), cfg)

	got, err := rr.Next()
	if err != nil {
		t.Fatalf("a well-formed spanned record must still join: %v", err)
	}
	if string(got) != "AAABBBCCC" {
		t.Fatalf("got %q, want AAABBBCCC", got)
	}
}
