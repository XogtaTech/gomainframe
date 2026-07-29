package decode

import "testing"

// DecodeExplicitPoint has to handle both shapes an explicit decimal-point field
// takes in real extracts. Both byte patterns below are taken verbatim from
// third-party EBCDIC test corpora.
func TestDecodeExplicitPoint(t *testing.T) {
	cases := []struct {
		name  string
		raw   []byte
		scale int
		want  string
	}{
		{
			// Cobrix INTEGR.TYPES, "PIC S9(3).99": right-justified and fully
			// populated, sign overpunched onto the final digit (0xD3 = 'L' = -3).
			"overpunched trailing sign",
			[]byte{0xF3, 0xF0, 0xF5, 0x4B, 0xF0, 0xD3}, 2, "-305.03",
		},
		{
			// Cobrix display-num sample, "PIC 9(8).9(2)": left-justified text
			// padded with EBCDIC blanks.
			"left-justified with blank padding",
			append([]byte{0xF7, 0xF8, 0xF9, 0x4B, 0xF0, 0xF9}, 0x40, 0x40, 0x40, 0x40, 0x40), 2, "789.09",
		},
		{
			"positive overpunch",
			[]byte{0xF3, 0xF0, 0xF5, 0x4B, 0xF0, 0xC3}, 2, "305.03",
		},
		{
			// No stored point: the scale supplies the position.
			"implied point via scale",
			[]byte{0xF3, 0xF0, 0xF5, 0xF0, 0xF3}, 2, "305.03",
		},
		{
			"leading separate minus",
			[]byte{0x60, 0xF3, 0xF0, 0xF5, 0x4B, 0xF0, 0xF3}, 2, "-305.03",
		},
		{
			"trailing separate minus",
			[]byte{0xF3, 0xF0, 0xF5, 0x4B, 0xF0, 0xF3, 0x60}, 2, "-305.03",
		},
		{"all blanks", []byte{0x40, 0x40, 0x40}, 2, "0"},
		{"empty", nil, 2, "0"},
		{
			// ASCII extract: point 0x2E, blanks 0x20.
			"ascii point and padding",
			[]byte{'7', '8', '9', '.', '0', '9', ' ', ' '}, 2, "789.09",
		},
		{
			// A stored zero keeps its scale rather than collapsing.
			"zero", []byte{0xF0, 0xF0, 0x4B, 0xF0, 0xF0}, 2, "00.00",
		},
	}
	for _, c := range cases {
		got, err := DecodeExplicitPoint(c.raw, c.scale)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDecodeExplicitPointRejectsGarbage(t *testing.T) {
	// Two decimal points cannot be a number.
	if _, err := DecodeExplicitPoint([]byte{0xF1, 0x4B, 0xF2, 0x4B, 0xF3}, 2); err == nil {
		t.Error("two decimal points must be rejected")
	}
	// A byte whose low nibble is not a digit is not zoned data.
	if _, err := DecodeExplicitPoint([]byte{0xF1, 0x7F, 0xF2}, 0); err == nil {
		t.Error("a non-digit nibble must be rejected")
	}
}
