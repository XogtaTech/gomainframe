package canon

import (
	"strings"
	"testing"

	"github.com/XogtaTech/gomainframe/encoding"
)

func init() {
	// A mixed page whose SBCS half does not resolve, so BuildDecoders fails.
	encoding.RegisterDBCS("cp-nonexistent", encoding.DBCSTable{0x4040: '\u3000'}, "cpcanonbroken")
}

func TestMixedCodePageBuildFailure(t *testing.T) {
	opt := Default()
	opt.CodePage = "cpcanonbroken"
	if _, err := DecodeFile("01 R.\n 05 A PIC X(2).\n", text("AB", 2), opt); err == nil {
		t.Error("a mixed page with an unresolvable SBCS half must be an error")
	}
}

// A single-layout copybook that parses but cannot be laid out.
func TestSingleLayoutLayoutFailure(t *testing.T) {
	if _, err := DecodeFile("01 R.\n 05 BAD USAGE DISPLAY.\n", nil, Default()); err == nil {
		t.Error("an elementary item with no PICTURE must fail")
	}
}

// Errors from inside an OCCURS array and from a group child both surface on the
// fixed-layout path.
func TestFixedPathNestedErrors(t *testing.T) {
	// A bad byte inside an OCCURS array.
	cpy := "01 R.\n 05 T OCCURS 2 PIC 9(2).\n"
	opt := Default()
	opt.RecordLength = 4
	if _, err := DecodeFile(cpy, []byte{0xF1, 0xF2, 0x4B, 0x4B}, opt); err == nil {
		t.Error("a bad byte inside an OCCURS array must surface")
	}
	// A bad byte inside a group.
	cpy = "01 R.\n 05 G.\n   10 N PIC 9(2).\n"
	opt = Default()
	opt.RecordLength = 2
	if _, err := DecodeFile(cpy, []byte{0x4B, 0x4B}, opt); err == nil {
		t.Error("a bad byte inside a group must surface")
	}
}

// A FILLER dropped inside a group is skipped by the group decoder itself.
func TestDroppedFillerInsideGroup(t *testing.T) {
	cpy := "01 R.\n 05 G.\n   10 A PIC X(2).\n   10 FILLER PIC X(2).\n   10 B PIC X(2).\n"
	opt := Default()
	opt.DropValueFillers = true
	row := decodeOne(t, cpy, text("AABBCC", 6), opt)
	g, ok := row["g"].(map[string]any)
	if !ok {
		t.Fatalf("group not decoded: %#v", row["g"])
	}
	if _, present := g["filler_1"]; present {
		t.Error("a dropped FILLER inside a group must not appear")
	}
	if g["a"] != "AA" || g["b"] != "CC" {
		t.Errorf("a=%v b=%v, want AA / CC", g["a"], g["b"])
	}
}

// Inside an ODO record, a group whose redefine runs past its sequential end
// must report the longer extent so the following field lands correctly.
func TestODOGroupRedefineExtendsGroup(t *testing.T) {
	cpy := "01 R.\n" +
		" 05 CNT PIC 9(1).\n" +
		" 05 G.\n" +
		"   10 A PIC X(2).\n" +
		"   10 B REDEFINES A PIC X(5).\n" +
		" 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.RecordLength = 10
	rec := append(zoned(2, 1), text("WXYZ1", 5)...)
	rec = append(rec, text("AABB", 4)...)
	row := decodeOne(t, cpy, rec, opt)
	g := row["g"].(map[string]any)
	if g["a"] != "WX" || g["b"] != "WXYZ1" {
		t.Errorf("a=%v b=%v", g["a"], g["b"])
	}
	if got := row["t"].([]any); len(got) != 2 || got[0] != "AA" || got[1] != "BB" {
		t.Errorf("t = %v — the group's extent must cover the larger redefine", row["t"])
	}
}

// A COMP-1 counter with a numeric PICTURE carries no integer, so it cannot
// resolve an ODO. The field itself is then rejected as a non-numeric usage.
func TestODOCounterFloatUsage(t *testing.T) {
	cpy := "01 R.\n 05 CNT PIC 9(4) COMP-1.\n 05 T OCCURS 1 TO 3 DEPENDING ON CNT PIC X(2).\n"
	opt := Default()
	opt.RecordLength = 10
	rec := append([]byte{0x00, 0x00, 0x00, 0x00}, text("AABBCC", 6)...)
	_, err := DecodeFile(cpy, rec, opt)
	if err == nil {
		t.Fatal("a COMP-1 counter must not silently resolve an ODO")
	}
	if !strings.Contains(err.Error(), "CNT") {
		t.Errorf("the error should name the counter field; got %v", err)
	}
}
