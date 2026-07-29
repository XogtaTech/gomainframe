package decode

import "testing"

func TestDecodeExplicitPointSigns(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"leading EBCDIC plus", []byte{0x4E, 0xF3, 0xF0, 0xF5}, "305"},
		{"trailing EBCDIC plus", []byte{0xF3, 0xF0, 0xF5, 0x4E}, "305"},
		{"ascii plus", []byte{'+', '3', '0', '5'}, "305"},
		{"sign only", []byte{0x60}, "0"},
		{"point only", []byte{0x4B}, "0"},
		{"leading point", []byte{0x4B, 0xF0, 0xF9}, "0.09"},
		{"negative zero collapses", []byte{0xF0, 0x4B, 0xF0, 0x60}, "0.0"},
	}
	for _, c := range cases {
		got, err := DecodeExplicitPoint(c.raw, 0)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// When the stored text is shorter than the scale, the implied point needs
// leading zeros.
func TestInsertPointPadsShortValues(t *testing.T) {
	cases := map[string]string{"9": "0.09", "99": "0.99", "999": "9.99"}
	for in, want := range cases {
		raw := make([]byte, len(in))
		for i := range in {
			raw[i] = 0xF0 | (in[i] - '0')
		}
		got, err := DecodeExplicitPoint(raw, 2)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%q scale 2: got %q, want %q", in, got, want)
		}
	}
}

func TestDecFloatNegativeInfinity(t *testing.T) {
	// sign 1, combination 11110 -> -Infinity.
	if got, _ := DecodeDecFloat([]byte{0xF8, 0, 0, 0, 0, 0, 0, 0}); got != "-Infinity" {
		t.Errorf("got %q, want -Infinity", got)
	}
	if got, _ := DecodeDecFloat([]byte{0x78, 0, 0, 0, 0, 0, 0, 0}); got != "Infinity" {
		t.Errorf("got %q, want Infinity", got)
	}
}

// bitsAt must clamp rather than index outside the slice.
func TestBitsAtOutOfRange(t *testing.T) {
	raw := []byte{0xFF, 0xFF}
	if got := bitsAt(raw, 8, 16); got != 0x00FF {
		t.Errorf("straddling the end: got %#x, want 0xff", got)
	}
	if got := bitsAt(raw, 64, 8); got != 0 {
		t.Errorf("entirely past the end: got %#x, want 0", got)
	}
}
