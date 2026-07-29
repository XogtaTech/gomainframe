package canon

import (
	"reflect"
	"strings"
	"testing"

	"github.com/XogtaTech/gomainframe/copybook"
	"github.com/XogtaTech/gomainframe/encoding"
)

// A synthetic mixed SBCS/DBCS page, registered here so the canon package can
// exercise the PIC N / PIC G and SI/SO branches without a generated CCSID table.
func init() {
	encoding.RegisterDBCS("cp037", encoding.DBCSTable{
		0x4040: '\u3000', 0x448A: '漢', 0x457C: '字',
	}, "cpcanon")
}

func TestMixedCodePageWiring(t *testing.T) {
	cpy := "01 R.\n 05 A PIC N(2).\n 05 B PIC X(6).\n"
	opt := Default()
	opt.CodePage = "cpcanon"
	rec := []byte{
		0x44, 0x8A, 0x45, 0x7C, // 漢字, pure double-byte
		0xC1, 0x0E, 0x44, 0x8A, 0x0F, 0xC2, // "A" <SO> 漢 <SI> "B"
	}
	row := decodeOne(t, cpy, rec, opt)
	if row["a"] != "漢字" {
		t.Errorf("PIC N through the mixed page: got %v, want 漢字", row["a"])
	}
	if row["b"] != "A漢B" {
		t.Errorf("PIC X through the mixed page: got %v, want A漢B", row["b"])
	}
}

// SIGN SEPARATE has to route to the separate-sign decoder on the fixed path.
func TestSignSeparateDecode(t *testing.T) {
	cpy := "01 R.\n 05 A PIC S9(3) SIGN IS LEADING SEPARATE.\n" +
		" 05 B PIC S9(3) SIGN IS TRAILING SEPARATE.\n"
	rec := []byte{
		0x60, 0xF1, 0xF2, 0xF3, // -123
		0xF4, 0xF5, 0xF6, 0x4E, // +456
	}
	row := decodeOne(t, cpy, rec, Default())
	if row["a"] != int64(-123) || row["b"] != int64(456) {
		t.Errorf("a=%v b=%v, want -123 / 456", row["a"], row["b"])
	}
}

// A segment field whose bytes fall outside a short record, or that decodes to
// nothing usable, must yield an empty id rather than failing the record.
func TestReadSegIDOutOfRange(t *testing.T) {
	cpy := "01 R.\n 05 A PIC X(2).\n 05 SEG PIC 9(2).\n"
	opt := Default()
	opt.SegmentField = "SEG"
	opt.SegmentIdLevel0 = "1"
	opt.RecordLength = 2 // the segment field is past the end
	opt.OnShort = "null"
	if _, err := DecodeFile(cpy, text("AB", 2), opt); err != nil {
		t.Errorf("an out-of-range segment field must not fail the decode: %v", err)
	}

	// A COMP-1 segment field has no integer or text form.
	cpy = "01 R.\n 05 SEG COMP-1.\n 05 A PIC X(2).\n"
	opt = Default()
	opt.SegmentField = "SEG"
	opt.SegmentIdLevel0 = "1"
	opt.RecordLength = 6
	if _, err := DecodeFile(cpy, append([]byte{0, 0, 0, 0}, text("AB", 2)...), opt); err != nil {
		t.Errorf("an unusable segment field must not fail the decode: %v", err)
	}
}

// ---- OCCURS DEPENDING ON: the remaining branches ----------------------------

// A REDEFINES at the top level of an ODO record shares its base's offset and
// does not advance the cursor.
func TestODOTopLevelRedefines(t *testing.T) {
	cpy := "01 R.\n" +
		" 05 CNT PIC 9(1).\n" +
		" 05 A PIC X(4).\n" +
		" 05 B REDEFINES A PIC X(6).\n" + // larger than what it redefines
		" 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.RecordLength = 11
	rec := append(zoned(2, 1), text("WXYZ12", 6)...)
	rec = append(rec, text("AABB", 4)...)
	row := decodeOne(t, cpy, rec, opt)
	if row["a"] != "WXYZ" {
		t.Errorf("a = %v, want WXYZ", row["a"])
	}
	if row["b"] != "WXYZ12" {
		t.Errorf("b = %v, want WXYZ12 (the larger redefine)", row["b"])
	}
	// The larger redefine must push the following field along.
	if got, want := row["t"], []any{"AA", "BB"}; !reflect.DeepEqual(got, want) {
		t.Errorf("t = %v, want %v", got, want)
	}
}

// Segment selection applies to top-level redefines on the ODO path too.
func TestODOSegmentRedefineSelection(t *testing.T) {
	cpy := "01 R.\n" +
		" 05 SEG PIC X.\n" +
		" 05 CNT PIC 9(1).\n" +
		" 05 A PIC X(4).\n" +
		" 05 B REDEFINES A PIC 9(4).\n" +
		" 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.SegmentField = "SEG"
	opt.RedefineSegmentIdMap = map[string]string{"A": "1", "B": "2"}
	opt.RecordLength = 10 // SEG + CNT + the 4-byte redefine group + 2 entries
	rec := append(text("1", 1), zoned(2, 1)...)
	rec = append(rec, text("WXYZ", 4)...)
	rec = append(rec, text("AABB", 4)...)
	row := decodeOne(t, cpy, rec, opt)
	if row["a"] != "WXYZ" {
		t.Errorf("the live view: a = %v", row["a"])
	}
	if row["b"] != nil {
		t.Errorf("the inactive view must be nil, got %v", row["b"])
	}
	if got, want := row["t"], []any{"AA", "BB"}; !reflect.DeepEqual(got, want) {
		t.Errorf("t = %v, want %v", got, want)
	}
}

// A dropped FILLER on the ODO path still occupies its bytes.
func TestODODroppedRedefineFiller(t *testing.T) {
	cpy := "01 R.\n" +
		" 05 SEG PIC X.\n" +
		" 05 CNT PIC 9(1).\n" +
		" 05 FILLER PIC X(4).\n" +
		" 05 B REDEFINES FILLER PIC 9(4).\n" +
		" 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.DropValueFillers = true
	opt.SegmentField = "SEG"
	opt.RedefineSegmentIdMap = map[string]string{"FILLER_1": "1", "B": "2"}
	opt.RecordLength = 10
	rec := append(text("9", 1), zoned(2, 1)...)
	rec = append(rec, text("WXYZ", 4)...)
	rec = append(rec, text("AABB", 4)...)
	row := decodeOne(t, cpy, rec, opt)
	if got, want := row["t"], []any{"AA", "BB"}; !reflect.DeepEqual(got, want) {
		t.Errorf("t = %v, want %v — the dropped filler must still occupy its bytes", row["t"], want)
	}
}

// An ODO counter can be any integer usage.
func TestODOCounterUsages(t *testing.T) {
	cases := []struct {
		name  string
		decl  string
		bytes []byte
	}{
		{"binary", "PIC S9(4) COMP", []byte{0x00, 0x02}},
		{"packed", "PIC 9(3) COMP-3", []byte{0x00, 0x2F}},
		{"unsigned packed", "PIC 9(4) COMP-3U", []byte{0x00, 0x02}},
		{"sign separate", "PIC 9(1) SIGN IS LEADING SEPARATE", []byte{0x4E, 0xF2}},
	}
	for _, c := range cases {
		cpy := "01 R.\n 05 CNT " + c.decl + ".\n 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
		opt := Default()
		opt.RecordLength = len(c.bytes) + 6
		rec := append(append([]byte{}, c.bytes...), text("AABBCC", 6)...)
		rows, err := DecodeFile(cpy, rec, opt)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got, want := rows[0]["t"], []any{"AA", "BB"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: t = %v, want %v", c.name, got, want)
		}
	}
}

// A counter field that carries no usable integer leaves the ODO unresolved.
func TestODOCounterWithoutInteger(t *testing.T) {
	cpy := "01 R.\n 05 CNT COMP-1.\n 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.RecordLength = 10
	rec := append([]byte{0x00, 0x00, 0x00, 0x00}, text("AABBCC", 6)...)
	if _, err := DecodeFile(cpy, rec, opt); err == nil ||
		!strings.Contains(err.Error(), "not decoded yet") {
		t.Errorf("a COMP-1 counter cannot resolve an ODO: got %v", err)
	}
}

// A counter too wide for int64 is not a usable count either.
func TestODOCounterTooWide(t *testing.T) {
	cpy := "01 R.\n 05 CNT PIC 9(25).\n 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.RecordLength = 31
	cnt := make([]byte, 25)
	for i := range cnt {
		cnt[i] = 0xF9
	}
	if _, err := DecodeFile(cpy, append(cnt, text("AABBCC", 6)...), opt); err == nil {
		t.Error("a counter beyond int64 must not resolve an ODO")
	}
}

// Errors from inside an ODO array and from a nested group both surface.
func TestODONestedErrorsSurface(t *testing.T) {
	// A bad byte inside an array element.
	cpy := "01 R.\n 05 CNT PIC 9(1).\n 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC 9(2).\n"
	opt := Default()
	opt.RecordLength = 5
	rec := append(zoned(2, 1), []byte{0xF1, 0xF2, 0x4B, 0x4B}...)
	if _, err := DecodeFile(cpy, rec, opt); err == nil {
		t.Error("a bad byte inside an ODO array must surface")
	}
	// A bad byte inside a group that follows the array.
	cpy = "01 R.\n 05 CNT PIC 9(1).\n 05 T OCCURS 1 TO 2 DEPENDING ON CNT PIC X.\n" +
		" 05 G.\n   10 N PIC 9(2).\n"
	opt = Default()
	opt.RecordLength = 5
	rec = append(zoned(2, 1), []byte{0xC1, 0xC2, 0x4B, 0x4B}...)
	if _, err := DecodeFile(cpy, rec, opt); err == nil {
		t.Error("a bad byte inside a group on the ODO path must surface")
	}
}

// ---- misc -------------------------------------------------------------------

func TestCopybookAndFramingErrorsSurface(t *testing.T) {
	// A copybook that does not parse.
	if _, err := DecodeFile("nonsense", nil, Default()); err == nil {
		t.Error("an unparseable copybook must be an error")
	}
	// A record_length_field naming nothing.
	opt := Default()
	opt.RecordLengthField = "NOPE"
	if _, err := DecodeFile("01 R.\n 05 A PIC X(2).\n", text("AB", 2), opt); err == nil {
		t.Error("an unknown record_length_field must be an error")
	}
}

func TestSyncInsideRedefines(t *testing.T) {
	// The alignment of a redefining group has to propagate to its parent.
	root, err := copybook.Parse("01 R.\n 05 A PIC X(8).\n 05 B REDEFINES A.\n   10 N PIC S9(9) COMP SYNC.\n 05 C PIC X.\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := copybook.Layout(root); err != nil {
		t.Fatal(err)
	}
	if root.RecordLength() < 9 {
		t.Errorf("record length %d, want at least 9", root.RecordLength())
	}
}
