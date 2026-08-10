package copybook

import (
	"strings"
	"testing"
)

// The cases below are inputs the parser used to accept while producing a layout
// that did not match the record on tape. A wrong offset is worse than a parse
// error: the decode succeeds, every field after the mistake is read from the
// wrong bytes, and nothing in the output says so. Each is now refused.

// "PIC X (05)" — a space between the symbol and its repeat count. A COBOL
// PICTURE character-string may not contain spaces, so a compiler rejects this.
// The parser used to size the item from the bare symbol and drop the orphaned
// "(05)", making the field one byte instead of five and shifting every field
// after it.
func TestPictureSplitBySpaceIsRejected(t *testing.T) {
	src := "       01  R.\n" +
		"           05  A  PIC X (05).\n" +
		"           05  B  PIC X(03).\n"
	_, err := Parse(src)
	if err == nil {
		t.Fatal("PIC X (05) was accepted; it must be rejected rather than sized as one byte")
	}
	if !strings.Contains(err.Error(), "may not contain spaces") {
		t.Errorf("error does not explain the cause: %v", err)
	}

	// The same split in a numeric PICTURE.
	if _, err := Parse("       01  R.\n           05  A  PIC 9 (04).\n"); err == nil {
		t.Error("PIC 9 (04) was accepted")
	}

	// A correctly written PICTURE is unaffected.
	root := layoutOf(t, "       01  R.\n           05  A  PIC X(05).\n           05  B  PIC X(03).\n")
	if root.RecordLength() != 8 {
		t.Errorf("record length %d, want 8", root.RecordLength())
	}
	if b := find(root, "B"); b == nil || b.Offset != 5 {
		t.Errorf("B offset %v, want 5", b)
	}
}

// A copybook that starts at 05 is a fragment: it is COPYed inside an 01 in the
// program and has no record boundary of its own. The parser used to return each
// top-level entry as a separate record, so a caller taking roots[0] decoded the
// first field as if it were the whole record and silently lost the rest.
func TestFragmentWithoutRecordLevelIsRejected(t *testing.T) {
	src := "           05  A  PIC X(05).\n" +
		"           05  B  PIC 9(03).\n"
	roots, err := ParseAll(src)
	if err == nil {
		t.Fatalf("fragment was accepted as %d record(s): %v", len(roots), RecordNames(roots))
	}
	if !strings.Contains(err.Error(), "fragment") {
		t.Errorf("error does not name the cause: %v", err)
	}

	// Wrapping the fragment in an 01 is the documented fix, and it works.
	root := layoutOf(t, "       01  R.\n"+src)
	if root.RecordLength() != 8 {
		t.Errorf("wrapped fragment: record length %d, want 8", root.RecordLength())
	}

	// A standalone 77 item is a record in its own right and stays valid.
	if _, err := ParseAll("       77  LONE  PIC X(04).\n"); err != nil {
		t.Errorf("77-level item rejected: %v", err)
	}
}

// COPY and EXEC SQL INCLUDE pull in text this parser never sees. Ignoring the
// statement would leave the included fields out of the layout and shift every
// offset after it, so both are refused with an error that says what to do.
func TestUnresolvedIncludeIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"COPY", "       01  R.\n           COPY OTHERBK.\n           05  A PIC X(02).\n", "COPY"},
		{"EXEC SQL INCLUDE", "       01  R.\n           EXEC SQL INCLUDE FOO END-EXEC.\n           05  A PIC X(02).\n", "INCLUDE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.src)
			if err == nil {
				t.Fatal("unresolved include was accepted")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "Expand") {
				t.Errorf("error is not actionable: %v", err)
			}
		})
	}
}
