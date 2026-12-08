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

// asciiSignRef is the ASCII overpunch table written out by hand, independent
// of asciiOverpunch: the digit and sign of each sign-position byte in it.
var asciiSignRef = func() map[byte]struct {
	d   int64
	neg bool
} {
	m := map[byte]struct {
		d   int64
		neg bool
	}{}
	for i, c := range "0123456789" {
		m[byte(c)] = struct {
			d   int64
			neg bool
		}{int64(i), false}
	}
	for i, c := range "{ABCDEFGHI" {
		m[byte(c)] = struct {
			d   int64
			neg bool
		}{int64(i), false}
	}
	for i, c := range "}JKLMNOPQR" {
		m[byte(c)] = struct {
			d   int64
			neg bool
		}{int64(i), true}
	}
	for i, c := range "pqrstuvwxy" {
		m[byte(c)] = struct {
			d   int64
			neg bool
		}{int64(i), true}
	}
	return m
}()

// refASCIILenient is the lenient ASCII decode by its definition: a sign byte
// in the table gives its digit and (when signed) its sign; anything else is
// DecodeZonedStrict's reading.
func refASCIILenient(raw []byte, signed, leading bool) (*big.Int, error) {
	if len(raw) == 0 {
		return DecodeZonedStrict(raw, signed, leading, false)
	}
	si := len(raw) - 1
	if leading {
		si = 0
	}
	e, ok := asciiSignRef[raw[si]]
	if !ok {
		return DecodeZonedStrict(raw, signed, leading, false)
	}
	cp := append([]byte(nil), raw...)
	cp[si] = byte('0' + e.d)
	v, err := DecodeZonedStrict(cp, false, leading, false)
	if err != nil {
		return nil, err
	}
	if signed && e.neg {
		v.Neg(v)
	}
	return v, nil
}

// For EBCDIC DecodeZonedCharset is exactly DecodeZonedStrict, and lenient ASCII
// is the table reading above: every one- and two-byte input, and a sweep of
// three-byte ones, in every signed/leading/strict combination.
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
				want, werr := refASCIILenient(raw, signed, leading)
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
			check([]byte{'1', byte(a), byte(b)})
		}
	}
}

// Every ASCII overpunch byte, trailing and leading, signed and unsigned, short
// (int64 path) and long (big.Int path), strict and lenient.
func TestZonedCharsetASCIIOverpunchTable(t *testing.T) {
	table := []struct {
		chars string
		neg   bool
	}{
		{"0123456789", false},
		{"{ABCDEFGHI", false},
		{"}JKLMNOPQR", true},
		{"pqrstuvwxy", true},
	}
	for _, row := range table {
		for d, c := range []byte(row.chars) {
			for _, long := range []bool{false, true} {
				body := "45"
				if long {
					body = "4512345678901234567890"
				}
				for _, leading := range []bool{false, true} {
					raw := []byte(body + string(c))
					digits := body + string(rune('0'+d))
					if leading {
						raw = []byte(string(c) + body)
						digits = string(rune('0'+d)) + body
					}
					abs, _ := new(big.Int).SetString(digits, 10)
					signedWant := new(big.Int).Set(abs)
					if row.neg {
						signedWant.Neg(signedWant)
					}
					for _, strict := range []bool{false, true} {
						v, err := DecodeZonedCharset(raw, true, leading, strict, ASCII)
						if err != nil || v.Cmp(signedWant) != 0 {
							t.Errorf("%q signed leading=%v strict=%v: %v, %v, want %v", raw, leading, strict, v, err, signedWant)
						}
					}
					// Unsigned: the digit, sign ignored; strict refuses any
					// overpunch on an unsigned field.
					v, err := DecodeZonedCharset(raw, false, leading, false, ASCII)
					if err != nil || v.Cmp(abs) != 0 {
						t.Errorf("%q unsigned leading=%v: %v, %v, want %v", raw, leading, v, err, abs)
					}
					_, serr := DecodeZonedCharset(raw, false, leading, true, ASCII)
					if isDigit := c >= '0' && c <= '9'; isDigit != (serr == nil) {
						t.Errorf("%q unsigned strict leading=%v: err %v", raw, leading, serr)
					}
				}
			}
		}
	}
	// The values the bug report names.
	for raw, want := range map[string]string{"45R": "-459", "45P": "-457", "45}": "-450", "45{": "450", "45J": "-451", "45p": "-450", "45y": "-459", "45I": "459"} {
		if v, err := DecodeZonedCharset([]byte(raw), true, false, false, ASCII); err != nil || v.String() != want {
			t.Errorf("%q: %v, %v, want %s", raw, v, err, want)
		}
	}
}

// Encode every value -9..9 in each ASCII convention, and in EBCDIC, and decode
// it back: the round trip keeps the sign.
func TestZonedCharsetSignRoundTrip(t *testing.T) {
	type conv struct {
		name     string
		cs       Charset
		pos, neg func(d int) byte
	}
	convs := []conv{
		{"ascii-ibm", ASCII, func(d int) byte { return "{ABCDEFGHI"[d] }, func(d int) byte { return "}JKLMNOPQR"[d] }},
		{"ascii-microfocus", ASCII, func(d int) byte { return byte('0' + d) }, func(d int) byte { return byte('p' + d) }},
		{"ebcdic", EBCDIC, func(d int) byte { return byte(0xC0 + d) }, func(d int) byte { return byte(0xD0 + d) }},
	}
	for _, c := range convs {
		digit := byte('7')
		if c.cs == EBCDIC {
			digit = 0xF7
		}
		for v := -9; v <= 9; v++ {
			for _, leading := range []bool{false, true} {
				d := v
				sb := c.pos
				if v < 0 {
					d, sb = -v, c.neg
				}
				raw := []byte{digit, sb(d)}
				want := int64(70 + d)
				if leading {
					raw = []byte{sb(d), digit}
					want = int64(10*d + 7)
				}
				if v < 0 {
					want = -want
				}
				for _, strict := range []bool{false, true} {
					got, err := DecodeZonedCharset(raw, true, leading, strict, c.cs)
					if err != nil || got.Int64() != want {
						t.Errorf("%s %d leading=%v strict=%v (% X): %v, %v, want %d", c.name, v, leading, strict, raw, got, err, want)
					}
				}
			}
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
		// Signed trailing: the whole overpunch table.
		{"123", true, false, "123"},
		{"12{", true, false, "120"},
		{"12A", true, false, "121"},
		{"12I", true, false, "129"},
		{"12}", true, false, "-120"},
		{"12J", true, false, "-121"},
		{"12R", true, false, "-129"},
		{"12p", true, false, "-120"}, // Micro Focus -0
		{"12y", true, false, "-129"}, // Micro Focus -9
		{"A23", true, false, ""},     // overpunch off the sign position
		{"1A3", true, false, ""},
		{"12S", true, false, ""},    // past 'R': not a sign
		{"12z", true, false, ""},    // past 'y'
		{"12a", true, false, ""},    // lowercase 'a'-'i' is no convention
		{"12\xD3", true, false, ""}, // EBCDIC-negative zone: not ASCII
		{"12-", true, false, ""},
		{"12 ", true, false, ""},
		// Signed leading: the sign position is the first byte.
		{"123", true, true, "123"},
		{"A23", true, true, "123"},
		{"I00", true, true, "900"},
		{"J23", true, true, "-123"},
		{"}23", true, true, "-23"},
		{"p23", true, true, "-23"},
		{"12A", true, true, ""},
		{"-23", true, true, ""},
		// Long fields take the big.Int path.
		{"1234567890123456789012345678901", false, false, "1234567890123456789012345678901"},
		{"123456789012345678901234567890A", true, false, "1234567890123456789012345678901"},
		{"123456789012345678901234567890}", true, false, "-1234567890123456789012345678900"},
		{"123456789012345678901234567890y", true, false, "-1234567890123456789012345678909"},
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
// accepts exactly '0'-'9' (and, when signed, the rest of the overpunch table),
// and whatever it accepts it decodes to the value the lenient decode gives,
// negative exactly for the negative overpunches.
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
				ref, inTable := asciiSignRef[byte(b)]
				want := b >= '0' && b <= '9' || signed && inTable
				v, err := DecodeZonedCharset(raw, signed, leading, true, ASCII)
				if want != (err == nil) {
					t.Fatalf("byte 0x%02X signed=%v leading=%v: accepted=%v (%v)", b, signed, leading, err == nil, err)
				}
				if err != nil {
					continue
				}
				lv, lerr := DecodeZonedCharset(raw, signed, leading, false, ASCII)
				if lerr != nil || lv.Cmp(v) != 0 {
					t.Fatalf("byte 0x%02X signed=%v leading=%v: strict %v, lenient %v,%v", b, signed, leading, v, lv, lerr)
				}
				if (v.Sign() < 0) != (signed && ref.neg) {
					t.Fatalf("byte 0x%02X signed=%v leading=%v: strict ASCII gave %v", b, signed, leading, v)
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

// DecodeZonedSeparate is DecodeZonedSeparateCharset with EBCDIC and no strict
// check, for every two- and three-byte input in both sign positions.
func TestZonedSeparateDelegates(t *testing.T) {
	check := func(raw []byte) {
		for _, leading := range []bool{false, true} {
			want, werr := DecodeZonedSeparate(raw, leading)
			got, gerr := DecodeZonedSeparateCharset(raw, leading, false, EBCDIC)
			if !sameResult(want, werr, got, gerr) {
				t.Fatalf("% X leading=%v: %v,%v vs %v,%v", raw, leading, got, gerr, want, werr)
			}
		}
	}
	check(nil)
	for a := 0; a < 256; a++ {
		check([]byte{byte(a)})
		for b := 0; b < 256; b++ {
			check([]byte{byte(a), byte(b)})
			check([]byte{0xF1, byte(a), byte(b)})
		}
	}
}

// The sign bytes of each charset, leading and trailing, strict and lenient. A
// blank is not a sign under either: EBCDIC never accepted 0x40, so ASCII does
// not accept 0x20.
func TestZonedSeparateSignBytes(t *testing.T) {
	type tc struct {
		cs      Charset
		raw     []byte
		leading bool
		want    string // "" means rejected
	}
	cases := []tc{
		{EBCDIC, []byte{0x60, 0xF1, 0xF2}, true, "-12"},
		{EBCDIC, []byte{0x4E, 0xF1, 0xF2}, true, "12"},
		{EBCDIC, []byte{0xF1, 0xF2, 0x60}, false, "-12"},
		{EBCDIC, []byte{0xF1, 0xF2, 0x4E}, false, "12"},
		{EBCDIC, []byte{0x40, 0xF1, 0xF2}, true, ""},  // blank
		{EBCDIC, []byte{0xF1, 0xF2, 0x40}, false, ""}, // blank
		{EBCDIC, []byte("-12"), true, ""},             // ASCII '-' in an EBCDIC file
		{EBCDIC, []byte{0xF1, 0xF2, '+'}, false, ""},  // ASCII '+'
		{ASCII, []byte("-12"), true, "-12"},
		{ASCII, []byte("+12"), true, "12"},
		{ASCII, []byte("12-"), false, "-12"},
		{ASCII, []byte("12+"), false, "12"},
		{ASCII, []byte("-1234567890123456789012345"), true, "-1234567890123456789012345"},
		{ASCII, []byte(" 12"), true, ""},           // blank
		{ASCII, []byte("12 "), false, ""},          // blank
		{ASCII, []byte{0x60, '1', '2'}, true, ""},  // EBCDIC '-' in an ASCII file
		{ASCII, []byte{'1', '2', 0x4E}, false, ""}, // EBCDIC '+'
		{ASCII, []byte("12-"), true, ""},           // sign at the wrong end
		{ASCII, []byte("-"), true, ""},             // too short
		{ASCII, nil, false, ""},
	}
	for _, c := range cases {
		for _, strict := range []bool{false, true} {
			v, err := DecodeZonedSeparateCharset(c.raw, c.leading, strict, c.cs)
			if c.want == "" {
				if err == nil || v != nil {
					t.Errorf("%s % X leading=%v strict=%v: accepted as %v", c.cs, c.raw, c.leading, strict, v)
				}
				continue
			}
			if err != nil || v.String() != c.want {
				t.Errorf("%s % X leading=%v strict=%v: %v, %v, want %s", c.cs, c.raw, c.leading, strict, v, err, c.want)
			}
		}
	}
	if v, err := DecodeZonedSeparateCharset([]byte("+1"), true, false, Charset(9)); err == nil || v != nil {
		t.Errorf("unknown charset: %v, %v", v, err)
	}
}

// Strict checks every digit byte of a SIGN SEPARATE field against the charset's
// digits; lenient reads the low nibble as it always has. Every byte value in a
// digit position, both charsets, both sign positions: strict accepts exactly
// the charset's digits, and never reads a value lenient would not.
func TestZonedSeparateStrictDigits(t *testing.T) {
	for _, cs := range []Charset{EBCDIC, ASCII} {
		plus, minus, one := byte(0x4E), byte(0x60), byte(0xF1)
		if cs == ASCII {
			plus, minus, one = '+', '-', '1'
		}
		for _, sign := range []byte{plus, minus} {
			for _, leading := range []bool{false, true} {
				for b := 0; b < 256; b++ {
					for pos := 0; pos < 2; pos++ {
						digits := []byte{one, one}
						digits[pos] = byte(b)
						raw := append(append([]byte{}, digits...), sign)
						if leading {
							raw = append([]byte{sign}, digits...)
						}
						lv, lerr := DecodeZonedSeparateCharset(raw, leading, false, cs)
						sv, serr := DecodeZonedSeparateCharset(raw, leading, true, cs)
						isDigit := b>>4 == 0xF && b&0x0F <= 9
						if cs == ASCII {
							isDigit = b >= '0' && b <= '9'
						}
						if isDigit != (serr == nil) {
							t.Fatalf("%s % X leading=%v: strict err %v", cs, raw, leading, serr)
						}
						if serr != nil {
							if sv != nil {
								t.Fatalf("strict returned a value and an error")
							}
							continue
						}
						if lerr != nil || lv.Cmp(sv) != 0 {
							t.Fatalf("%s % X leading=%v: strict %v, lenient %v,%v", cs, raw, leading, sv, lv, lerr)
						}
					}
				}
			}
		}
	}
	// The bug: EBCDIC text with digit-valued low nibbles in a separate field.
	if _, err := DecodeZonedSeparateCharset([]byte{0x60, 0xC1, 0xC2}, true, true, EBCDIC); err == nil {
		t.Error("EBCDIC strict accepted 'AB' as the digits of a SIGN SEPARATE field")
	}
	if v, err := DecodeZonedSeparateCharset([]byte{0x60, 0xC1, 0xC2}, true, false, EBCDIC); err != nil || v.String() != "-12" {
		t.Errorf("EBCDIC lenient separate: %v, %v (lenient is unchanged)", v, err)
	}
}

// FuzzZonedCharset: no value with an error; EBCDIC is DecodeZonedStrict and
// lenient ASCII is the overpunch table; strict ASCII accepts a subset of what
// lenient accepts and never gives a different value, and only for bytes that
// obey the ASCII rules.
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
				wv, werr := refASCIILenient(raw, signed, leading)
				if !sameResult(lv, lerr, wv, werr) {
					t.Fatalf("lenient ASCII differs from the overpunch table")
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
					_, inTable := asciiSignRef[b]
					if !digit && !(signed && i == signIdx && inTable) {
						t.Fatalf("strict ASCII accepted byte 0x%02X at %d of % X", b, i, raw)
					}
				}
			}
		}
	})
}
