package copybook

import (
	"strings"
	"testing"
)

func layoutOf(t *testing.T, src string) *Node {
	t.Helper()
	root, err := Parse(src)
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, src)
	}
	if err := Layout(root); err != nil {
		t.Fatalf("layout: %v", err)
	}
	return root
}

func find(root *Node, name string) *Node {
	for _, c := range root.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
		if f := find(c, name); f != nil {
			return f
		}
	}
	return nil
}

// A copybook is untrusted input, so a repeat count must be bounded before it is
// used to size anything. "PIC P(855555555)" previously drove a multi-gigabyte
// allocation during parsing.
func TestPictureRepeatCountBounded(t *testing.T) {
	rejected := []string{
		"01 R.\n 05 F PIC X(50000000).\n",
		"01 R.\n 05 F PIC 9(999999999).\n",
		"0 PIC P(855555555)",
		"01 R.\n 05 F PIC X(16777216).\n",   // one past the maximum item size
		"01 R.\n 05 F PIC X(0).\n",          // non-positive
		"01 R.\n 05 F PIC X(-4).\n",         // negative
		"01 R.\n 05 F PIC ZZZ(99999999).\n", // the edited path is bounded too
	}
	for _, src := range rejected {
		if _, err := Parse(src); err == nil {
			t.Errorf("expected a bounds error for %q", strings.TrimSpace(src))
		}
	}
	// The largest legal item must still parse.
	root := layoutOf(t, "01 R.\n 05 F PIC X(16777215).\n")
	if find(root, "F").ElemLen != MaxPictureRepeat {
		t.Errorf("ElemLen = %d, want %d", find(root, "F").ElemLen, MaxPictureRepeat)
	}
	// Positions that sum past the limit are caught even when each count is legal.
	if _, err := Parse("01 R.\n 05 F PIC X(9000000)X(9000000).\n"); err == nil {
		t.Error("summed positions above the maximum item size must be rejected")
	}
}

// COMP-3U (unsigned packed) has no sign nibble: every nibble is a digit, so the
// field is ceil(digits/2) bytes, not digits/2+1.
func TestComp3UnsignedWidth(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A PIC 9(4) COMP-3U.\n 05 B PIC 9(5) COMP-3U.\n 05 C PIC 9(4) COMP-3.\n")
	cases := map[string]int{"A": 2, "B": 3, "C": 3}
	for name, want := range cases {
		if got := find(root, name).ElemLen; got != want {
			t.Errorf("%s: ElemLen = %d, want %d", name, got, want)
		}
	}
	if !find(root, "A").PackedUnsigned {
		t.Error("COMP-3U must set PackedUnsigned")
	}
	if find(root, "C").PackedUnsigned {
		t.Error("plain COMP-3 must not set PackedUnsigned")
	}
}

// A clause that crosses column 72 must not be silently discarded in a
// free-format copybook: dropping "COMP-3" turns an 8-byte packed field into a
// 15-byte DISPLAY one and shifts everything after it.
func TestSourceFormatColumn72(t *testing.T) {
	const name = "CUSTOMER-ACCOUNT-BALANCE-AMOUNT-TOTAL-FIELD"
	long := "       05  " + name + "   PIC S9(13)V99 COMP-3.\n"
	if len(long) <= 73 || len(long) > 80 {
		t.Fatalf("fixture line is %d chars; it must cross column 72 but stay under 80", len(long))
	}

	// Auto: column 72 falls mid-token, so the line is kept whole.
	if f := find(layoutOf(t, "01 R.\n"+long), name); f.Usage != Packed || f.ElemLen != 8 {
		t.Errorf("auto: usage=%v len=%d, want Packed/8", f.Usage, f.ElemLen)
	}
	// Free: never truncated.
	root, err := ParseWithFormat("01 R.\n"+long, FreeFormat)
	if err != nil {
		t.Fatal(err)
	}
	_ = Layout(root)
	if f := find(root, name); f.Usage != Packed {
		t.Errorf("free: usage=%v, want Packed", f.Usage)
	}
	// Fixed: the identification area is stripped, so the clause is lost.
	root, err = ParseWithFormat("01 R.\n"+long, FixedFormat)
	if err != nil {
		t.Fatal(err)
	}
	_ = Layout(root)
	if f := find(root, name); f.Usage == Packed {
		t.Error("fixed format should have truncated the COMP-3 clause")
	}
}

// A genuine fixed-format card — code padded to a blank column 72, then an
// 8-character sequence area — must still have that area stripped.
func TestSourceFormatStripsSequenceArea(t *testing.T) {
	code := "       05  AMT   PIC S9(3) COMP-3."
	line := code + strings.Repeat(" ", 72-len(code)) + "SEQ00010\n"
	if len(line) != 81 {
		t.Fatalf("fixture is %d chars, want 81 (80 + newline)", len(line))
	}
	root := layoutOf(t, "01 R.\n"+line)
	if len(root.Children) != 1 {
		t.Fatalf("sequence area leaked into the token stream: %d children", len(root.Children))
	}
	if f := find(root, "AMT"); f == nil || f.Usage != Packed {
		t.Errorf("AMT not parsed as COMP-3: %+v", f)
	}
}

func TestUsageDecfloat(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 A USAGE DECFLOAT.\n 05 B USAGE DECFLOAT(34).\n")
	for name, want := range map[string]int{"A": 8, "B": 16} {
		f := find(root, name)
		if f.Usage != DecFloat {
			t.Errorf("%s: usage=%v, want DecFloat", name, f.Usage)
		}
		if f.ElemLen != want {
			t.Errorf("%s: ElemLen=%d, want %d", name, f.ElemLen, want)
		}
	}
}

func TestHasODO(t *testing.T) {
	flat := layoutOf(t, "01 R.\n 05 A PIC X.\n")
	if HasODO(flat) {
		t.Error("a copybook with no DEPENDING ON must not report ODO")
	}
	nested := layoutOf(t, "01 R.\n 05 N PIC 9(2).\n 05 G.\n   10 T OCCURS 1 TO 3 DEPENDING ON N PIC X.\n")
	if !HasODO(nested) {
		t.Error("a nested OCCURS DEPENDING ON must be detected")
	}
}

// SIGN [IS] {LEADING|TRAILING} [SEPARATE [CHARACTER]] changes both the sign
// position and the field width.
func TestSignClause(t *testing.T) {
	cases := []struct {
		decl                  string
		wantLen               int
		leading, separateSign bool
	}{
		{"PIC S9(5)", 5, false, false},
		{"PIC S9(5) SIGN IS TRAILING", 5, false, false},
		{"PIC S9(5) SIGN IS LEADING", 5, true, false},
		{"PIC S9(5) SIGN IS TRAILING SEPARATE CHARACTER", 6, false, true},
		{"PIC S9(5) SIGN LEADING SEPARATE", 6, true, true},
	}
	for _, c := range cases {
		root := layoutOf(t, "01 R.\n 05 F "+c.decl+".\n")
		f := find(root, "F")
		if f.ElemLen != c.wantLen || f.SignLeading != c.leading || f.SignSeparate != c.separateSign {
			t.Errorf("%s: len=%d leading=%v separate=%v; want %d/%v/%v",
				c.decl, f.ElemLen, f.SignLeading, f.SignSeparate, c.wantLen, c.leading, c.separateSign)
		}
	}
}

// A synchronized item inside a table must stay aligned in every occurrence, so
// each occurrence is padded up to the group's alignment.
func TestSyncInsideOccursPadsEachOccurrence(t *testing.T) {
	root := layoutOf(t, "01 R.\n 05 T OCCURS 3.\n   10 A PIC X.\n   10 B PIC S9(9) COMP SYNC.\n")
	tbl := find(root, "T")
	// A(1) + 3 slack + B(4) = 8, already a multiple of 4.
	if tbl.ElemLen != 8 || tbl.Span != 24 {
		t.Errorf("occurrence=%d span=%d, want 8/24", tbl.ElemLen, tbl.Span)
	}
	// With a trailing byte the occurrence must round up from 9 to 12.
	root = layoutOf(t, "01 R.\n 05 T OCCURS 3.\n   10 A PIC X.\n   10 B PIC S9(9) COMP SYNC.\n   10 C PIC X.\n")
	tbl = find(root, "T")
	if tbl.ElemLen != 12 || tbl.Span != 36 {
		t.Errorf("occurrence=%d span=%d, want 12/36 (inter-occurrence slack)", tbl.ElemLen, tbl.Span)
	}
	// Without SYNC anywhere the layout is unpadded.
	root = layoutOf(t, "01 R.\n 05 T OCCURS 3.\n   10 A PIC X.\n   10 B PIC S9(9) COMP.\n   10 C PIC X.\n")
	if tbl = find(root, "T"); tbl.ElemLen != 6 {
		t.Errorf("unsynchronized occurrence=%d, want 6", tbl.ElemLen)
	}
}
