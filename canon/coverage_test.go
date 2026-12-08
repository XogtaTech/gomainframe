package canon

import (
	"reflect"
	"strings"
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/encoding"
)

// ---- decodeScalar: the usage and category branches -------------------------

func TestFloatUsages(t *testing.T) {
	cpy := "01 R.\n 05 F1 COMP-1.\n 05 F2 COMP-2.\n"
	// IEEE-754: 1.0 as float32, then 2.0 as float64.
	rec := []byte{
		0x3F, 0x80, 0x00, 0x00,
		0x40, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	row := decodeOne(t, cpy, rec, Default())
	if row["f1"] != float64(1) || row["f2"] != float64(2) {
		t.Errorf("IEEE floats: f1=%v f2=%v", row["f1"], row["f2"])
	}

	// The same fields read as IBM hexadecimal floating point.
	opt := Default()
	opt.FloatIBM = true
	rec = []byte{
		0x41, 0x10, 0x00, 0x00,
		0x41, 0x20, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	row = decodeOne(t, cpy, rec, opt)
	if row["f1"] != float64(1) || row["f2"] != float64(2) {
		t.Errorf("HFP floats: f1=%v f2=%v", row["f1"], row["f2"])
	}
}

func TestFloatWidthErrorSurfaces(t *testing.T) {
	// A COMP-1 that the DB2 path sized to something other than 4 or 8 bytes.
	root := &copybook.Node{Name: "R", Occurs: 1, Children: []*copybook.Node{
		{Name: "F", Occurs: 1, Usage: copybook.Comp1, ElemLen: 3, Span: 3},
	}}
	dec, _ := encoding.NewDecoder("cp037", true)
	for _, ibm := range []bool{false, true} {
		opt := Default()
		opt.FloatIBM = ibm
		if _, err := DecodeOneRecord(root, []byte{0, 0, 0}, dec, opt); err == nil {
			t.Errorf("float_ibm=%v: an unsupported float width must be an error", ibm)
		}
	}
}

func TestWideIntegerBecomesString(t *testing.T) {
	// 25 digits does not fit in an int64, so it is emitted exactly, as a string.
	cpy := "01 R.\n 05 A PIC 9(25).\n"
	row := decodeOne(t, cpy, zoned(0, 25), Default())
	if row["a"] != int64(0) {
		t.Errorf("zero: got %v (%T)", row["a"], row["a"])
	}
	big := make([]byte, 25)
	for i := range big {
		big[i] = 0xF9
	}
	row = decodeOne(t, cpy, big, Default())
	want := strings.Repeat("9", 25)
	if row["a"] != want {
		t.Errorf("wide integer: got %v (%T), want the exact string %s", row["a"], row["a"], want)
	}
}

func TestNonNumericUsageIsRejected(t *testing.T) {
	root := &copybook.Node{Name: "R", Occurs: 1, Children: []*copybook.Node{
		{
			Name: "F", Occurs: 1, Usage: copybook.Usage(99), ElemLen: 2, Span: 2,
			Pic: &copybook.PicInfo{Category: copybook.CatNumeric, Digits: 2},
		},
	}}
	dec, _ := encoding.NewDecoder("cp037", true)
	if _, err := DecodeOneRecord(root, []byte{0xF1, 0xF2}, dec, Default()); err == nil {
		t.Error("a numeric field with an unknown usage must be an error")
	}
}

// PIC N/G without a mixed code page must preserve the bytes as hex rather than
// guess at a single-byte reading.
func TestDBCSFieldWithoutMixedPage(t *testing.T) {
	cpy := "01 R.\n 05 A PIC N(2).\n"
	row := decodeOne(t, cpy, []byte{0x44, 0x8A, 0x45, 0x7C}, Default())
	if row["a"] != "448a457c" {
		t.Errorf("got %v, want the raw hex", row["a"])
	}
}

// With a mixed page, PIC N decodes as double-byte and PIC X through the mixed
// SI/SO decoder.
func TestDBCSFieldWithMixedPage(t *testing.T) {
	cpy := "01 R.\n 05 A PIC N(2).\n 05 B PIC X(6).\n"
	opt := Default()
	opt.CodePage = "cptest" // registered by the encoding package's tests
	rec := []byte{
		0x44, 0x8A, 0x45, 0x7C,
		0xC1, 0x0E, 0x44, 0x8A, 0x0F, 0xC2,
	}
	rows, err := DecodeFile(cpy, rec, opt)
	if err != nil {
		t.Skipf("the synthetic mixed page is not registered in this binary: %v", err)
	}
	if rows[0]["a"] != "漢字" {
		t.Errorf("PIC N: got %v, want 漢字", rows[0]["a"])
	}
	if rows[0]["b"] != "A漢B" {
		t.Errorf("PIC X through the mixed decoder: got %v, want A漢B", rows[0]["b"])
	}
}

// An edited PICTURE with an implied decimal point (V) carries its scale in the
// PICTURE, not in the stored text.
func TestEditedPictureImpliedScale(t *testing.T) {
	cpy := "01 R.\n 05 A PIC +9(6)V99.\n"
	// "-30503932" -> -305039.32
	rec := []byte{0x60, 0xF3, 0xF0, 0xF5, 0xF0, 0xF3, 0xF9, 0xF3, 0xF2}
	row := decodeOne(t, cpy, rec, Default())
	if row["a"] != "-305039.32" {
		t.Errorf("got %v, want -305039.32", row["a"])
	}

	// A value shorter than the scale needs leading zeros.
	cpy = "01 R.\n 05 A PIC +9V99.\n"
	row = decodeOne(t, cpy, []byte{0x4E, 0xF0, 0xF0, 0xF7}, Default())
	if row["a"] != "0.07" {
		t.Errorf("got %v, want 0.07", row["a"])
	}
}

func TestApplyImpliedScale(t *testing.T) {
	cases := []struct {
		in    string
		scale int
		want  string
	}{
		{"30503932", 2, "305039.32"},
		{"7", 2, "0.07"},
		{"-7", 2, "-0.07"},
		{"-30503932", 2, "-305039.32"},
		{"123", 3, "0.123"},
	}
	for _, c := range cases {
		if got := applyImpliedScale(c.in, c.scale); got != c.want {
			t.Errorf("applyImpliedScale(%q, %d) = %q, want %q", c.in, c.scale, got, c.want)
		}
	}
}

// A DB2 VARCHAR whose 2-byte length prefix overruns the cell falls back to the
// remaining bytes rather than slicing out of range.
func TestVarcharLengthPrefix(t *testing.T) {
	root := &copybook.Node{Name: "R", Occurs: 1, Children: []*copybook.Node{
		{
			Name: "V", Occurs: 1, Usage: copybook.Display, ElemLen: 6, Span: 6, VarLen: 2,
			Pic: &copybook.PicInfo{Category: copybook.CatAlnum, Chars: 6},
		},
	}}
	dec, _ := encoding.NewDecoder("cp037", true)
	// Declared length 2 of the 4 available bytes.
	row, err := DecodeOneRecord(root, []byte{0x00, 0x02, 0xC1, 0xC2, 0xC3, 0xC4}, dec, Default())
	if err != nil {
		t.Fatal(err)
	}
	if row["v"] != "AB" {
		t.Errorf("got %v, want AB", row["v"])
	}
	// A prefix claiming more than the cell holds.
	row, err = DecodeOneRecord(root, []byte{0x00, 0xFF, 0xC1, 0xC2, 0xC3, 0xC4}, dec, Default())
	if err != nil {
		t.Fatal(err)
	}
	if row["v"] != "ABCD" {
		t.Errorf("over-long prefix: got %v, want ABCD", row["v"])
	}
}

// ---- DecodeOneRecord: the options it honours -------------------------------

func TestDecodeOneRecordSegmentAndDrop(t *testing.T) {
	cpy := "01 R.\n 05 SEG PIC X.\n 05 A PIC X(4).\n 05 B REDEFINES A PIC 9(4).\n 05 FILLER PIC X(2).\n"
	roots, err := copybook.ParseAll(cpy)
	if err != nil {
		t.Fatal(err)
	}
	root := roots[0]
	if err := copybook.Layout(root); err != nil {
		t.Fatal(err)
	}
	opt := Default()
	opt.DropValueFillers, opt.DropGroupFillers = true, true
	copybook.ResolveFillers(root, true, true)
	opt.SegmentField = "SEG"
	opt.RedefineSegmentIdMap = map[string]string{"A": "1", "B": "2"}

	dec, _ := encoding.NewDecoder("cp037", true)
	rec := append(text("1", 1), append(text("WXYZ", 4), text("--", 2)...)...)
	row, err := DecodeOneRecord(root, rec, dec, opt)
	if err != nil {
		t.Fatal(err)
	}
	if row["a"] != "WXYZ" {
		t.Errorf("the live redefine view: got %v, want WXYZ", row["a"])
	}
	if row["b"] != nil {
		t.Errorf("the inactive redefine view must be nil, got %v", row["b"])
	}
	if _, ok := row["filler"]; ok {
		t.Error("a dropped FILLER must not appear")
	}
}

func TestDecodeOneRecordErrorSurfaces(t *testing.T) {
	root := &copybook.Node{Name: "R", Occurs: 1, Children: []*copybook.Node{
		{
			Name: "A", Occurs: 1, Usage: copybook.Display, ElemLen: 2, Span: 2,
			Pic: &copybook.PicInfo{Category: copybook.CatNumeric, Digits: 2},
		},
	}}
	dec, _ := encoding.NewDecoder("cp037", true)
	if _, err := DecodeOneRecord(root, []byte{0x4B, 0x4B}, dec, Default()); err == nil {
		t.Error("an undecodable field must surface from DecodeOneRecord")
	}
}

// ---- bounds -----------------------------------------------------------------

func TestNegativeOffsetRejected(t *testing.T) {
	root := &copybook.Node{Name: "R", Occurs: 1, Children: []*copybook.Node{
		{
			Name: "A", Occurs: 1, Usage: copybook.Display, Offset: -4, ElemLen: 2, Span: 2,
			Pic: &copybook.PicInfo{Category: copybook.CatNumeric, Digits: 2},
		},
	}}
	dec, _ := encoding.NewDecoder("cp037", true)
	if _, err := DecodeOneRecord(root, []byte{0xF1, 0xF2}, dec, Default()); err == nil ||
		!strings.Contains(err.Error(), "negative offset") {
		t.Errorf("got %v", err)
	}
}

func TestOutOfBoundsNamesField(t *testing.T) {
	cpy := "01 R.\n 05 A PIC X(2).\n 05 LONG-TAIL PIC X(8).\n"
	opt := Default()
	opt.RecordLength = 4
	_, err := DecodeFile(cpy, text("ABCD", 4), opt)
	if err == nil || !strings.Contains(err.Error(), "LONG-TAIL") {
		t.Errorf("the out-of-bounds error must name the field; got %v", err)
	}
}

// ---- segment-field helpers ---------------------------------------------------

func TestReadSegIDEdgeCases(t *testing.T) {
	cpy := "01 R.\n 05 SEG PIC 9(2).\n 05 A PIC X(2).\n"
	opt := Default()
	opt.SegmentField = "SEG"
	opt.SegmentIdLevel0 = "1"
	opt.RecordLength = 4
	rows, err := DecodeFile(cpy, append(zoned(1, 2), text("XY", 2)...), opt)
	if err != nil {
		t.Fatal(err)
	}
	// A numeric segment field is keyed by its integer value.
	if rows[0]["seg_id0"] != int64(1) {
		t.Errorf("numeric segment id: %v", rows[0]["seg_id0"])
	}

	// A segment field that names nothing yields an empty id rather than failing.
	opt.SegmentField = "NOT-A-FIELD"
	if _, err := DecodeFile(cpy, append(zoned(1, 2), text("XY", 2)...), opt); err != nil {
		t.Errorf("an unknown segment field must not fail the decode: %v", err)
	}
	// So does an empty name.
	opt.SegmentField = ""
	opt.SegmentIdLevel0 = "1"
	if _, err := DecodeFile(cpy, append(zoned(1, 2), text("XY", 2)...), opt); err != nil {
		t.Errorf("an empty segment field must not fail the decode: %v", err)
	}
}

// ---- OCCURS DEPENDING ON --------------------------------------------------

func TestODOErrorPaths(t *testing.T) {
	// A counter that has not been decoded yet.
	cpy := "01 R.\n 05 T OCCURS 1 TO 4 DEPENDING ON LATER PIC X.\n 05 LATER PIC 9(2).\n"
	opt := Default()
	opt.RecordLength = 6
	if _, err := DecodeFile(cpy, text("ABCD12", 6), opt); err == nil ||
		!strings.Contains(err.Error(), "not decoded yet") {
		t.Errorf("forward counter reference: got %v", err)
	}

	// A negative counter.
	cpy = "01 R.\n 05 CNT PIC S9(2).\n 05 T OCCURS 1 TO 4 DEPENDING ON CNT PIC X.\n"
	opt = Default()
	opt.RecordLength = 6
	rec := append([]byte{0xF0, 0xD2}, text("ABCD", 4)...) // -02
	if _, err := DecodeFile(cpy, rec, opt); err == nil ||
		!strings.Contains(err.Error(), "negative ODO count") {
		t.Errorf("negative counter: got %v", err)
	}
}

func TestODORedefinesAndNonTerminals(t *testing.T) {
	cpy := "01 R.\n" +
		" 05 CNT PIC 9(1).\n" +
		" 05 G.\n" +
		"   10 A PIC X(4).\n" +
		"   10 B REDEFINES A PIC X(2).\n" +
		" 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.NonTerminals = []string{"G"}
	opt.RecordLength = 11
	rec := append(zoned(2, 1), text("WXYZ", 4)...)
	rec = append(rec, text("AABB", 4)...)
	rec = append(rec, text("CC", 2)...)
	row := decodeOne(t, cpy, rec, opt)

	g, ok := row["g"].(map[string]any)
	if !ok {
		t.Fatalf("group not decoded: %#v", row["g"])
	}
	if g["a"] != "WXYZ" || g["b"] != "WX" {
		t.Errorf("redefine inside a group: a=%v b=%v", g["a"], g["b"])
	}
	if row["g_raw"] != "WXYZ" {
		t.Errorf("non-terminal raw string: got %v, want WXYZ", row["g_raw"])
	}
	want := []any{"AA", "BB"}
	if !reflect.DeepEqual(row["t"], want) {
		t.Errorf("t = %v, want %v", row["t"], want)
	}
}

// ---- RecordSelector error paths --------------------------------------------

func TestRecordSelectorFieldErrors(t *testing.T) {
	// A field no layout declares.
	opt := Default()
	opt.RecordSelector = &RecordSelector{
		Field: "NOPE", Map: map[string]string{"01": "CLI-HEADER"},
	}
	// The selector field may now sit at any depth, so the error no longer says
	// "top-level" — it says the name is nowhere in any layout.
	if _, err := DecodeFile(multiRecCpy, multiRecData(), opt); err == nil ||
		!strings.Contains(err.Error(), "not a field of any layout") {
		t.Errorf("unknown field: got %v", err)
	}

	// The same name at different positions in different layouts.
	cpy := "01 A-REC.\n 03 KEY PIC 9(2).\n 03 X PIC X(2).\n" +
		"01 B-REC.\n 03 PAD PIC X(2).\n 03 KEY PIC 9(2).\n"
	opt.RecordSelector = &RecordSelector{
		Field: "KEY", Map: map[string]string{"01": "A-REC", "02": "B-REC"},
	}
	if _, err := DecodeFile(cpy, make([]byte, 4), opt); err == nil ||
		!strings.Contains(err.Error(), "different positions") {
		t.Errorf("conflicting positions: got %v", err)
	}

	// A discriminator that falls outside a short record.
	opt.RecordSelector = &RecordSelector{
		Offset: 40, Length: 2, Map: map[string]string{"01": "CLI-HEADER"},
	}
	if _, err := DecodeFile(multiRecCpy, multiRecData(), opt); err == nil ||
		!strings.Contains(err.Error(), "outside a") {
		t.Errorf("out-of-range discriminator: got %v", err)
	}
}

// A layout in the copybook that fails to lay out must surface, whichever path
// prepared it.
func TestLayoutFailureSurfaces(t *testing.T) {
	cpy := "01 A-REC.\n 03 X PIC X(2).\n01 B-REC.\n 03 BAD USAGE DISPLAY.\n"
	opt := Default()
	opt.RecordSelector = &RecordSelector{
		Offset: 0, Length: 2, Map: map[string]string{"01": "A-REC"},
	}
	if _, err := DecodeFile(cpy, make([]byte, 2), opt); err == nil {
		t.Error("a broken layout must surface even when another layout is selected")
	}
}

func TestNestChildrenOrphan(t *testing.T) {
	cpy := "01 R.\n 05 SEG PIC X.\n 05 V PIC 9(2).\n"
	opt := Default()
	opt.SegmentField = "SEG"
	opt.SegmentIdLevel0 = "1"
	opt.NestChildren = true
	opt.RecordLength = 3
	// A child record before any root has nothing to nest under.
	data := append(text("2", 1), zoned(11, 2)...)
	data = append(data, text("1", 1)...)
	data = append(data, zoned(22, 2)...)
	rows, err := DecodeFile(cpy, data, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2 (an orphan child plus the root)", len(rows))
	}
	if rows[0]["seg"] != "2" {
		t.Errorf("the orphan child should be emitted first, got %v", rows[0]["seg"])
	}
}

// An ODO counter in an ASCII file is read with the ASCII sign conventions: a
// SIGN SEPARATE '+' and an overpunched negative are both what they say.
func TestODOCounterASCII(t *testing.T) {
	opt := Default()
	opt.CodePage = "ascii"
	opt.RecordLength = 7
	cpy := "01 R.\n 05 CNT PIC S9(2) SIGN IS LEADING SEPARATE.\n 05 T OCCURS 1 TO 4 DEPENDING ON CNT PIC X.\n"
	row := decodeOne(t, cpy, []byte("+02ABCD"), opt)
	if want := []any{"A", "B"}; !reflect.DeepEqual(row["t"], want) {
		t.Errorf("ASCII separate counter: t = %v, want %v", row["t"], want)
	}
	opt.RecordLength = 6
	cpy = "01 R.\n 05 CNT PIC S9(2).\n 05 T OCCURS 1 TO 4 DEPENDING ON CNT PIC X.\n"
	if _, err := DecodeFile(cpy, []byte("0KABCD"), opt); err == nil ||
		!strings.Contains(err.Error(), "negative ODO count") {
		t.Errorf("ASCII 'K' (-2) counter: got %v", err)
	}
}
