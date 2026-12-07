package decode

import (
	"bytes"
	"math/big"
	"testing"
)

// sameResult reports whether two decoder results are identical: both errors
// with the same text, or both values that are equal.
func sameResult(v1 *big.Int, e1 error, v2 *big.Int, e2 error) bool {
	if (e1 == nil) != (e2 == nil) {
		return false
	}
	if e1 != nil {
		return e1.Error() == e2.Error() && v1 == nil && v2 == nil
	}
	return v1.Cmp(v2) == 0
}

// For EBCDIC, and for ASCII without strict, DecodeZonedCharset is exactly
// DecodeZonedStrict: every one- and two-byte input, and a sweep of three-byte
// ones, in every signed/leading/strict combination.
func TestZonedCharsetDelegates(t *testing.T) {
	check := func(raw []byte) {
		for _, signed := range []bool{false, true} {
			for _, leading := range []bool{false, true} {
				for _, strict := range []bool{false, true} {
					want, werr := DecodeZonedStrict(raw, signed, leading, strict)
					got, gerr := DecodeZonedCharset(raw, signed, leading, strict, EBCDIC)
					if !sameResult(want, werr, got, gerr) {
						t.Fatalf("EBCDIC % X signed=%v leading=%v strict=%v: got %v,%v want %v,%v", raw, signed, leading, strict, got, gerr, want, werr)
					}
				}
				want, werr := DecodeZonedStrict(raw, signed, leading, false)
				got, gerr := DecodeZonedCharset(raw, signed, leading, false, ASCII)
				if !sameResult(want, werr, got, gerr) {
					t.Fatalf("ASCII lenient % X signed=%v leading=%v: got %v,%v want %v,%v", raw, signed, leading, got, gerr, want, werr)
				}
			}
		}
	}
	check(nil)
	for a := 0; a < 256; a++ {
		check([]byte{byte(a)})
		for b := 0; b < 256; b++ {
			check([]byte{byte(a), byte(b)})
		}
	}
	for a := 0; a < 256; a += 7 {
		for b := 0; b < 256; b += 5 {
			check([]byte{0xF1, byte(a), byte(b)})
		}
	}
}

func TestZonedCharsetUnknown(t *testing.T) {
	for _, strict := range []bool{false, true} {
		if v, err := DecodeZonedCharset([]byte("1"), false, false, strict, Charset(9)); err == nil || v != nil {
			t.Errorf("unknown charset (strict=%v): %v, %v", strict, v, err)
		}
	}
	if EBCDIC.String() != "ebcdic" || ASCII.String() != "ascii" || Charset(9).String() != "Charset(9)" {
		t.Error("Charset.String")
	}
}

// The ASCII strict rules, value by value.
func TestZonedCharsetASCIIStrict(t *testing.T) {
	type tc struct {
		raw             string
		signed, leading bool
		want            string // "" means rejected
	}
	cases := []tc{
		// Unsigned: '0'-'9' only, in every position.
		{"123", false, false, "123"},
		{"000", false, false, "0"},
		{"9", false, false, "9"},
		{"12A", false, false, ""},          // positive overpunch on an unsigned field
		{"A23", false, true, ""},           // and on the leading position
		{"12}", false, false, ""},          // negative overpunch
		{"12p", false, false, ""},          // Micro Focus negative
		{" 12", false, false, ""},          // space
		{"1 2", false, false, ""},          // embedded space
		{"12-", false, false, ""},          // separate sign character
		{"+12", false, true, ""},           // separate sign character
		{"\xF1\xF2\xF3", false, false, ""}, // EBCDIC digits in an ASCII file
		{"\x31\x32\xB3", false, false, ""}, // high byte with a digit nibble
		// Signed trailing: plain digit is positive, 'A'-'I' is +1..+9.
		{"123", true, false, "123"},
		{"12A", true, false, "121"},
		{"12I", true, false, "129"},
		{"A23", true, false, ""}, // overpunch off the sign position
		{"1A3", true, false, ""},
		{"12{", true, false, ""},    // +0 overpunch: lenient rejects it
		{"12}", true, false, ""},    // -0
		{"12J", true, false, ""},    // -1
		{"12R", true, false, ""},    // -9: lenient reads +2
		{"12p", true, false, ""},    // Micro Focus -0: lenient reads +0
		{"12y", true, false, ""},    // Micro Focus -9: lenient reads +9
		{"12\xD3", true, false, ""}, // EBCDIC-negative zone: not ASCII
		{"12-", true, false, ""},
		// Signed leading: the sign position is the first byte.
		{"123", true, true, "123"},
		{"A23", true, true, "123"},
		{"I00", true, true, "900"},
		{"12A", true, true, ""},
		{"J23", true, true, ""},
		{"p23", true, true, ""},
		{"-23", true, true, ""},
		// Long fields take the big.Int path in the lenient decode.
		{"1234567890123456789012345678901", false, false, "1234567890123456789012345678901"},
		{"123456789012345678901234567890A", true, false, "1234567890123456789012345678901"},
		{"123456789012345678901234567890}", true, false, ""},
		{"", false, false, ""},
		{"", true, false, ""},
	}
	for _, c := range cases {
		v, err := DecodeZonedCharset([]byte(c.raw), c.signed, c.leading, true, ASCII)
		if c.want == "" {
			if err == nil || v != nil {
				t.Errorf("%q signed=%v leading=%v: accepted as %v, want rejected", c.raw, c.signed, c.leading, v)
			}
			continue
		}
		if err != nil || v.String() != c.want {
			t.Errorf("%q signed=%v leading=%v: %v, %v, want %s", c.raw, c.signed, c.leading, v, err, c.want)
		}
	}
}

// Every byte value at the sign position of a two-digit field: strict ASCII
// accepts exactly '0'-'9' (and 'A'-'I' when signed), and whatever it accepts it
// decodes to the value the lenient decode gives.
func TestZonedCharsetASCIISignByteExhaustive(t *testing.T) {
	for _, signed := range []bool{false, true} {
		for _, leading := range []bool{false, true} {
			for b := 0; b < 256; b++ {
				raw := []byte{'4', '7'}
				if leading {
					raw = []byte{byte(b), '7'}
				} else {
					raw = []byte{'4', byte(b)}
				}
				want := b >= '0' && b <= '9' || signed && b >= 'A' && b <= 'I'
				v, err := DecodeZonedCharset(raw, signed, leading, true, ASCII)
				if want != (err == nil) {
					t.Fatalf("byte 0x%02X signed=%v leading=%v: accepted=%v (%v)", b, signed, leading, err == nil, err)
				}
				if err != nil {
					continue
				}
				lv, lerr := DecodeZoned(raw, signed, leading)
				if lerr != nil || lv.Cmp(v) != 0 {
					t.Fatalf("byte 0x%02X signed=%v leading=%v: strict %v, lenient %v,%v", b, signed, leading, v, lv, lerr)
				}
				if v.Sign() < 0 {
					t.Fatalf("byte 0x%02X: strict ASCII produced a negative value %v", b, v)
				}
			}
		}
	}
}

// Strict EBCDIC behaviour is what it was: the cases TestZonedStrictZoneValidation
// pins, through the new entry point.
func TestZonedCharsetEBCDICStrictUnchanged(t *testing.T) {
	if _, err := DecodeZonedCharset([]byte{0xF1, 0xF2, 0xC3}, false, false, true, EBCDIC); err == nil {
		t.Error("EBCDIC strict must reject an overpunch on an unsigned field")
	}
	if _, err := DecodeZonedCharset([]byte{0xC1, 0xC2, 0xC3}, false, false, true, EBCDIC); err == nil {
		t.Error("EBCDIC strict must reject a non-F zone")
	}
	if v, err := DecodeZonedCharset([]byte{0xF1, 0xF2, 0xD3}, true, false, true, EBCDIC); err != nil || v.String() != "-123" {
		t.Errorf("EBCDIC signed overpunch: %v, %v", v, err)
	}
	if v, err := DecodeZonedCharset([]byte{0xD1, 0xF2, 0xF3}, true, true, true, EBCDIC); err != nil || v.String() != "-123" {
		t.Errorf("EBCDIC leading sign: %v, %v", v, err)
	}
	// ASCII digits are not EBCDIC digits: the original bug, still there for a
	// caller that says EBCDIC.
	if _, err := DecodeZonedCharset([]byte("123"), false, false, true, EBCDIC); err == nil {
		t.Error("EBCDIC strict accepted ASCII digits")
	}
}

// SIGN SEPARATE goes to DecodeZonedSeparate, which strict does not change: it
// accepts the EBCDIC '+' (0x4E) and '-' (0x60) only. These pin that, so a
// change to it is a decision rather than a side effect.
func TestZonedSeparateSignBytes(t *testing.T) {
	if v, err := DecodeZonedSeparate([]byte{0x60, 0xF1, 0xF2}, true); err != nil || v.String() != "-12" {
		t.Errorf("EBCDIC leading '-': %v, %v", v, err)
	}
	if v, err := DecodeZonedSeparate([]byte{0xF1, 0xF2, 0x4E}, false); err != nil || v.String() != "12" {
		t.Errorf("EBCDIC trailing '+': %v, %v", v, err)
	}
	for _, raw := range [][]byte{[]byte("-12"), []byte("+12"), []byte("12-"), []byte("12+")} {
		leading := raw[0] == '-' || raw[0] == '+'
		if v, err := DecodeZonedSeparate(raw, leading); err == nil {
			t.Errorf("ASCII separate sign %q decoded as %v; the separate-sign decoder is EBCDIC-only", raw, v)
		}
	}
}

// FuzzZonedCharset: no value with an error; EBCDIC and lenient ASCII are
// DecodeZonedStrict; strict ASCII accepts a subset of what lenient accepts and
// never gives a different value, and only for bytes that obey the ASCII rules.
//
//	go test ./decode -run x -fuzz FuzzZonedCharset
func FuzzZonedCharset(f *testing.F) {
	for _, s := range [][]byte{
		{}, []byte("0"), []byte("123"), []byte("12A"), []byte("A23"), []byte("12}"),
		[]byte("12J"), []byte("12R"), []byte("12p"), []byte("12y"), []byte(" 12"),
		{0xF1, 0xF2, 0xF3}, {0xF1, 0xF2, 0xD3}, {0xC1, 0xC2, 0xC3},
		bytes.Repeat([]byte("9"), 25), append(bytes.Repeat([]byte("9"), 24), 'I'),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, signed := range []bool{false, true} {
			for _, leading := range []bool{false, true} {
				for _, strict := range []bool{false, true} {
					want, werr := DecodeZonedStrict(raw, signed, leading, strict)
					got, gerr := DecodeZonedCharset(raw, signed, leading, strict, EBCDIC)
					if !sameResult(want, werr, got, gerr) {
						t.Fatalf("EBCDIC differs from DecodeZonedStrict")
					}
				}
				lv, lerr := DecodeZonedCharset(raw, signed, leading, false, ASCII)
				wv, werr := DecodeZonedStrict(raw, signed, leading, false)
				if !sameResult(lv, lerr, wv, werr) {
					t.Fatalf("lenient ASCII differs from DecodeZonedStrict")
				}
				sv, serr := DecodeZonedCharset(raw, signed, leading, true, ASCII)
				if serr != nil {
					if sv != nil {
						t.Fatalf("strict ASCII returned a value and an error")
					}
					continue
				}
				if lerr != nil || lv.Cmp(sv) != 0 {
					t.Fatalf("strict ASCII accepted % X as %v, lenient gives %v,%v", raw, sv, lv, lerr)
				}
				signIdx := len(raw) - 1
				if leading {
					signIdx = 0
				}
				for i, b := range raw {
					digit := b >= '0' && b <= '9'
					if !digit && !(signed && i == signIdx && b >= 'A' && b <= 'I') {
						t.Fatalf("strict ASCII accepted byte 0x%02X at %d of % X", b, i, raw)
					}
				}
			}
		}
	})
}
