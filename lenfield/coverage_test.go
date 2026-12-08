package lenfield

import (
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/encoding"
)

// record_length_map keyed on a numeric field uses the field's integer value.
func TestMapKeyedOnNumericField(t *testing.T) {
	cpy := "01 R.\n 05 KIND PIC 9(2).\n 05 BODY PIC X(50).\n"
	lmap := map[string]int{"1": 20, "2": 30}
	_, resolve := build(t, cpy, "KIND", lmap)
	if got, err := resolve(zonedDigits("01")); err != nil || got != 20 {
		t.Errorf("01 -> %d, %v; want 20", got, err)
	}
	if got, err := resolve(zonedDigits("02")); err != nil || got != 30 {
		t.Errorf("02 -> %d, %v; want 30", got, err)
	}
}

// A field whose bytes are not a valid number yields an empty key, which the map
// will not contain — an error, never a silently wrong length.
func TestUndecodableKeyIsRejected(t *testing.T) {
	cpy := "01 R.\n 05 KIND PIC 9(2).\n 05 BODY PIC X(50).\n"
	_, resolve := build(t, cpy, "KIND", map[string]int{"1": 20})
	if _, err := resolve([]byte{0x4B, 0x4B}); err == nil { // 0x4B is not a digit
		t.Error("an undecodable discriminator must be rejected")
	}
}

func TestSignSeparateLengthField(t *testing.T) {
	cpy := "01 R.\n 05 LEN PIC 9(3) SIGN IS LEADING SEPARATE.\n 05 BODY PIC X(50).\n"
	prefix, resolve := build(t, cpy, "LEN", nil)
	if prefix != 4 {
		t.Errorf("prefix %d, want 4", prefix)
	}
	if got, err := resolve([]byte{0x4E, 0xF0, 0xF4, 0xF2}); err != nil || got != 42 {
		t.Errorf("+042 -> %d, %v; want 42", got, err)
	}
}

// A usage that carries no integer (COMP-1) cannot supply a record length.
func TestNonIntegerUsageRejected(t *testing.T) {
	cpy := "01 R.\n 05 LEN PIC 9(4) COMP-1.\n 05 BODY PIC X(50).\n"
	_, resolve := build(t, cpy, "LEN", nil)
	if _, err := resolve([]byte{0x00, 0x00, 0x00, 0x00}); err == nil {
		t.Error("a COMP-1 field must not be used as a record length")
	}
}

// A value too wide for int64 is not a plausible record length either.
func TestOversizeValueRejected(t *testing.T) {
	cpy := "01 R.\n 05 LEN PIC 9(25).\n 05 BODY PIC X(50).\n"
	_, resolve := build(t, cpy, "LEN", nil)
	cell := make([]byte, 25)
	for i := range cell {
		cell[i] = 0xF9
	}
	if _, err := resolve(cell); err == nil {
		t.Error("a value beyond int64 must be rejected")
	}
}

func zonedDigits(s string) []byte {
	b := make([]byte, len(s))
	for i := range s {
		b[i] = 0xF0 | (s[i] - '0')
	}
	return b
}

var _ = copybook.Display
var _ = encoding.TrimRight

// In an ASCII-family file a length field is read with the ASCII sign bytes: a
// SIGN SEPARATE '+' (0x2B), and a map key from the ASCII overpunch table.
func TestASCIILengthFields(t *testing.T) {
	parse := func(cpy string) *copybook.Node {
		root, err := copybook.Parse(cpy)
		if err != nil {
			t.Fatal(err)
		}
		if err := copybook.Layout(root); err != nil {
			t.Fatal(err)
		}
		return root
	}
	dec, err := encoding.NewDecoder("ascii", true)
	if err != nil {
		t.Fatal(err)
	}
	root := parse("01 R.\n 05 LEN PIC 9(3) SIGN IS LEADING SEPARATE.\n 05 BODY PIC X(50).\n")
	_, resolve, err := Build(root, "LEN", nil, dec)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := resolve([]byte("+042")); err != nil || got != 42 {
		t.Errorf("ASCII +042 -> %d, %v; want 42", got, err)
	}
	root = parse("01 R.\n 05 KIND PIC S9(2).\n 05 BODY PIC X(50).\n")
	_, resolve, err = Build(root, "KIND", map[string]int{"-19": 20, "19": 30}, dec)
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]int{"1R": 20, "1y": 20, "1I": 30, "19": 30} {
		if got, err := resolve([]byte(in)); err != nil || got != want {
			t.Errorf("ASCII key %q -> %d, %v; want %d", in, got, err, want)
		}
	}
}
