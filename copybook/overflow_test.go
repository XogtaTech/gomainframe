package copybook

import (
	"strings"
	"testing"
)

// Every size in a layout is a product or sum of numbers the copybook chose.
// A copybook is input, so those numbers are checked before they are
// multiplied: X(8) OCCURS 2^61 used to wrap to a Span of 0, and every field
// after it overlapped the table.
func TestOccursSizesCannotOverflow(t *testing.T) {
	for _, src := range []string{
		// 8 * 2^61 = 2^64: wrapped to exactly 0.
		"01 R.\n 05 T PIC X(8) OCCURS 2305843009213693952 TIMES.\n 05 AFTER PIC X(4).\n",
		// Wraps negative.
		"01 R.\n 05 T PIC X(16) OCCURS 1152921504606846975 TIMES.\n",
		// Each level is modest; the product is not.
		"01 R.\n 05 G OCCURS 100000 TIMES.\n 10 H OCCURS 100000 TIMES.\n 15 F PIC X(1000).\n",
		// Siblings that are each legal but sum past the bound.
		"01 R.\n 05 A PIC X(16) OCCURS 50000000 TIMES.\n 05 B PIC X(16) OCCURS 50000000 TIMES.\n",
		// A count too large to be a number at all used to be ignored (OCCURS 1).
		"01 R.\n 05 T PIC X(8) OCCURS 99999999999999999999999 TIMES.\n",
		"01 R.\n 05 T PIC X(8) OCCURS 1 TO 99999999999999999999999 DEPENDING ON N.\n",
		"01 R.\n 05 T PIC X(8) OCCURS -5 TIMES.\n",
	} {
		root, err := Parse(src)
		if err == nil {
			err = Layout(root)
		}
		if err == nil {
			t.Errorf("accepted, record length %d:\n%s", root.RecordLength(), strings.TrimSpace(src))
		}
	}
}

// Ordinary tables still lay out, and the bound is an exact boundary.
func TestOccursWithinBoundsLaysOut(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 T PIC X(8) OCCURS 1000 TIMES.\n 05 AFTER PIC X(4).\n")
	if got := find(root, "AFTER").Offset; got != 8000 {
		t.Fatalf("AFTER at %d, want 8000", got)
	}
	if root.RecordLength() != 8004 {
		t.Fatalf("record length %d, want 8004", root.RecordLength())
	}
	// The largest table IBM Enterprise COBOL accepts still lays out (sizes
	// only; nothing is allocated).
	root = layoutOf(t, "01 R.\n 05 T PIC X(1) OCCURS 999999999 TIMES.\n")
	if root.RecordLength() != MaxOccurs || MaxOccurs != MaxRecordBytes {
		t.Fatalf("record length %d, want %d", root.RecordLength(), MaxOccurs)
	}
	if _, err := Parse("01 R.\n 05 T PIC X(1) OCCURS 1000000000 TIMES.\n"); err == nil {
		t.Fatal("an OCCURS count one past MaxOccurs was accepted")
	}
	// One byte past the record bound fails at Layout.
	root, err := Parse("01 R.\n 05 T PIC X(1) OCCURS 999999999 TIMES.\n 05 U PIC X.\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := Layout(root); err == nil {
		t.Fatal("a record one byte past MaxRecordBytes was laid out")
	}
}
