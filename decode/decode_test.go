package decode

import "testing"

func b(vals ...byte) []byte { return vals }

func TestDecodeZoned(t *testing.T) {
	cases := []struct {
		name        string
		raw         []byte
		signed      bool
		signLeading bool
		want        int64
	}{
		{"unsigned 12345", b(0xF1, 0xF2, 0xF3, 0xF4, 0xF5), false, false, 12345},
		{"signed positive C", b(0xF1, 0xF2, 0xF3, 0xC4), true, false, 1234},
		{"signed negative D", b(0xF1, 0xF2, 0xF3, 0xF4, 0xD5), true, false, -12345},
		{"overpunch J -> -1", b(0xF0, 0xF0, 0xF0, 0xD1), true, false, -1},
		{"F zone treated positive", b(0xF9, 0xF9), true, false, 99},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := DecodeZoned(c.raw, c.signed, c.signLeading)
			if err != nil {
				t.Fatal(err)
			}
			if got.Int64() != c.want {
				t.Fatalf("got %d, want %d", got.Int64(), c.want)
			}
		})
	}
}

func TestDecodePacked(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want int64
	}{
		{"+12345", b(0x12, 0x34, 0x5C), 12345},
		{"-6789", b(0x06, 0x78, 0x9D), -6789},
		{"F sign positive", b(0x00, 0x12, 0x3F), 123},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := DecodePacked(c.raw, true)
			if err != nil {
				t.Fatal(err)
			}
			if got.Int64() != c.want {
				t.Fatalf("got %d, want %d", got.Int64(), c.want)
			}
		})
	}
}

func TestDecodeBinary(t *testing.T) {
	cases := []struct {
		name   string
		raw    []byte
		signed bool
		want   int64
	}{
		{"halfword -1", b(0xFF, 0xFF), true, -1},
		{"fullword 1000000", b(0x00, 0x0F, 0x42, 0x40), true, 1000000},
		{"unsigned 65535", b(0xFF, 0xFF), false, 65535},
		{"doubleword", b(0x00, 0x00, 0x00, 0x1C, 0xBE, 0x99, 0x1A, 0x14), true, 123456789012},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := DecodeBinary(c.raw, c.signed)
			if err != nil {
				t.Fatal(err)
			}
			if got.Int64() != c.want {
				t.Fatalf("got %d, want %d", got.Int64(), c.want)
			}
		})
	}
}

func TestDecodeFloat(t *testing.T) {
	// IEEE-754 big-endian 1.5 (single) = 0x3FC00000
	f, err := DecodeFloat(b(0x3F, 0xC0, 0x00, 0x00))
	if err != nil || f != 1.5 {
		t.Fatalf("single: got %v err %v", f, err)
	}
	// IEEE-754 big-endian 1.5 (double) = 0x3FF8000000000000
	d, err := DecodeFloat(b(0x3F, 0xF8, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00))
	if err != nil || d != 1.5 {
		t.Fatalf("double: got %v err %v", d, err)
	}
}

func TestDecodeBinaryLittleEndian(t *testing.T) {
	v, err := DecodeBinaryEndian(b(0x02, 0x01), true, false) // LE 0x0102
	if err != nil || v.Int64() != 258 {
		t.Fatalf("LE 258: got %v err %v", v, err)
	}
	v, _ = DecodeBinaryEndian(b(0xFF, 0xFF), true, false)
	if v.Int64() != -1 {
		t.Fatalf("LE -1: got %v", v)
	}
}

func TestDecodeFloatHFP(t *testing.T) {
	cases := []struct {
		hex  string
		want float64
	}{
		{"41100000", 1.0}, {"C1100000", -1.0}, {"40800000", 0.5},
		{"42640000", 100.0}, {"4110000000000000", 1.0},
	}
	for _, c := range cases {
		raw := make([]byte, len(c.hex)/2)
		for i := 0; i < len(raw); i++ {
			var x int
			fmtSscan(c.hex[i*2:i*2+2], &x)
			raw[i] = byte(x)
		}
		f, err := DecodeFloatHFP(raw)
		if err != nil || f != c.want {
			t.Errorf("HFP %s: got %v want %v (err %v)", c.hex, f, c.want, err)
		}
	}
}

func TestIsNull(t *testing.T) {
	if !IsNull(b(0x00, 0x00, 0x00)) {
		t.Error("low-values should be null")
	}
	if !IsNull(b(0x40, 0x40)) {
		t.Error("all-spaces should be null")
	}
	if IsNull(b(0x00, 0x01)) {
		t.Error("mixed should not be null")
	}
}

func fmtSscan(s string, x *int) {
	for _, ch := range s {
		*x <<= 4
		switch {
		case ch >= '0' && ch <= '9':
			*x |= int(ch - '0')
		case ch >= 'A' && ch <= 'F':
			*x |= int(ch-'A') + 10
		case ch >= 'a' && ch <= 'f':
			*x |= int(ch-'a') + 10
		}
	}
}

func TestDecodeZonedSeparate(t *testing.T) {
	d := []byte{0xF1, 0xF2, 0xF3} // zoned digits "123"
	plus, minus := byte(0x4E), byte(0x60)

	cases := []struct {
		name        string
		raw         []byte
		signLeading bool
		want        int64
		wantErr     bool
	}{
		{"trailing +123", append(append([]byte{}, d...), plus), false, 123, false},
		{"trailing -123", append(append([]byte{}, d...), minus), false, -123, false},
		{"leading +123", append([]byte{plus}, d...), true, 123, false},
		{"leading -123", append([]byte{minus}, d...), true, -123, false},
		{"bad sign byte", append(append([]byte{}, d...), 0xF9), false, 0, true},
		{"too short", []byte{minus}, false, 0, true},
	}
	for _, c := range cases {
		got, err := DecodeZonedSeparate(c.raw, c.signLeading)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s: expected error, got %v", c.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error %v", c.name, err)
			continue
		}
		if got.Int64() != c.want {
			t.Errorf("%s: got %d want %d", c.name, got.Int64(), c.want)
		}
	}
}

func TestParseEdited(t *testing.T) {
	cases := map[string]string{
		"$**1,234.56": "1234.56",
		"  123.45":    "123.45",
		"1234.56CR":   "-1234.56",
		"1234.56DB":   "-1234.56",
		"(1,234.00)":  "-1234.00",
		"-123":        "-123",
		"+123":        "123",
		"0.00":        "0.00",
		"$0.00CR":     "0.00", // all-zero magnitude stays unsigned
		".50":         "0.50",
		"      ":      "0",
		"***0.00":     "0.00",
	}
	for in, want := range cases {
		if got := ParseEdited(in); got != want {
			t.Errorf("ParseEdited(%q): got %q want %q", in, got, want)
		}
	}
}

func TestDecodePackedInvalidSignNibble(t *testing.T) {
	// A digit in the sign position means the record is mis-framed. Decoding it
	// as positive produced plausible numbers from garbage — the failure an
	// offset shift must produce is an error, not a value.
	for _, sign := range []byte{0x00, 0x01, 0x05, 0x09} {
		raw := b(0x12, 0x34, 0x50|sign)
		if v, err := DecodePacked(raw, true); err == nil {
			t.Errorf("sign nibble 0x%X accepted as %d", sign, v)
		}
	}
	// Unsigned decoding ignores the trailing nibble entirely; that contract
	// does not change.
	if _, err := DecodePacked(b(0x12, 0x34, 0x59), false); err != nil {
		t.Errorf("unsigned decode must ignore the last nibble: %v", err)
	}
}
