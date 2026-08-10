package canon

import "testing"

// nestedViewCopybook is the shape of a real multi-view record: a group of
// fields common to every view — carrying the discriminator — followed by one
// base view and its redefinitions. The discriminator is a level below the 01,
// which is where a record-type code actually lives.
const nestedViewCopybook = "01 R.\n" +
	" 02 COMMON-PART.\n" +
	"  05 RECTYPE PIC X(1).\n" +
	" 02 A-VIEW.\n" +
	"  05 A-NUM PIC 9(4).\n" +
	" 02 B-VIEW REDEFINES A-VIEW.\n" +
	"  05 B-TEXT PIC X(4).\n"

// nestedViewData is one record of each type. The B record's text contains a
// period (EBCDIC 0x4B) — a byte whose low nibble is 0xB, so it is not a legal
// zoned digit. Decoding that record through A-VIEW is exactly the failure this
// selection exists to prevent.
func nestedViewData() []byte {
	return cat(
		text("A", 1), zoned(1234, 4),
		text("B", 1), text("XY.Z", 4),
	)
}

func nestedViewOptions() Options {
	opt := Default()
	opt.SegmentField = "RECTYPE"
	opt.RedefineSegmentIdMap = map[string]string{"A-VIEW": "A", "B-VIEW": "B"}
	opt.RecordLength = 5
	return opt
}

// TestRedefineSelectionFindsNestedDiscriminator is the regression test for a
// discriminator that is not a direct child of the 01. The lookup used to search
// only the 01's immediate children, so the field was never found, no view ever
// matched its segment id, and every redefine was decoded over every record.
func TestRedefineSelectionFindsNestedDiscriminator(t *testing.T) {
	rows, err := DecodeFile(nestedViewCopybook, nestedViewData(), nestedViewOptions())
	if err != nil {
		t.Fatalf("decoding with a nested discriminator: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}

	a, ok := rows[0]["a_view"].(map[string]any)
	if !ok {
		t.Fatalf("record A: live view a_view is %T (%v), want a decoded group", rows[0]["a_view"], rows[0]["a_view"])
	}
	if a["a_num"] != int64(1234) {
		t.Errorf("record A: a_num = %v, want 1234", a["a_num"])
	}
	if rows[0]["b_view"] != nil {
		t.Errorf("record A: b_view = %v, want nil — it is not the live view", rows[0]["b_view"])
	}

	b, ok := rows[1]["b_view"].(map[string]any)
	if !ok {
		t.Fatalf("record B: live view b_view is %T (%v), want a decoded group", rows[1]["b_view"], rows[1]["b_view"])
	}
	if b["b_text"] != "XY.Z" {
		t.Errorf("record B: b_text = %v, want %q", b["b_text"], "XY.Z")
	}
	if rows[1]["a_view"] != nil {
		t.Errorf("record B: a_view = %v, want nil — decoding text as zoned is the bug", rows[1]["a_view"])
	}
}

// TestRedefineSelectionUnselectedFails records why the selection matters: with
// no discriminator configured every view is decoded over every record, and the
// B record's text is read as a zoned number and rejected.
func TestRedefineSelectionUnselectedFails(t *testing.T) {
	opt := Default()
	opt.RecordLength = 5
	_, err := DecodeFile(nestedViewCopybook, nestedViewData(), opt)
	if err == nil {
		t.Fatal("decoding every view over every record should have failed on the text record")
	}
}

// TestRedefineSelectionIgnoresOccursAndViews pins the two subtrees the search
// must not enter. A name matching the discriminator inside a redefine view or
// an OCCURS table must not be picked up: the first is circular (which view is
// live is what the discriminator decides) and the second has one offset per
// element. Here the only usable RECTYPE is the nested one in the common group.
func TestRedefineSelectionIgnoresOccursAndViews(t *testing.T) {
	cpy := "01 R.\n" +
		" 02 TBL OCCURS 2 TIMES.\n" +
		"  05 RECTYPE PIC X(1).\n" +
		" 02 COMMON-PART.\n" +
		"  05 RECTYPE PIC X(1).\n" +
		" 02 A-VIEW.\n" +
		"  05 A-NUM PIC 9(4).\n" +
		" 02 B-VIEW REDEFINES A-VIEW.\n" +
		"  05 B-TEXT PIC X(4).\n"
	opt := nestedViewOptions()
	opt.RecordLength = 7
	// Bytes 0-1 are the OCCURS table, holding "B" twice; byte 2 is the real
	// discriminator and says "A". Reading the table would select the wrong view.
	data := cat(text("B", 1), text("B", 1), text("A", 1), zoned(1234, 4))

	rows, err := DecodeFile(cpy, data, opt)
	if err != nil {
		t.Fatalf("decoding: %v", err)
	}
	a, ok := rows[0]["a_view"].(map[string]any)
	if !ok {
		t.Fatalf("live view a_view is %T (%v) — the OCCURS copy of RECTYPE was used", rows[0]["a_view"], rows[0]["a_view"])
	}
	if a["a_num"] != int64(1234) {
		t.Errorf("a_num = %v, want 1234", a["a_num"])
	}
}
