package copybook

import (
	"strings"
	"testing"
)

// ---- PICTURE parsing edge cases -------------------------------------------

func TestPictureMalformed(t *testing.T) {
	cases := map[string]string{
		"unclosed repeat":      "X(5",
		"non-numeric repeat":   "X(abc)",
		"explicit-point count": "9(abc).99",
		"no data positions":    "SV",
	}
	for name, pic := range cases {
		if p, err := parsePicture(pic); err == nil {
			t.Errorf("%s: PIC %q should be rejected, got %+v", name, pic, p)
		}
	}
}

func TestPictureDBCS(t *testing.T) {
	for _, pic := range []string{"N(5)", "G(5)", "NNNNN"} {
		p, err := parsePicture(pic)
		if err != nil {
			t.Errorf("%s: %v", pic, err)
			continue
		}
		if p.Category != CatDBCS || p.Chars != 5 {
			t.Errorf("%s: category=%v chars=%d, want CatDBCS/5", pic, p.Category, p.Chars)
		}
		n := &Node{Name: "F", Occurs: 1, Pic: p, Usage: Display}
		if w, _ := elemBytes(n); w != 10 {
			t.Errorf("%s: %d bytes, want 10 (two per character)", pic, w)
		}
	}
}

// An unsupported symbol that is neither numeric nor report-editing is skipped.
func TestPictureUnknownSymbolSkipped(t *testing.T) {
	p, err := parsePicture("9(3)E")
	if err != nil {
		t.Fatal(err)
	}
	if p.Category != CatNumeric || p.Digits != 3 {
		t.Errorf("got category=%v digits=%d, want CatNumeric/3", p.Category, p.Digits)
	}
}

// CR and DB must be recognised as the *first* editing symbol, not only after a
// Z or a comma has already flagged the PICTURE as edited.
func TestEditedPictureLeadingCRDB(t *testing.T) {
	for pic, width := range map[string]int{"999CR": 5, "999DB": 5, "S999CR": 5} {
		p, err := parsePicture(pic)
		if err != nil {
			t.Errorf("%s: %v", pic, err)
			continue
		}
		if p.Category != CatEdited {
			t.Errorf("%s: category %v, want CatEdited", pic, p.Category)
			continue
		}
		if p.Chars != width || !p.Signed {
			t.Errorf("%s: width=%d signed=%v, want %d/true", pic, p.Chars, p.Signed, width)
		}
	}
}

// S, V and P occupy no storage in an edited PICTURE.
func TestEditedPictureNonStorageSymbols(t *testing.T) {
	p, err := parsePicture("SPV9(3)CR")
	if err != nil {
		t.Fatal(err)
	}
	if p.Chars != 5 || !p.Signed {
		t.Errorf("width=%d signed=%v, want 5/true", p.Chars, p.Signed)
	}
}

// ---- layout: alignment and sizing -----------------------------------------

func TestElemAlignAllUsages(t *testing.T) {
	src := "01 R.\n" +
		" 05 A PIC X.\n" +
		" 05 F1 COMP-1 SYNC.\n" +
		" 05 B PIC X.\n" +
		" 05 F2 COMP-2 SYNC.\n" +
		" 05 C PIC X.\n" +
		" 05 W PIC 9(37) COMP SYNC.\n" +
		" 05 P PIC S9(5) COMP-3 SYNC.\n"
	root := layoutOf(t, src)
	// COMP-1 aligns on 4, COMP-2 on 8.
	if got := find(root, "F1").Offset; got != 4 {
		t.Errorf("COMP-1 SYNC offset %d, want 4", got)
	}
	if got := find(root, "F2").Offset; got != 16 {
		t.Errorf("COMP-2 SYNC offset %d, want 16", got)
	}
	// A binary item wider than 8 bytes still aligns on the largest natural
	// boundary rather than on its own size.
	w := find(root, "W")
	if w.ElemLen != 16 || w.Offset%8 != 0 {
		t.Errorf("wide COMP SYNC: len=%d offset=%d (want 16 bytes, 8-aligned)", w.ElemLen, w.Offset)
	}
	// SYNC has no effect on PACKED.
	if p := find(root, "P"); p.Offset != w.Offset+16 {
		t.Errorf("COMP-3 SYNC offset %d, want %d (no alignment)", p.Offset, w.Offset+16)
	}
}

// A SYNCHRONIZED binary item that carries no PICTURE has no natural size, so it
// must not force alignment.
func TestElemAlignBinaryWithoutPicture(t *testing.T) {
	n := &Node{Name: "B", Occurs: 1, Usage: Binary, Sync: true}
	if got := elemAlign(n, true); got != 1 {
		t.Errorf("alignment %d, want 1 for a BINARY item with no PICTURE", got)
	}
}

func TestElemBytesFloatUsages(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A COMP-1.\n 05 B COMP-2.\n 05 C PIC 9(4) COMP-1.\n 05 D PIC 9(4) COMP-2.\n")
	for name, want := range map[string]int{"A": 4, "B": 8, "C": 4, "D": 8} {
		if got := find(root, name).ElemLen; got != want {
			t.Errorf("%s: %d bytes, want %d", name, got, want)
		}
	}
}

func TestElemBytesUnknownUsage(t *testing.T) {
	n := &Node{
		Name: "F", Occurs: 1, Usage: Usage(99),
		Pic: &PicInfo{Category: CatNumeric, Digits: 3},
	}
	if _, err := elemBytes(n); err == nil {
		t.Error("an unknown usage must be rejected")
	}
}

func TestRoundUpNoAlignment(t *testing.T) {
	for _, a := range []int{0, 1, -1} {
		if got := roundUp(7, a); got != 7 {
			t.Errorf("roundUp(7, %d) = %d, want 7", a, got)
		}
	}
}

// REDEFINES naming something that is not a sibling falls back to the current
// offset rather than failing the whole layout.
func TestRedefinesUnknownTarget(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A PIC X(4).\n 05 B REDEFINES NOPE PIC X(2).\n 05 C PIC X.\n")
	if b := find(root, "B"); b.Offset != 4 {
		t.Errorf("B offset %d, want 4 (the current position)", b.Offset)
	}
	if findSibling(root, "NOPE") != nil {
		t.Error("findSibling must return nil for an unknown name")
	}
}

// A bad PICTURE inside a group has to surface from Layout, at both nesting
// depths.
func TestLayoutErrorPropagates(t *testing.T) {
	for _, src := range []string{
		"01 R.\n 05 G.\n   10 BAD USAGE DISPLAY.\n",
		"01 R.\n 05 G.\n   10 H.\n     15 BAD USAGE DISPLAY.\n",
	} {
		root, err := Parse(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if err := Layout(root); err == nil {
			t.Errorf("an elementary item with no PICTURE must fail layout:\n%s", src)
		}
	}
}

// ---- tokenizer / entry parsing --------------------------------------------

func TestCommentLines(t *testing.T) {
	src := "      * a free-format comment\n" +
		"      *================================\n" +
		"       01 R.\n" +
		"      /page eject comment\n" +
		"           05 A PIC X(3).\n"
	root := layoutOf(t, src)
	if root.RecordLength() != 3 || len(root.Children) != 1 {
		t.Errorf("comments not skipped: len=%d fields=%d", root.RecordLength(), len(root.Children))
	}
}

func TestPeriodAsSeparateToken(t *testing.T) {
	root := layoutOf(t, "01 R .\n 05 A PIC X(3) .\n 05 B PIC X(2) .\n")
	if root.RecordLength() != 5 || len(root.Children) != 2 {
		t.Errorf("standalone periods: len=%d fields=%d", root.RecordLength(), len(root.Children))
	}
}

func TestClauseVariants(t *testing.T) {
	src := "01 R.\n" +
		" 05 A PIC S9(4) USAGE IS COMP-2.\n" +
		" 05 B PIC S9(4) COMP SYNC LEFT.\n" +
		" 05 C PIC S9(4) COMP SYNCHRONIZED RIGHT.\n" +
		" 05 D PIC X(3) VALUE 'A B C'.\n" +
		" 05 E PIC X(2) VALUE ZERO.\n"
	root := layoutOf(t, src)
	if a := find(root, "A"); a.Usage != Comp2 || a.ElemLen != 8 {
		t.Errorf("USAGE IS COMP-2: usage=%v len=%d", a.Usage, a.ElemLen)
	}
	for _, n := range []string{"B", "C"} {
		f := find(root, n)
		if !f.Sync || f.Usage != Binary {
			t.Errorf("%s: sync=%v usage=%v", n, f.Sync, f.Usage)
		}
	}
	if d := find(root, "D"); d.ElemLen != 3 {
		t.Errorf("VALUE with a multi-token literal: len=%d, want 3", d.ElemLen)
	}
	if e := find(root, "E"); e.ElemLen != 2 {
		t.Errorf("VALUE ZERO: len=%d, want 2", e.ElemLen)
	}
}

func TestEntryErrors(t *testing.T) {
	if _, err := Parse("01 R.\n 05 A PIC.\n"); err == nil {
		t.Error("PICTURE with no value must be rejected")
	}
	if _, err := Parse("01 R.\n XX A PIC X.\n"); err == nil {
		t.Error("a non-numeric level must be rejected")
	}
	if _, err := Parse(""); err == nil {
		t.Error("an empty copybook must be rejected")
	}
	if _, err := Parse("   \n\n  \n"); err == nil {
		t.Error("a whitespace-only copybook must be rejected")
	}
}

// A SIGN clause followed by an unrelated clause must stop consuming tokens.
func TestSignClauseStopsAtNextClause(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A PIC S9(4) SIGN IS LEADING SEPARATE OCCURS 2.\n")
	a := find(root, "A")
	if a.Occurs != 2 {
		t.Errorf("OCCURS after a SIGN clause: occurs=%d, want 2", a.Occurs)
	}
	if a.ElemLen != 5 || a.Span != 10 {
		t.Errorf("len=%d span=%d, want 5/10", a.ElemLen, a.Span)
	}
}

func TestSelectRequiresNameAndListsLayouts(t *testing.T) {
	roots, err := ParseAll("01 A-REC.\n 05 X PIC X.\n01 B-REC.\n 05 Y PIC X.\n")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Select(roots, "")
	if err == nil {
		t.Fatal("an empty name with several layouts must be rejected")
	}
	for _, want := range []string{"A-REC", "B-REC", "2 record layouts"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %q; got %v", want, err)
		}
	}
	if got := RecordNames(roots); len(got) != 2 || got[0] != "A-REC" || got[1] != "B-REC" {
		t.Errorf("RecordNames = %v", got)
	}
}

// A comment marker outside column 7 — a short line, or a free-format copybook
// that indents differently.
func TestShortAndFreeFormatComments(t *testing.T) {
	src := "*x\n" +
		"  * indented comment\n" +
		"01 R.\n" +
		"* another\n" +
		" 05 A PIC X(3).\n"
	root := layoutOf(t, src)
	if root.RecordLength() != 3 || len(root.Children) != 1 {
		t.Errorf("comments not skipped: len=%d fields=%d", root.RecordLength(), len(root.Children))
	}
}

// A layout error inside a REDEFINES subtree must surface too.
func TestLayoutErrorInsideRedefines(t *testing.T) {
	root, err := Parse("01 R.\n 05 A PIC X(4).\n 05 B REDEFINES A.\n   10 BAD USAGE DISPLAY.\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := Layout(root); err == nil {
		t.Error("a bad PICTURE inside a REDEFINES must fail layout")
	}
}
