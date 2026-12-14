package encode

import (
	"bytes"
	"errors"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/xogtatech/gomainframe/decode"
)

func bi(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic(s)
	}
	return v
}

// boundaries returns the values that sit on the edges of a PICTURE of
// digits digits: zero, one, the largest value, and their negatives.
func boundaries(digits int) []*big.Int {
	max := new(big.Int).Sub(pow10(digits), big.NewInt(1))
	vals := []*big.Int{big.NewInt(0), big.NewInt(1), big.NewInt(-1), max, new(big.Int).Neg(max)}
	if digits > 1 {
		half := new(big.Int).Div(max, big.NewInt(2))
		vals = append(vals, half, new(big.Int).Neg(half), pow10(digits-1))
	}
	return vals
}

func overflowValues(digits int) []*big.Int {
	p := pow10(digits)
	return []*big.Int{p, new(big.Int).Neg(p), new(big.Int).Add(p, big.NewInt(12345))}
}

var allDigits = []int{1, 2, 3, 4, 5, 8, 9, 10, 17, 18, 19, 20, 31, 38}

// TestZonedBoundaries: encode then decode is the identity at every PIC
// boundary, for every sign convention and both charsets, and one digit too
// many is an overflow error.
func TestZonedBoundaries(t *testing.T) {
	signOpts := []ZonedSigns{{}, {Positive: 0xF}, {Unsigned: 0xC}, {ASCIIMicroFocus: true}}
	for _, cs := range []decode.Charset{decode.EBCDIC, decode.ASCII} {
		for _, d := range allDigits {
			for _, signed := range []bool{true, false} {
				for _, leading := range []bool{false, true} {
					for _, so := range signOpts {
						for _, v := range boundaries(d) {
							b, err := Zoned(v, d, signed, leading, cs, so)
							if !signed && v.Sign() < 0 {
								if !errors.Is(err, ErrNegativeUnsigned) {
									t.Fatalf("unsigned %s: want ErrNegativeUnsigned, got %v", v, err)
								}
								continue
							}
							if err != nil {
								t.Fatalf("zoned %d %v %v %s: %v", d, signed, leading, v, err)
							}
							if len(b) != d {
								t.Fatalf("width %d for %d digits", len(b), d)
							}
							// Strict decoding refuses a C zone on an unsigned field;
							// that option is for readers that expect it.
							strict := signed || so.Unsigned != 0xC
							got, err := decode.DecodeZonedCharset(b, signed, leading, strict, cs)
							if err != nil || got.Cmp(v) != 0 {
								t.Fatalf("zoned cs=%v d=%d signed=%v leading=%v %+v: %s -> % X -> %v (%v)", cs, d, signed, leading, so, v, b, got, err)
							}
						}
						for _, v := range overflowValues(d) {
							if _, err := Zoned(v, d, true, leading, cs, so); !errors.Is(err, ErrOverflow) {
								t.Fatalf("zoned %d digits accepted %s: %v", d, v, err)
							}
						}
					}
				}
			}
		}
	}
}

func TestZonedSignBytes(t *testing.T) {
	cases := []struct {
		v      int64
		signed bool
		lead   bool
		so     ZonedSigns
		cs     decode.Charset
		want   string
	}{
		{123, true, false, ZonedSigns{}, decode.EBCDIC, "F1F2C3"},
		{-123, true, false, ZonedSigns{}, decode.EBCDIC, "F1F2D3"},
		{123, true, false, ZonedSigns{Positive: 0xF}, decode.EBCDIC, "F1F2F3"},
		{-123, true, true, ZonedSigns{}, decode.EBCDIC, "D1F2F3"},
		{123, false, false, ZonedSigns{}, decode.EBCDIC, "F1F2F3"},
		{123, false, false, ZonedSigns{Unsigned: 0xC}, decode.EBCDIC, "F1F2C3"},
		{-120, true, false, ZonedSigns{}, decode.ASCII, "31327D"},                      // '}'
		{-123, true, false, ZonedSigns{}, decode.ASCII, "31324C"},                      // 'L'
		{123, true, false, ZonedSigns{}, decode.ASCII, "313243"},                       // 'C'
		{120, true, false, ZonedSigns{}, decode.ASCII, "31327B"},                       // '{'
		{-123, true, false, ZonedSigns{ASCIIMicroFocus: true}, decode.ASCII, "313273"}, // 's'
		{123, true, false, ZonedSigns{ASCIIMicroFocus: true}, decode.ASCII, "313233"},
	}
	for _, c := range cases {
		b, err := Zoned(big.NewInt(c.v), 3, c.signed, c.lead, c.cs, c.so)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.ToUpper(hexs(b)); got != c.want {
			t.Errorf("%d %+v: got %s want %s", c.v, c.so, got, c.want)
		}
	}
	if _, err := Zoned(big.NewInt(1), 1, true, false, decode.EBCDIC, ZonedSigns{Positive: 0xA}); err == nil {
		t.Fatal("sign 0xA accepted")
	}
}

func hexs(b []byte) string {
	const h = "0123456789ABCDEF"
	out := make([]byte, 0, 2*len(b))
	for _, x := range b {
		out = append(out, h[x>>4], h[x&0xF])
	}
	return string(out)
}

func TestZonedSeparateBoundaries(t *testing.T) {
	for _, cs := range []decode.Charset{decode.EBCDIC, decode.ASCII} {
		for _, d := range allDigits {
			for _, lead := range []bool{false, true} {
				for _, v := range boundaries(d) {
					b, err := ZonedSeparate(v, d, lead, cs)
					if err != nil || len(b) != d+1 {
						t.Fatalf("separate %d %s: %v", d, v, err)
					}
					got, err := decode.DecodeZonedSeparateCharset(b, lead, true, cs)
					if err != nil || got.Cmp(v) != 0 {
						t.Fatalf("separate cs=%v %d lead=%v: %s -> % X -> %v %v", cs, d, lead, v, b, got, err)
					}
				}
				for _, v := range overflowValues(d) {
					if _, err := ZonedSeparate(v, d, lead, cs); !errors.Is(err, ErrOverflow) {
						t.Fatalf("separate overflow accepted: %v", err)
					}
				}
			}
		}
	}
	b, _ := ZonedSeparate(big.NewInt(-12), 3, true, decode.EBCDIC)
	if hexs(b) != "60F0F1F2" {
		t.Fatalf("leading separate: %s", hexs(b))
	}
}

func TestPackedBoundaries(t *testing.T) {
	signOpts := []PackedSigns{{}, {Positive: 0xF}, {Unsigned: 0xC}}
	for _, d := range allDigits {
		for _, signed := range []bool{true, false} {
			for _, so := range signOpts {
				for _, v := range boundaries(d) {
					b, err := Packed(v, d, signed, so)
					if !signed && v.Sign() < 0 {
						if !errors.Is(err, ErrNegativeUnsigned) {
							t.Fatalf("want ErrNegativeUnsigned, got %v", err)
						}
						continue
					}
					if err != nil || len(b) != d/2+1 {
						t.Fatalf("packed %d %s: % X %v", d, v, b, err)
					}
					got, err := decode.DecodePacked(b, signed)
					if err != nil || got.Cmp(v) != 0 {
						t.Fatalf("packed %d signed=%v %+v: %s -> % X -> %v %v", d, signed, so, v, b, got, err)
					}
				}
				for _, v := range overflowValues(d) {
					if _, err := Packed(v, d, true, so); !errors.Is(err, ErrOverflow) {
						t.Fatalf("packed %d accepted %s", d, v)
					}
				}
			}
			// COMP-3U
			if !signed {
				for _, v := range boundaries(d) {
					if v.Sign() < 0 {
						continue
					}
					b, err := PackedUnsigned(v, d)
					if err != nil || len(b) != (d+1)/2 {
						t.Fatalf("comp-3u %d %s: %v", d, v, err)
					}
					got, err := decode.DecodePackedUnsigned(b)
					if err != nil || got.Cmp(v) != 0 {
						t.Fatalf("comp-3u %d: %s -> %v", d, v, got)
					}
				}
				if _, err := PackedUnsigned(pow10(d), d); !errors.Is(err, ErrOverflow) {
					t.Fatal("comp-3u overflow accepted")
				}
			}
		}
	}
	cases := map[string]string{}
	b, _ := Packed(big.NewInt(12345), 5, true, PackedSigns{})
	cases["12345C"] = hexs(b)
	b, _ = Packed(big.NewInt(-12345), 5, true, PackedSigns{})
	cases["12345D"] = hexs(b)
	b, _ = Packed(big.NewInt(1234), 4, true, PackedSigns{Positive: 0xF})
	cases["01234F"] = hexs(b)
	b, _ = Packed(big.NewInt(7), 3, false, PackedSigns{})
	cases["007F"] = hexs(b)
	b, _ = Packed(big.NewInt(7), 3, false, PackedSigns{Unsigned: 0xC})
	cases["007C"] = hexs(b)
	for want, got := range cases {
		if want != got {
			t.Errorf("packed sign: got %s want %s", got, want)
		}
	}
}

func TestBinaryBoundaries(t *testing.T) {
	for _, w := range []int{1, 2, 4, 8, 9, 16} {
		bits := uint(8 * w)
		half := new(big.Int).Lsh(big.NewInt(1), bits-1)
		full := new(big.Int).Lsh(big.NewInt(1), bits)
		one := big.NewInt(1)
		signedOK := []*big.Int{big.NewInt(0), one, big.NewInt(-1), new(big.Int).Sub(half, one), new(big.Int).Neg(half)}
		signedBad := []*big.Int{half, new(big.Int).Sub(new(big.Int).Neg(half), one)}
		unsignedOK := []*big.Int{big.NewInt(0), one, new(big.Int).Sub(full, one)}
		for _, be := range []bool{true, false} {
			for _, v := range signedOK {
				b, err := Binary(v, w, true, be)
				if err != nil {
					t.Fatal(err)
				}
				got, _ := decode.DecodeBinaryEndian(b, true, be)
				if got.Cmp(v) != 0 {
					t.Fatalf("binary w=%d %s -> %s", w, v, got)
				}
			}
			for _, v := range signedBad {
				if _, err := Binary(v, w, true, be); !errors.Is(err, ErrOverflow) {
					t.Fatalf("binary w=%d accepted %s", w, v)
				}
			}
			for _, v := range unsignedOK {
				b, err := Binary(v, w, false, be)
				if err != nil {
					t.Fatal(err)
				}
				got, _ := decode.DecodeBinaryEndian(b, false, be)
				if got.Cmp(v) != 0 {
					t.Fatalf("ubinary w=%d %s -> %s", w, v, got)
				}
			}
			if _, err := Binary(full, w, false, be); !errors.Is(err, ErrOverflow) {
				t.Fatal("unsigned overflow accepted")
			}
			if _, err := Binary(big.NewInt(-1), w, false, be); !errors.Is(err, ErrNegativeUnsigned) {
				t.Fatal("negative unsigned accepted")
			}
		}
	}
	b, _ := Binary(big.NewInt(-2), 2, true, true)
	if hexs(b) != "FFFE" {
		t.Fatal(hexs(b))
	}
	b, _ = Binary(big.NewInt(258), 2, true, false)
	if hexs(b) != "0201" {
		t.Fatal(hexs(b))
	}
}

func TestFloatIEEE(t *testing.T) {
	for _, f := range []float64{0, 1, -1, 0.5, 3.4028234663852886e38, 1e-45, -123.25, math.Copysign(0, -1)} {
		for _, w := range []int{4, 8} {
			b, err := FloatIEEE(f, w)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := decode.DecodeFloat(b)
			want := f
			if w == 4 {
				want = float64(float32(f))
			}
			if got != want || math.Signbit(got) != math.Signbit(want) {
				t.Fatalf("ieee w=%d %v -> %v", w, f, got)
			}
		}
	}
	if _, err := FloatIEEE(1e39, 4); !errors.Is(err, ErrOverflow) {
		t.Fatal("COMP-1 overflow accepted")
	}
	if _, err := FloatIEEE(math.NaN(), 8); !errors.Is(err, ErrNotRepresentable) {
		t.Fatal("NaN accepted")
	}
	if _, err := FloatIEEE(1, 5); err == nil {
		t.Fatal("width 5 accepted")
	}
}

func TestFloatHFP(t *testing.T) {
	// Known encodings from the S/360 Principles of Operation examples.
	known := map[float64]string{1: "41100000", -1: "C1100000", 0.5: "40800000", 100: "42640000", -118.625: "C276A000"}
	for f, want := range known {
		b, err := FloatHFP(f, 4)
		if err != nil || hexs(b) != want {
			t.Errorf("hfp short %v: %s want %s (%v)", f, hexs(b), want, err)
		}
	}
	// Long HFP holds every float64 exactly.
	for _, f := range []float64{1, -1, math.Pi, 1e-70, 7e75, -123456.789, math.SmallestNonzeroFloat64 * 1e250, 0.1} {
		b, err := FloatHFP(f, 8)
		if err != nil {
			t.Fatalf("%v: %v", f, err)
		}
		got, _ := decode.DecodeFloatHFP(b)
		if got != f {
			t.Fatalf("hfp long %v -> %v (% X)", f, got, b)
		}
	}
	// Short HFP: what was decoded from short HFP comes back exactly.
	for _, raw := range [][]byte{{0x41, 0x10, 0, 0}, {0xC2, 0x76, 0xA0, 0}, {0x3F, 0xFF, 0xFF, 0xFF}, {0x7F, 0xFF, 0xFF, 0xFF}, {0x00, 0x10, 0, 0}} {
		f, _ := decode.DecodeFloatHFP(raw)
		b, err := FloatHFP(f, 4)
		if err != nil || !bytes.Equal(b, raw) {
			t.Fatalf("hfp short % X -> %v -> % X (%v)", raw, f, b, err)
		}
	}
	if b, _ := FloatHFP(math.Copysign(0, -1), 4); hexs(b) != "80000000" {
		t.Fatal("negative zero")
	}
	if _, err := FloatHFP(1e80, 8); !errors.Is(err, ErrOverflow) {
		t.Fatal("HFP overflow accepted")
	}
	if _, err := FloatHFP(1e-90, 8); !errors.Is(err, ErrNotRepresentable) {
		t.Fatal("HFP underflow accepted")
	}
	if _, err := FloatHFP(math.Inf(1), 8); err == nil {
		t.Fatal("inf accepted")
	}
}

func TestExplicitPoint(t *testing.T) {
	b, err := ExplicitPoint(big.NewInt(-30503), 5, 2, true, decode.EBCDIC)
	if err != nil || hexs(b) != "F3F0F54BF0D3" {
		t.Fatalf("got %s %v", hexs(b), err)
	}
	s, _ := decode.DecodeExplicitPoint(b, 2)
	if s != "-305.03" {
		t.Fatal(s)
	}
	b, _ = ExplicitPoint(big.NewInt(789), 5, 2, true, decode.ASCII)
	if string(b) != "007.89" {
		t.Fatal(string(b))
	}
	if _, err := ExplicitPoint(big.NewInt(-1), 5, 2, true, decode.ASCII); !errors.Is(err, ErrNotRepresentable) {
		t.Fatal("ascii negative accepted")
	}
	b, _ = ExplicitPoint(big.NewInt(12), 3, 0, false, decode.EBCDIC)
	if hexs(b) != "F0F1F24B" {
		t.Fatal(hexs(b))
	}
	if _, err := ExplicitPoint(big.NewInt(100000), 5, 2, true, decode.EBCDIC); !errors.Is(err, ErrOverflow) {
		t.Fatal("overflow accepted")
	}
}

func TestParseDecimalAndRescale(t *testing.T) {
	cases := []struct {
		in    string
		v     string
		scale int
	}{
		{"0", "0", 0}, {"-12.50", "-1250", 2}, {"+7", "7", 0}, {".5", "5", 1}, {"5.", "5", 0},
		{"1e3", "1", -3}, {"1.25E-2", "125", 4}, {" 42 ", "42", 0}, {"-0", "0", 0}, {"000123", "123", 0},
	}
	for _, c := range cases {
		v, s, err := ParseDecimal(c.in)
		if err != nil || v.String() != c.v || s != c.scale {
			t.Errorf("%q: %v %d %v", c.in, v, s, err)
		}
	}
	for _, bad := range []string{"", "-", ".", "1.2.3", "abc", "1e", "1e9999", "12-", "0x10"} {
		if _, _, err := ParseDecimal(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	r := func(v string, from, to int, m Rounding) string {
		x, err := Rescale(bi(v), from, to, m)
		if err != nil {
			return "err"
		}
		return x.String()
	}
	checks := []struct{ got, want string }{
		{r("125", 2, 3, RoundError), "1250"},
		{r("1250", 3, 2, RoundError), "125"},
		{r("1255", 3, 2, RoundError), "err"},
		{r("1255", 3, 2, RoundHalfUp), "126"},
		{r("-1255", 3, 2, RoundHalfUp), "-126"},
		{r("1245", 3, 2, RoundHalfEven), "124"},
		{r("1255", 3, 2, RoundHalfEven), "126"},
		{r("1259", 3, 2, RoundTruncate), "125"},
		{r("-1259", 3, 2, RoundTruncate), "-125"},
		{r("1251", 3, 2, RoundHalfEven), "125"},
		{r("1", -3, 0, RoundError), "1000"},
	}
	for i, c := range checks {
		if c.got != c.want {
			t.Errorf("rescale %d: got %s want %s", i, c.got, c.want)
		}
	}
	for _, n := range []string{"", "error", "half-up", "half-even", "truncate"} {
		if _, err := ParseRounding(n); err != nil {
			t.Error(err)
		}
	}
	if _, err := ParseRounding("up"); err == nil {
		t.Error("bad rounding accepted")
	}
}

func TestDecFloat(t *testing.T) {
	for _, s := range []string{"0", "1.50", "-123.456", "9999999999999999", "0.00", "Infinity", "-Infinity", "NaN",
		"1234567890123456789012345678901234", "-0.000000001"} {
		for _, w := range []int{8, 16} {
			b, err := DecFloat(s, w)
			if w == 8 && len(strings.Trim(s, "-.0")) > 16 {
				if !errors.Is(err, ErrNotRepresentable) {
					t.Fatalf("%s accepted in decimal64", s)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s w%d: %v", s, w, err)
			}
			got, _ := decode.DecodeDecFloat(b)
			if got != s {
				t.Fatalf("%s w%d -> % X -> %s", s, w, b, got)
			}
		}
	}
	// Every canonical declet decodes to its value.
	for v := 0; v < 1000; v++ {
		if declet(int(dpdTable()[v])) != v {
			t.Fatalf("declet %d", v)
		}
	}
	if _, err := DecFloat("1e400", 8); !errors.Is(err, ErrOverflow) {
		t.Fatal("exponent overflow accepted")
	}
	if _, err := DecFloat("1", 4); err == nil {
		t.Fatal("width 4 accepted")
	}
}

// FuzzNumericRoundTrip checks encode-then-decode identity for zoned, packed
// and binary at arbitrary values and widths, and that every refusal is one of
// the documented error kinds.
func FuzzNumericRoundTrip(f *testing.F) {
	f.Add(int64(0), uint8(5), uint8(0))
	f.Add(int64(-99999), uint8(5), uint8(7))
	f.Add(int64(math.MaxInt64), uint8(19), uint8(3))
	f.Add(int64(math.MinInt64), uint8(18), uint8(1))
	f.Fuzz(func(t *testing.T, x int64, d uint8, flags uint8) {
		digits := int(d%38) + 1
		v := big.NewInt(x)
		signed, leading := flags&1 != 0, flags&2 != 0
		cs := decode.Charset((flags >> 2) & 1)
		ok := func(err error) bool {
			return errors.Is(err, ErrOverflow) || errors.Is(err, ErrNegativeUnsigned)
		}
		if b, err := Zoned(v, digits, signed, leading, cs, ZonedSigns{ASCIIMicroFocus: flags&8 != 0}); err == nil {
			got, derr := decode.DecodeZonedCharset(b, signed, leading, true, cs)
			if derr != nil || got.Cmp(v) != 0 {
				t.Fatalf("zoned %d/%d: %v %v", x, digits, got, derr)
			}
		} else if !ok(err) {
			t.Fatal(err)
		}
		if b, err := Packed(v, digits, signed, PackedSigns{}); err == nil {
			got, derr := decode.DecodePacked(b, signed)
			if derr != nil || got.Cmp(v) != 0 {
				t.Fatalf("packed %d/%d: %v %v", x, digits, got, derr)
			}
		} else if !ok(err) {
			t.Fatal(err)
		}
		w := int(flags>>4)%9 + 1
		if b, err := Binary(v, w, signed, flags&16 == 0); err == nil {
			got, _ := decode.DecodeBinaryEndian(b, signed, flags&16 == 0)
			if got.Cmp(v) != 0 {
				t.Fatalf("binary %d/%d: %v", x, w, got)
			}
		} else if !ok(err) {
			t.Fatal(err)
		}
	})
}

// FuzzFloatRoundTrip checks that long HFP and COMP-2 hold every in-range
// float64 exactly, and that short HFP re-encodes what it decodes.
func FuzzFloatRoundTrip(f *testing.F) {
	f.Add(uint64(0x3FF0000000000000), uint32(0x41100000))
	f.Add(uint64(0x8000000000000000), uint32(0x80000000))
	f.Fuzz(func(t *testing.T, bits uint64, short uint32) {
		x := math.Float64frombits(bits)
		if b, err := FloatIEEE(x, 8); err == nil {
			got, _ := decode.DecodeFloat(b)
			if got != x {
				t.Fatalf("ieee %v -> %v", x, got)
			}
		}
		if b, err := FloatHFP(x, 8); err == nil {
			got, _ := decode.DecodeFloatHFP(b)
			if got != x {
				t.Fatalf("hfp %v -> %v", x, got)
			}
		} else if !errors.Is(err, ErrOverflow) && !errors.Is(err, ErrNotRepresentable) {
			t.Fatal(err)
		}
		raw := []byte{byte(short >> 24), byte(short >> 16), byte(short >> 8), byte(short)}
		v, _ := decode.DecodeFloatHFP(raw)
		b, err := FloatHFP(v, 4)
		if err != nil {
			if v != 0 && raw[0]&0x7F == 0 {
				return // a denormal-range value with exponent 0 may need normalising past the range
			}
			t.Fatalf("% X (%v): %v", raw, v, err)
		}
		back, _ := decode.DecodeFloatHFP(b)
		if back != v {
			t.Fatalf("short hfp % X: %v -> % X -> %v", raw, v, b, back)
		}
	})
}

// FuzzDecFloatRoundTrip checks that whatever decodes from 16 DECFLOAT bytes
// encodes to bytes that decode to the same string.
func FuzzDecFloatRoundTrip(f *testing.F) {
	f.Add([]byte{0x22, 0x30, 0, 0, 0, 0, 0, 0xD0})
	f.Add([]byte{0x22, 0x08, 0, 0, 0, 0, 0, 0, 0, 0x24, 0xFF, 0x3F, 0xCF, 0xF3, 0xFC, 0xFF})
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) != 8 && len(raw) != 16 {
			return
		}
		s, err := decode.DecodeDecFloat(raw)
		if err != nil {
			return
		}
		b, err := DecFloat(s, len(raw))
		if err != nil {
			t.Fatalf("% X -> %s: %v", raw, s, err)
		}
		back, _ := decode.DecodeDecFloat(b)
		if back != s && !(s == "-0" || strings.HasPrefix(s, "-0") && back == strings.TrimPrefix(s, "-")) {
			t.Fatalf("% X -> %s -> % X -> %s", raw, s, b, back)
		}
	})
}
