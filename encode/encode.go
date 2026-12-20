// Package encode implements the low-level numeric encoders for EBCDIC
// mainframe fields, the inverse of package decode: zoned decimal (USAGE
// DISPLAY), packed decimal (COMP-3, COMP-3U), binary (COMP, COMP-4, COMP-5,
// BINARY, COMP-9) and floating point (COMP-1/COMP-2, IEEE or IBM hexadecimal).
//
// Every numeric encoder takes the *unscaled* integer value, as every decoder in
// package decode returns it: the PICTURE scale (V, P) is the caller's to
// apply, which ParseDecimal and Rescale help with. A value the field cannot
// hold is an error wrapping ErrOverflow or ErrNegativeUnsigned. Nothing here
// truncates, wraps or drops a sign silently.
//
// The functions are written so that, for any value they accept, the matching
// decode function returns exactly that value. They do not promise to
// reproduce arbitrary input bytes: where the decoder reads several byte
// patterns as one value (positive sign nibbles C, F, A and E, say) the encoder
// writes the preferred one, which the options select.
package encode

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/xogtatech/gomainframe/decode"
)

var (
	// ErrOverflow is wrapped by every error for a value with more digits (or a
	// larger magnitude) than the field holds.
	ErrOverflow = errors.New("value does not fit the field")
	// ErrNegativeUnsigned is wrapped by every error for a negative value
	// written to an unsigned field.
	ErrNegativeUnsigned = errors.New("negative value for an unsigned field")
	// ErrNotRepresentable is wrapped by every error for a value the field's
	// format cannot express at all (extra decimal places under the default
	// rounding, a NaN in a float field, an exponent out of range).
	ErrNotRepresentable = errors.New("value not representable in the field")
)

var bigTen = big.NewInt(10)

// pow10 returns 10^n.
func pow10(n int) *big.Int {
	return new(big.Int).Exp(bigTen, big.NewInt(int64(n)), nil)
}

// FitsDigits reports whether |v| has at most digits decimal digits.
func FitsDigits(v *big.Int, digits int) bool {
	if digits <= 18 && v.IsInt64() {
		x := v.Int64()
		if x < 0 {
			if x == math.MinInt64 {
				return false
			}
			x = -x
		}
		return digits >= 19 || x < int64pow10[digits]
	}
	return new(big.Int).Abs(v).Cmp(pow10(digits)) < 0
}

var int64pow10 = func() [19]int64 {
	var t [19]int64
	t[0] = 1
	for i := 1; i < 19; i++ {
		t[i] = t[i-1] * 10
	}
	return t
}()

// checkDigits applies the PICTURE rule shared by zoned and packed fields.
func checkDigits(v *big.Int, digits int, signed bool) error {
	if v.Sign() < 0 && !signed {
		return fmt.Errorf("encode: %s is %w", v, ErrNegativeUnsigned)
	}
	if !FitsDigits(v, digits) {
		return fmt.Errorf("encode: %s has more than %d digits: %w", v, digits, ErrOverflow)
	}
	return nil
}

// digitsOf writes the decimal digits of |v|, zero-padded on the left, into
// out (len(out) digits). The caller has checked that they fit.
func digitsOf(v *big.Int, out []byte) {
	s := new(big.Int).Abs(v).String()
	pad := len(out) - len(s)
	for i := range out {
		if i < pad {
			out[i] = 0
		} else {
			out[i] = s[i-pad] - '0'
		}
	}
}

// ZonedSigns chooses the sign zones written for zoned decimal. The zero value
// is IBM's preferred form: C for a positive signed value, D for a negative
// one, F on an unsigned field.
type ZonedSigns struct {
	// Positive is the zone nibble of the sign byte of a positive (or zero)
	// signed value: 0xC (the default when zero) or 0xF.
	Positive byte
	// Unsigned is the zone nibble of an unsigned field's last byte: 0xF (the
	// default when zero) or 0xC.
	Unsigned byte
	// ASCIIMicroFocus selects the Micro Focus / GnuCOBOL convention for an
	// ASCII-family file: a positive sign position is a plain digit and a
	// negative one is 'p'-'y'. Without it an ASCII file gets the IBM
	// card-punch letters: '{' and 'A'-'I' positive (or a plain digit when
	// Positive is 0xF), '}' and 'J'-'R' negative.
	ASCIIMicroFocus bool
}

func (s ZonedSigns) positive() byte {
	if s.Positive == 0 {
		return 0xC
	}
	return s.Positive
}

func (s ZonedSigns) unsigned() byte {
	if s.Unsigned == 0 {
		return 0xF
	}
	return s.Unsigned
}

func (s ZonedSigns) validate() error {
	if p := s.positive(); p != 0xC && p != 0xF {
		return fmt.Errorf("encode: positive zoned sign 0x%X (want 0xC or 0xF)", p)
	}
	if u := s.unsigned(); u != 0xC && u != 0xF {
		return fmt.Errorf("encode: unsigned zoned sign 0x%X (want 0xF or 0xC)", u)
	}
	return nil
}

// Zoned encodes a zoned-decimal (USAGE DISPLAY numeric) field of digits bytes.
// The sign, when signed, is overpunched into the zone of the last byte, or the
// first with signLeading. It is the inverse of decode.DecodeZonedCharset.
func Zoned(v *big.Int, digits int, signed, signLeading bool, cs decode.Charset, signs ZonedSigns) ([]byte, error) {
	if digits <= 0 {
		return nil, fmt.Errorf("encode: zoned field needs at least one digit")
	}
	if err := signs.validate(); err != nil {
		return nil, err
	}
	if err := checkDigits(v, digits, signed); err != nil {
		return nil, err
	}
	out := make([]byte, digits)
	digitsOf(v, out)
	signIdx := digits - 1
	if signLeading {
		signIdx = 0
	}
	switch cs {
	case decode.EBCDIC:
		for i := range out {
			out[i] |= 0xF0
		}
		zone := signs.unsigned()
		if signed {
			zone = signs.positive()
			if v.Sign() < 0 {
				zone = 0xD
			}
		}
		out[signIdx] = zone<<4 | out[signIdx]&0x0F
	case decode.ASCII:
		d := out[signIdx]
		for i := range out {
			out[i] |= 0x30
		}
		if signed {
			out[signIdx] = asciiSign(d, v.Sign() < 0, signs)
		}
	default:
		return nil, fmt.Errorf("encode: unknown zoned charset %d", uint8(cs))
	}
	return out, nil
}

// asciiSign returns the ASCII sign-position byte for digit d.
func asciiSign(d byte, neg bool, s ZonedSigns) byte {
	switch {
	case s.ASCIIMicroFocus && neg:
		return 'p' + d
	case s.ASCIIMicroFocus:
		return '0' + d
	case neg && d == 0:
		return '}'
	case neg:
		return 'J' + d - 1
	case s.positive() == 0xF:
		return '0' + d
	case d == 0:
		return '{'
	default:
		return 'A' + d - 1
	}
}

// ZonedSeparate encodes a SIGN SEPARATE zoned field: digits plain zoned digits
// and one sign character ('+' or '-' of the charset) before them with
// signLeading, after them otherwise. The result is digits+1 bytes. It is the
// inverse of decode.DecodeZonedSeparateCharset.
func ZonedSeparate(v *big.Int, digits int, signLeading bool, cs decode.Charset) ([]byte, error) {
	var plus, minus, zone byte
	switch cs {
	case decode.EBCDIC:
		plus, minus, zone = 0x4E, 0x60, 0xF0
	case decode.ASCII:
		plus, minus, zone = '+', '-', 0x30
	default:
		return nil, fmt.Errorf("encode: unknown zoned charset %d", uint8(cs))
	}
	if digits <= 0 {
		return nil, fmt.Errorf("encode: zoned field needs at least one digit")
	}
	if err := checkDigits(v, digits, true); err != nil {
		return nil, err
	}
	ds := make([]byte, digits)
	digitsOf(v, ds)
	for i := range ds {
		ds[i] |= zone
	}
	sign := plus
	if v.Sign() < 0 {
		sign = minus
	}
	if signLeading {
		return append([]byte{sign}, ds...), nil
	}
	return append(ds, sign), nil
}

// PackedSigns chooses the sign nibbles written for packed decimal. The zero
// value is IBM's preferred form: C positive, D negative, F unsigned.
type PackedSigns struct {
	// Positive is the sign nibble of a positive (or zero) value in a signed
	// field: 0xC (the default when zero) or 0xF.
	Positive byte
	// Unsigned is the sign nibble of an unsigned field: 0xF (the default when
	// zero) or 0xC.
	Unsigned byte
}

// Packed encodes a COMP-3 field declared with digits digit positions: the
// result is digits/2+1 bytes, the digits right-aligned in every nibble but the
// last, which holds the sign. An even digit count leaves the first nibble
// zero. It is the inverse of decode.DecodePacked.
func Packed(v *big.Int, digits int, signed bool, signs PackedSigns) ([]byte, error) {
	pos, uns := signs.Positive, signs.Unsigned
	if pos == 0 {
		pos = 0xC
	}
	if uns == 0 {
		uns = 0xF
	}
	if (pos != 0xC && pos != 0xF) || (uns != 0xC && uns != 0xF) {
		return nil, fmt.Errorf("encode: packed signs 0x%X/0x%X (want C or F)", pos, uns)
	}
	if digits <= 0 {
		return nil, fmt.Errorf("encode: packed field needs at least one digit")
	}
	if err := checkDigits(v, digits, signed); err != nil {
		return nil, err
	}
	width := digits/2 + 1
	nib := make([]byte, 2*width-1)
	digitsOf(v, nib)
	sign := uns
	if signed {
		sign = pos
		if v.Sign() < 0 {
			sign = 0xD
		}
	}
	nib = append(nib, sign)
	return packNibbles(nib), nil
}

// PackedUnsigned encodes a COMP-3U field: no sign nibble, two digits per byte,
// (digits+1)/2 bytes. It is the inverse of decode.DecodePackedUnsigned.
func PackedUnsigned(v *big.Int, digits int) ([]byte, error) {
	if digits <= 0 {
		return nil, fmt.Errorf("encode: packed field needs at least one digit")
	}
	if err := checkDigits(v, digits, false); err != nil {
		return nil, err
	}
	width := (digits + 1) / 2
	nib := make([]byte, 2*width)
	digitsOf(v, nib)
	return packNibbles(nib), nil
}

func packNibbles(nib []byte) []byte {
	out := make([]byte, len(nib)/2)
	for i := range out {
		out[i] = nib[2*i]<<4 | nib[2*i+1]
	}
	return out
}

// Binary encodes a two's-complement (signed) or unsigned integer of width
// bytes, big-endian unless bigEndian is false (COMP-9). Only the storage width
// is checked here; the PICTURE-digit limit that TRUNC(STD) applies to COMP and
// COMP-4 is the caller's (FitsDigits). It is the inverse of
// decode.DecodeBinaryEndian.
func Binary(v *big.Int, width int, signed, bigEndian bool) ([]byte, error) {
	if width <= 0 {
		return nil, fmt.Errorf("encode: binary field needs a positive width")
	}
	bits := uint(8 * width)
	if v.Sign() < 0 && !signed {
		return nil, fmt.Errorf("encode: %s is %w", v, ErrNegativeUnsigned)
	}
	var lo, hi *big.Int
	if signed {
		half := new(big.Int).Lsh(big.NewInt(1), bits-1)
		lo, hi = new(big.Int).Neg(half), new(big.Int).Sub(half, big.NewInt(1))
	} else {
		lo, hi = big.NewInt(0), new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), bits), big.NewInt(1))
	}
	if v.Cmp(lo) < 0 || v.Cmp(hi) > 0 {
		return nil, fmt.Errorf("encode: %s does not fit a %d-byte %s binary field (range %s..%s): %w",
			v, width, map[bool]string{true: "signed", false: "unsigned"}[signed], lo, hi, ErrOverflow)
	}
	u := v
	if v.Sign() < 0 {
		u = new(big.Int).Add(v, new(big.Int).Lsh(big.NewInt(1), bits))
	}
	out := make([]byte, width)
	u.FillBytes(out)
	if !bigEndian {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}

// FloatIEEE encodes a COMP-1 (width 4) or COMP-2 (width 8) field as IEEE-754
// big-endian. A float64 is rounded to the nearest float32 for COMP-1, which is
// the precision the field has. NaN and infinities, and a value too large for
// a float32, are errors. It is the inverse of decode.DecodeFloat.
func FloatIEEE(f float64, width int) ([]byte, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, fmt.Errorf("encode: %v: %w", f, ErrNotRepresentable)
	}
	switch width {
	case 4:
		g := float32(f)
		if math.IsInf(float64(g), 0) {
			return nil, fmt.Errorf("encode: %v exceeds the COMP-1 range: %w", f, ErrOverflow)
		}
		out := make([]byte, 4)
		binary.BigEndian.PutUint32(out, math.Float32bits(g))
		return out, nil
	case 8:
		out := make([]byte, 8)
		binary.BigEndian.PutUint64(out, math.Float64bits(f))
		return out, nil
	}
	return nil, fmt.Errorf("encode: unexpected float width %d (want 4 or 8)", width)
}

// FloatHFP encodes IBM System/360 hexadecimal floating point, normalised:
// width 4 (short, 6 hex fraction digits, rounded to nearest-even) or width 8
// (long, 14 hex digits, which hold every float64 exactly). Zero keeps its
// sign. A value outside the HFP exponent range, NaN and infinities are
// errors. It is the inverse of decode.DecodeFloatHFP.
func FloatHFP(f float64, width int) ([]byte, error) {
	var n int
	switch width {
	case 4:
		n = 6
	case 8:
		n = 14
	default:
		return nil, fmt.Errorf("encode: unexpected HFP width %d (want 4 or 8)", width)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, fmt.Errorf("encode: %v: %w", f, ErrNotRepresentable)
	}
	out := make([]byte, width)
	var sign byte
	if math.Signbit(f) {
		sign = 0x80
	}
	a := math.Abs(f)
	if a == 0 {
		out[0] = sign
		return out, nil
	}
	m, x := math.Frexp(a) // a = m * 2^x, m in [0.5, 1)
	e := x / 4
	if x > 0 && x%4 != 0 {
		e++ // ceil(x/4)
	}
	if x <= 0 {
		e = -((-x) / 4) // ceil for non-positive x
	}
	// frac = m * 2^(x-4e), in [1/16, 1); scaled to 4n bits.
	scaled := math.Ldexp(m, x-4*e+4*n)
	fr := uint64(math.RoundToEven(scaled))
	if fr >= uint64(1)<<(4*n) { // rounding carried into a new hex digit
		fr >>= 4
		e++
	}
	ex := e + 64
	if ex > 127 {
		return nil, fmt.Errorf("encode: %v exceeds the HFP range: %w", f, ErrOverflow)
	}
	if ex < 0 {
		return nil, fmt.Errorf("encode: %v is below the smallest normalised HFP value: %w", f, ErrNotRepresentable)
	}
	if width == 4 {
		binary.BigEndian.PutUint32(out, uint32(fr)) // #nosec G115 -- width 4 is short HFP (n = 6 hex digits) and the carry check above keeps fr < 1<<24
	} else {
		binary.BigEndian.PutUint64(out, fr)
	}
	out[0] = sign | byte(ex)
	return out, nil
}

// ExplicitPoint encodes a numeric DISPLAY field that stores a literal decimal
// point, such as PIC S9(3).99: digits-scale integer digits, the point, then
// scale fraction digits, zero-filled and right-justified — the first of the
// two shapes decode.DecodeExplicitPoint reads. A negative value is
// overpunched (zone D) on the last digit; that has no ASCII equivalent the
// decoder reads back, so a negative value in an ASCII file is an error.
func ExplicitPoint(unscaled *big.Int, digits, scale int, signed bool, cs decode.Charset) ([]byte, error) {
	if digits <= 0 || scale < 0 || scale > digits {
		return nil, fmt.Errorf("encode: explicit-point field with %d digits and scale %d", digits, scale)
	}
	if err := checkDigits(unscaled, digits, signed); err != nil {
		return nil, err
	}
	ds := make([]byte, digits)
	digitsOf(unscaled, ds)
	zone, point := byte(0xF0), byte(0x4B)
	if cs == decode.ASCII {
		zone, point = 0x30, '.'
		if unscaled.Sign() < 0 {
			return nil, fmt.Errorf("encode: a negative explicit-point value has no ASCII form the decoder reads: %w", ErrNotRepresentable)
		}
	}
	out := make([]byte, 0, digits+1)
	for i, d := range ds {
		if i == digits-scale {
			out = append(out, point)
		}
		out = append(out, zone|d)
	}
	if scale == 0 {
		out = append(out, point) // "PIC 9(3)." ends in its point
		if unscaled.Sign() < 0 {
			return nil, fmt.Errorf("encode: a negative value cannot be overpunched when the field ends in its point: %w", ErrNotRepresentable)
		}
	}
	if unscaled.Sign() < 0 {
		out[len(out)-1] = 0xD0 | out[len(out)-1]&0x0F
	}
	return out, nil
}

// Rounding says what Rescale does with decimal places the field has no room
// for.
type Rounding int

// The rounding modes. RoundError, the zero value, refuses to drop a non-zero
// digit: writing 12.345 into PIC 9V99 is an error unless the caller chose how
// to lose the 5.
const (
	RoundError    Rounding = iota // a non-zero dropped digit is ErrNotRepresentable
	RoundHalfUp                   // ties away from zero (COBOL ROUNDED)
	RoundHalfEven                 // ties to even (banker's rounding)
	RoundTruncate                 // drop the digits (toward zero; COBOL without ROUNDED)
)

// ParseRounding reads a rounding name: "error" (or ""), "half-up",
// "half-even" or "truncate".
func ParseRounding(s string) (Rounding, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "error":
		return RoundError, nil
	case "half-up", "half_up", "halfup":
		return RoundHalfUp, nil
	case "half-even", "half_even", "halfeven", "bankers":
		return RoundHalfEven, nil
	case "truncate", "down":
		return RoundTruncate, nil
	}
	return 0, fmt.Errorf("encode: unknown rounding %q (want error, half-up, half-even or truncate)", s)
}

// maxDigitsParsed bounds the digits and exponent ParseDecimal accepts. It
// is above the longest plain rendering of a DECFLOAT(34), whose exponent runs
// to 6,111, so every value the decoder produces parses.
const maxDigitsParsed = 8192

// ParseDecimal reads a decimal number — optional sign, digits with an optional
// point, optional exponent — as an unscaled integer and the number of decimal
// places it carries: "-12.50" is (-1250, 2), "1e3" is (1, -3). Surrounding
// spaces are ignored; anything else is an error.
func ParseDecimal(s string) (*big.Int, int, error) {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil, 0, fmt.Errorf("encode: empty number")
	}
	exp := 0
	if i := strings.IndexAny(t, "eE"); i >= 0 {
		e, err := strconv.Atoi(strings.TrimPrefix(t[i+1:], "+"))
		if err != nil || e > maxDigitsParsed || e < -maxDigitsParsed || strings.HasPrefix(t[i+1:], "+-") {
			return nil, 0, fmt.Errorf("encode: bad exponent in %q", s)
		}
		exp = e
		t = t[:i]
	}
	neg := false
	switch {
	case strings.HasPrefix(t, "-"):
		neg, t = true, t[1:]
	case strings.HasPrefix(t, "+"):
		t = t[1:]
	}
	intPart, frac, hasPoint := strings.Cut(t, ".")
	if intPart == "" && frac == "" || hasPoint && strings.Contains(frac, ".") {
		return nil, 0, fmt.Errorf("encode: %q is not a number", s)
	}
	digits := intPart + frac
	for _, c := range digits {
		if c < '0' || c > '9' {
			return nil, 0, fmt.Errorf("encode: %q is not a number", s)
		}
	}
	if len(digits) > maxDigitsParsed {
		return nil, 0, fmt.Errorf("encode: %q has too many digits", s[:32])
	}
	v, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return nil, 0, fmt.Errorf("encode: %q is not a number", s)
	}
	if neg {
		v.Neg(v)
	}
	return v, len(frac) - exp, nil
}

// Rescale changes the scale of an unscaled value: Rescale(1250, 2, 3, _) is
// 12500. Lowering the scale drops digits, which mode governs.
func Rescale(v *big.Int, from, to int, mode Rounding) (*big.Int, error) {
	if to >= from {
		if to-from > 4096 {
			return nil, fmt.Errorf("encode: scale change %d is too large: %w", to-from, ErrOverflow)
		}
		return new(big.Int).Mul(v, pow10(to-from)), nil
	}
	if from-to > 4096 {
		return nil, fmt.Errorf("encode: scale change %d is too large: %w", from-to, ErrNotRepresentable)
	}
	div := pow10(from - to)
	q, r := new(big.Int).QuoRem(v, div, new(big.Int))
	if r.Sign() == 0 {
		return q, nil
	}
	switch mode {
	case RoundTruncate:
		return q, nil
	case RoundHalfUp, RoundHalfEven:
		twice := new(big.Int).Mul(new(big.Int).Abs(r), big.NewInt(2))
		c := twice.Cmp(div)
		up := c > 0 || (c == 0 && (mode == RoundHalfUp || q.Bit(0) == 1))
		if up {
			if v.Sign() < 0 {
				q.Sub(q, big.NewInt(1))
			} else {
				q.Add(q, big.NewInt(1))
			}
		}
		return q, nil
	}
	return nil, fmt.Errorf("encode: %s has more than %d decimal places: %w", formatScaled(v, from), to, ErrNotRepresentable)
}

func formatScaled(v *big.Int, scale int) string {
	if scale <= 0 {
		return new(big.Int).Mul(v, pow10(-scale)).String()
	}
	s := new(big.Int).Abs(v).String()
	if len(s) <= scale {
		s = strings.Repeat("0", scale-len(s)+1) + s
	}
	s = s[:len(s)-scale] + "." + s[len(s)-scale:]
	if v.Sign() < 0 {
		s = "-" + s
	}
	return s
}
