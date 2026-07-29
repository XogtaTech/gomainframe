package decode

import (
	"math"
	"testing"
)

// COMP-3U carries no sign nibble, so every nibble is a digit and a 2-byte field
// holds four of them.
func TestDecodePackedUnsigned(t *testing.T) {
	cases := []struct {
		raw  []byte
		want string
	}{
		{[]byte{0x12, 0x34}, "1234"},
		{[]byte{0x01, 0x23, 0x45}, "12345"}, // odd digit count: leading pad nibble
		{[]byte{0x00, 0x00}, "0"},
		{[]byte{0x99, 0x99}, "9999"},
	}
	for _, c := range cases {
		got, err := DecodePackedUnsigned(c.raw)
		if err != nil {
			t.Errorf("% x: %v", c.raw, err)
			continue
		}
		if got.String() != c.want {
			t.Errorf("% x -> %s, want %s", c.raw, got, c.want)
		}
	}
	// The same bytes read as signed COMP-3 lose the last nibble to the sign.
	signed, _ := DecodePacked([]byte{0x12, 0x34}, false)
	if signed.String() != "123" {
		t.Errorf("DecodePacked sanity: got %s, want 123", signed)
	}
	for _, bad := range [][]byte{{}, {0x1A}, {0x12, 0xF4}} {
		if v, err := DecodePackedUnsigned(bad); err == nil {
			t.Errorf("% x should be rejected, got %s", bad, v)
		}
	}
}

// A byte whose low nibble is above 9 cannot be a zoned digit under any code
// page; accepting it silently produced a wrong number.
func TestZonedRejectsNonDigitNibble(t *testing.T) {
	// EBCDIC '.' is 0x4B — low nibble 0xB.
	if v, err := DecodeZoned([]byte{0xF1, 0x4B, 0xF2}, false, false); err == nil {
		t.Errorf("0x4B accepted as a digit, value=%s", v)
	}
	if v, err := DecodeZonedSeparate([]byte{0x4E, 0xF1, 0x4B}, true); err == nil {
		t.Errorf("SIGN SEPARATE accepted 0x4B, value=%s", v)
	}
	// Valid data still decodes.
	if v, err := DecodeZoned([]byte{0xF1, 0xF2, 0xF3}, false, false); err != nil || v.String() != "123" {
		t.Errorf("valid zoned: %v, %v", v, err)
	}
}

// Strict mode additionally requires a 0xF zone on every non-sign byte, which is
// what rejects EBCDIC text whose low nibbles happen to look like digits.
func TestZonedStrictZoneValidation(t *testing.T) {
	abc := []byte{0xC1, 0xC2, 0xC3} // "ABC"
	if v, err := DecodeZonedStrict(abc, false, false, false); err != nil || v.String() != "123" {
		t.Errorf("lenient decode of \"ABC\": %v, %v", v, err)
	}
	if _, err := DecodeZonedStrict(abc, false, false, true); err == nil {
		t.Error("strict must reject a 0xC zone on a non-sign byte")
	}
	// A legitimate trailing overpunch is still accepted on a signed field.
	if v, err := DecodeZonedStrict([]byte{0xF1, 0xF2, 0xD3}, true, false, true); err != nil || v.String() != "-123" {
		t.Errorf("signed overpunch under strict: %v, %v", v, err)
	}
	// Leading-sign fields put the sign byte first.
	if v, err := DecodeZonedStrict([]byte{0xD1, 0xF2, 0xF3}, true, true, true); err != nil || v.String() != "-123" {
		t.Errorf("leading sign under strict: %v, %v", v, err)
	}
}

// The width check must precede any indexing: a zero-length cell used to panic.
func TestHFPWidthValidation(t *testing.T) {
	for _, raw := range [][]byte{nil, {}, {0x41}, {0x41, 0x10}, make([]byte, 16)} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic on %d-byte HFP input: %v", len(raw), r)
				}
			}()
			if _, err := DecodeFloatHFP(raw); err == nil {
				t.Errorf("%d-byte HFP input should be an error", len(raw))
			}
		}()
	}
	// Reference values: HFP 1.0 and -0.5.
	if got, err := DecodeFloatHFP([]byte{0x41, 0x10, 0x00, 0x00}); err != nil || got != 1.0 {
		t.Errorf("HFP 1.0: %v, %v", got, err)
	}
	if got, err := DecodeFloatHFP([]byte{0xC0, 0x80, 0x00, 0x00}); err != nil || got != -0.5 {
		t.Errorf("HFP -0.5: %v, %v", got, err)
	}
	if got, err := DecodeFloatHFP([]byte{0x41, 0x10, 0, 0, 0, 0, 0, 0}); err != nil || got != 1.0 {
		t.Errorf("HFP double 1.0: %v, %v", got, err)
	}
	if _, err := DecodeFloat([]byte{0x41}); err == nil {
		t.Error("IEEE float width must be validated too")
	}
	if got, _ := DecodeFloat([]byte{0x3F, 0x80, 0x00, 0x00}); math.Abs(got-1.0) > 1e-9 {
		t.Errorf("IEEE 1.0: %v", got)
	}
}

// A zero coefficient keeps its quantum only while that is representable as a
// sane plain string. An all-bits-zero cell is 0E-398, which would otherwise
// render as 400 characters.
func TestDecFloatZeroNormalization(t *testing.T) {
	cases := map[string]string{
		"0000000000000000":                 "0",    // 0E-398
		"2230000000000000":                 "0.00", // a stored 0.00 keeps its scale
		"2238000000000000":                 "0",    // 0E+0
		"00000000000000000000000000000000": "0",    // decimal128 0E-6176
	}
	for hexStr, want := range cases {
		raw := mustHex(t, hexStr)
		got, err := DecodeDecFloat(raw)
		if err != nil {
			t.Errorf("%s: %v", hexStr, err)
			continue
		}
		if got != want {
			t.Errorf("%s -> %q, want %q", hexStr, got, want)
		}
	}
}

func TestIsNullASCIISpaces(t *testing.T) {
	cases := map[string]struct {
		raw  []byte
		want bool
	}{
		"low values":   {[]byte{0x00, 0x00}, true},
		"EBCDIC space": {[]byte{0x40, 0x40}, true},
		"ASCII space":  {[]byte{0x20, 0x20}, true},
		"mixed":        {[]byte{0x40, 0x20}, false},
		"data":         {[]byte{0xF1, 0xF2}, false},
		"empty":        {nil, true},
	}
	for name, c := range cases {
		if got := IsNull(c.raw); got != c.want {
			t.Errorf("%s: IsNull = %v, want %v", name, got, c.want)
		}
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	out := make([]byte, len(s)/2)
	for i := range out {
		var b byte
		for j := 0; j < 2; j++ {
			c := s[i*2+j]
			var v byte
			switch {
			case c >= '0' && c <= '9':
				v = c - '0'
			case c >= 'a' && c <= 'f':
				v = c - 'a' + 10
			default:
				t.Fatalf("bad hex %q", s)
			}
			b = b<<4 | v
		}
		out[i] = b
	}
	return out
}
