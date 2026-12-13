package copybook

import (
	"strings"
	"testing"
)

// The cases in this file are patterns found in real-world copybooks, written
// here as short invented fragments (a few are modelled on Cobrix's test corpus
// and the AWS mainframe-data-utilities samples; see THIRD_PARTY_NOTICES.md).
// Each pattern broke the parser or produced a wrong layout when gomainframe was
// first run against such copybooks.

// A copybook that has been through a DOS/Windows toolchain ends with a Ctrl-Z
// EOF marker. Six of Cobrix's copybooks do.
func TestCtrlZEndOfFile(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A PIC X(3).\n\x1a")
	if root.RecordLength() != 3 {
		t.Errorf("record length %d, want 3", root.RecordLength())
	}
	// Anything after the marker is padding, not program text.
	root = layoutOf(t, "01 R.\n 05 A PIC X(3).\n\x1a\x00\x00garbage")
	if len(root.Children) != 1 {
		t.Errorf("got %d fields, want 1", len(root.Children))
	}
}

// Columns 1-6 are the sequence area. Real copybooks put change tags there, and
// treating that text as program text makes the entry unparseable.
func TestSequenceAreaWithText(t *testing.T) {
	src := "       01  REC.\n" +
		"          03 A                              PIC X(003).\n" +
		"RESERV    03 FILLER                         PIC X(014).\n" +
		"          03 B                              PIC X(002).\n"
	root := layoutOf(t, src)
	if root.RecordLength() != 19 {
		t.Errorf("record length %d, want 19", root.RecordLength())
	}
	if len(root.Children) != 3 {
		t.Fatalf("got %d fields, want 3", len(root.Children))
	}

	// A numeric sequence area must not be read as a level number either.
	src = "000100 01  REC.\n000200     03 A PIC X(3).\n"
	root = layoutOf(t, src)
	if root.Name != "REC" || root.RecordLength() != 3 {
		t.Errorf("numeric sequence area: root=%q len=%d", root.Name, root.RecordLength())
	}
}

// Free-format code must not be mistaken for a sequence area just because
// column 7 happens to be blank.
func TestFreeFormatNotTreatedAsSequenceArea(t *testing.T) {
	// "05 A   PIC X(4)." has a blank in column 7 but no level number after it.
	root := layoutOf(t, "01 R.\n05 A   PIC X(4).\n05 B   PIC X(2).\n")
	if root.RecordLength() != 6 {
		t.Errorf("record length %d, want 6", root.RecordLength())
	}
	if len(root.Children) != 2 {
		t.Errorf("got %d fields, want 2", len(root.Children))
	}
}

// A card padded with blanks past column 80 must still have its identification
// area stripped; otherwise the sequence number becomes a bogus entry.
func TestIdentificationAreaOnPaddedCard(t *testing.T) {
	// The :PFX: tag is the COPY ... REPLACING placeholder syntax.
	code := "          05 :PFX:-ORDER-STATUS-CD             PIC 9(002)."
	line := code + strings.Repeat(" ", 72-len(code)) + "00415000" + strings.Repeat(" ", 40)
	root := layoutOf(t, "       01 REC.\n"+line+"\n")
	if len(root.Children) != 1 || root.RecordLength() != 2 {
		t.Errorf("got %d fields, record length %d; want 1 field of 2 bytes",
			len(root.Children), root.RecordLength())
	}
}

// SKIP1/SKIP2/SKIP3/EJECT are printer directives with no storage, and they carry
// no terminating period, so they merge into the next entry's token list.
func TestCompilerDirectingStatements(t *testing.T) {
	src := "01 REC.\n" +
		"   03 A PIC X(3).\n" +
		"SKIP1\n" +
		"   03 B PIC X(2).\n" +
		"EJECT\n" +
		"   03 C PIC X(1).\n"
	root := layoutOf(t, src)
	if root.RecordLength() != 6 {
		t.Errorf("record length %d, want 6", root.RecordLength())
	}
	if len(root.Children) != 3 {
		t.Errorf("got %d fields, want 3", len(root.Children))
	}
}

// A single copybook routinely holds the header, detail and trailer layouts of
// one file. Parse reports them; ParseAll and Select give access to each.
func TestMultipleRecordLayouts(t *testing.T) {
	src := "01 CLI-HEADER.\n   03 H PIC X(4).\n" +
		"01 CLI-DETAIL.\n   03 D PIC X(9).\n" +
		"01 CLI-TRAILER.\n   03 T PIC X(2).\n"

	roots, err := ParseAll(src)
	if err != nil {
		t.Fatalf("ParseAll: %v", err)
	}
	if len(roots) != 3 {
		t.Fatalf("got %d records, want 3", len(roots))
	}

	// Parse still enforces one record, but the error must name them.
	_, err = Parse(src)
	if err == nil {
		t.Fatal("Parse must reject a multi-record copybook")
	}
	for _, want := range []string{"CLI-HEADER", "CLI-DETAIL", "CLI-TRAILER"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should list %s: %v", want, err)
		}
	}

	sel, err := Select(roots, "cli_detail") // case- and separator-insensitive
	if err != nil {
		t.Fatal(err)
	}
	if err := Layout(sel); err != nil {
		t.Fatal(err)
	}
	if sel.Name != "CLI-DETAIL" || sel.RecordLength() != 9 {
		t.Errorf("selected %q len=%d, want CLI-DETAIL/9", sel.Name, sel.RecordLength())
	}
	if _, err := Select(roots, "NOPE"); err == nil {
		t.Error("selecting an unknown record must fail")
	}
}

// COMP-0 is a binary usage. Treating it as DISPLAY gave it one byte too many
// and shifted every following field.
func TestComp0IsBinary(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A PIC 9(3) COMP-0.\n 05 B PIC X(2).\n")
	a := find(root, "A")
	if a.Usage != Binary || a.ElemLen != 2 {
		t.Errorf("COMP-0: usage=%v len=%d, want Binary/2", a.Usage, a.ElemLen)
	}
	if find(root, "B").Offset != 2 {
		t.Errorf("B offset %d, want 2", find(root, "B").Offset)
	}
}

// Binary items wider than 18 digits occur in real copybooks. Capping the width
// at 8 bytes truncated the value and shifted the rest of the record.
func TestBinaryWidthBeyondEighteenDigits(t *testing.T) {
	cases := map[int]int{
		1: 2, 4: 2, 5: 4, 9: 4, 10: 8, 18: 8, // IBM's table
		19: 9, 20: 9, 28: 12, 37: 16, // beyond it
	}
	for digits, want := range cases {
		if got := BinaryWidth(digits); got != want {
			t.Errorf("BinaryWidth(%d) = %d, want %d", digits, got, want)
		}
	}
	// The total digit count includes the fractional part.
	root := layoutOf(t, "01 R.\n 05 A PIC 9(18)V9(10) COMP.\n")
	if got := find(root, "A").ElemLen; got != 12 {
		t.Errorf("PIC 9(18)V9(10) COMP = %d bytes, want 12", got)
	}
}

// "PIC 99V99 SIGN IS LEADING SEPARATE" has no S in the PICTURE, but the
// separate sign still occupies a byte.
func TestSignClauseWithoutSInPicture(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A PIC 99V99 SIGN IS LEADING SEPARATE CHARACTER.\n 05 B PIC X.\n")
	a := find(root, "A")
	if a.ElemLen != 5 {
		t.Errorf("ElemLen %d, want 5 (4 digits + the sign byte)", a.ElemLen)
	}
	if !a.Pic.Signed {
		t.Error("a SIGN clause must make the item signed")
	}
	if find(root, "B").Offset != 5 {
		t.Errorf("B offset %d, want 5", find(root, "B").Offset)
	}
}

// A PICTURE whose only non-numeric symbol is '.' stores a literal decimal point
// and is otherwise a plain zoned numeric — its digits still carry an overpunched
// sign, so it must not be treated as a report-edited string.
func TestExplicitDecimalPointPicture(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A PIC S9(3).99.\n 05 B PIC X.\n")
	a := find(root, "A")
	if !a.Pic.ExplicitPoint || a.Pic.Category != CatNumeric {
		t.Errorf("category=%v explicitPoint=%v", a.Pic.Category, a.Pic.ExplicitPoint)
	}
	if a.ElemLen != 6 {
		t.Errorf("ElemLen %d, want 6 (5 digits + the point)", a.ElemLen)
	}
	if a.Pic.Scale != 2 {
		t.Errorf("scale %d, want 2", a.Pic.Scale)
	}
	if find(root, "B").Offset != 6 {
		t.Errorf("B offset %d, want 6", find(root, "B").Offset)
	}
}

// V is an implied decimal point in a report-editing PICTURE too: "+9(6)V99"
// stores 9 characters and carries a scale of 2.
func TestImpliedPointInEditedPicture(t *testing.T) {
	p, err := parsePicture("+9(6)V99")
	if err != nil {
		t.Fatal(err)
	}
	if p.Category != CatEdited {
		t.Fatalf("category %v, want CatEdited", p.Category)
	}
	if p.Chars != 9 || p.Scale != 2 {
		t.Errorf("width=%d scale=%d, want 9/2", p.Chars, p.Scale)
	}
}

// An alphanumeric-edited PICTURE mixes character positions with insertion
// characters: "X(3)BBX(3)" is eight stored bytes, not two. Sizing it by the
// insertion characters alone truncated the field and shifted the record.
func TestAlphanumericEditedPicture(t *testing.T) {
	cases := map[string]int{
		"X(3)BBX(3)": 8,
		"BBBB":       4,
		"99BB99":     6,
		"A(2)B A(2)": 5,
		"X(4)/X(4)":  9,
		"XXBXX":      5,
	}
	for pic, want := range cases {
		p, err := parsePicture(pic)
		if err != nil {
			t.Errorf("PIC %s: %v", pic, err)
			continue
		}
		if p.Chars != want {
			t.Errorf("PIC %s: %d stored characters, want %d", pic, p.Chars, want)
		}
	}
	// The record layout has to follow.
	root := layoutOf(t, "01 R.\n 05 A PIC X(3)BBX(3).\n 05 B PIC X(2).\n")
	if f := find(root, "A"); f.ElemLen != 8 {
		t.Errorf("A is %d bytes, want 8", f.ElemLen)
	}
	if f := find(root, "B"); f.Offset != 8 {
		t.Errorf("B starts at %d, want 8", f.Offset)
	}
}
