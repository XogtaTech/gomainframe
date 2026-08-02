package lenfield

import (
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/encoding"
)

func build(t *testing.T, cpy, field string, lmap map[string]int) (int, func([]byte) (int, error)) {
	t.Helper()
	root, err := copybook.Parse(cpy)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := copybook.Layout(root); err != nil {
		t.Fatalf("layout: %v", err)
	}
	dec, err := encoding.NewDecoder("cp037", true)
	if err != nil {
		t.Fatal(err)
	}
	prefix, resolver, err := Build(root, field, lmap, dec)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return prefix, resolver
}

// zoned digits in cp037: '0'..'9' are 0xF0..0xF9.
func zoned(s string) []byte {
	b := make([]byte, len(s))
	for i := range s {
		b[i] = 0xF0 | (s[i] - '0')
	}
	return b
}

func TestLengthFromNumericField(t *testing.T) {
	cpy := "01 R.\n 05 TYPE PIC X(2).\n 05 LEN PIC 9(3).\n 05 BODY PIC X(50).\n"
	prefix, resolve := build(t, cpy, "LEN", nil)
	if prefix != 5 {
		t.Errorf("prefix = %d, want 5 (2-byte TYPE + 3-byte LEN)", prefix)
	}
	hdr := append([]byte{0xC1, 0xC2}, zoned("042")...)
	got, err := resolve(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if got != 42 {
		t.Errorf("resolved length = %d, want 42", got)
	}
	if _, err := resolve(hdr[:3]); err == nil {
		t.Error("a header shorter than the field must be rejected")
	}
}

func TestLengthFromMap(t *testing.T) {
	cpy := "01 R.\n 05 KIND PIC X(2).\n 05 BODY PIC X(50).\n"
	lmap := map[string]int{"AB": 20, "CD": 30}
	prefix, resolve := build(t, cpy, "KIND", lmap)
	if prefix != 2 {
		t.Errorf("prefix = %d, want 2", prefix)
	}
	if got, err := resolve([]byte{0xC1, 0xC2}); err != nil || got != 20 {
		t.Errorf("AB -> %d, %v; want 20", got, err)
	}
	if got, err := resolve([]byte{0xC3, 0xC4}); err != nil || got != 30 {
		t.Errorf("CD -> %d, %v; want 30", got, err)
	}
	if _, err := resolve([]byte{0xC5, 0xC6}); err == nil {
		t.Error("a value with no record_length_map entry must be rejected")
	}
}

// An alphanumeric field has no integer value; decoding it as zoned digits would
// produce a plausible-looking but meaningless record length.
func TestAlphanumericLengthFieldRejected(t *testing.T) {
	cpy := "01 R.\n 05 TAG PIC X(3).\n 05 BODY PIC X(50).\n"
	_, resolve := build(t, cpy, "TAG", nil)
	if got, err := resolve([]byte{0xC1, 0xC2, 0xC3}); err == nil {
		t.Errorf("expected an error, got length %d from EBCDIC text", got)
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	cpy := "01 R.\n 05 A PIC X(2).\n"
	root, _ := copybook.Parse(cpy)
	_ = copybook.Layout(root)
	dec, _ := encoding.NewDecoder("cp037", true)
	if _, _, err := Build(root, "NOPE", nil, dec); err == nil {
		t.Error("an unknown record_length_field must be rejected")
	}
}

func TestPackedAndBinaryLengthFields(t *testing.T) {
	// COMP-3: 0x04 0x2C = +42.
	cpy := "01 R.\n 05 LEN PIC S9(3) COMP-3.\n 05 BODY PIC X(50).\n"
	prefix, resolve := build(t, cpy, "LEN", nil)
	if prefix != 2 {
		t.Errorf("packed prefix = %d, want 2", prefix)
	}
	if got, err := resolve([]byte{0x04, 0x2C}); err != nil || got != 42 {
		t.Errorf("packed -> %d, %v; want 42", got, err)
	}

	// COMP: 2-byte big-endian.
	cpy = "01 R.\n 05 LEN PIC S9(4) COMP.\n 05 BODY PIC X(50).\n"
	_, resolve = build(t, cpy, "LEN", nil)
	if got, err := resolve([]byte{0x00, 0x2A}); err != nil || got != 42 {
		t.Errorf("binary -> %d, %v; want 42", got, err)
	}

	// COMP-3U: no sign nibble, so 0x04 0x20 is 0420 across four digit nibbles.
	cpy = "01 R.\n 05 LEN PIC 9(4) COMP-3U.\n 05 BODY PIC X(50).\n"
	_, resolve = build(t, cpy, "LEN", nil)
	if got, err := resolve([]byte{0x00, 0x42}); err != nil || got != 42 {
		t.Errorf("COMP-3U -> %d, %v; want 42", got, err)
	}
}
