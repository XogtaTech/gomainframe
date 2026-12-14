package encode

import (
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/xogtatech/gomainframe/decode"
)

// DecFloat encodes a decimal string as an IBM DECFLOAT — IEEE 754-2008
// decimal floating point in Densely Packed Decimal — of width 8 (DECFLOAT(16),
// decimal64) or 16 (DECFLOAT(34), decimal128), big-endian. It accepts what
// decode.DecodeDecFloat returns: a plain decimal, "Infinity", "-Infinity" or
// "NaN".
//
// The exponent written is the number of decimal places the string carries,
// so "1.50" keeps its quantum (150E-2), and "12000" is written as 12000E0. A
// value with more significant digits than the format holds is an error, as is
// an exponent beyond the format's range.
func DecFloat(s string, width int) ([]byte, error) {
	var declets, ecbits, bias int
	switch width {
	case 8:
		declets, ecbits, bias = 5, 8, 398
	case 16:
		declets, ecbits, bias = 11, 12, 6176
	default:
		return nil, fmt.Errorf("encode: DECFLOAT must be 8 or 16 bytes, got %d", width)
	}
	precision := 1 + declets*3
	out := make([]byte, width)
	nbits := width * 8
	t := strings.TrimSpace(s)
	switch strings.ToLower(t) {
	case "nan":
		out[0] = 0x7C // combination 11111
		return out, nil
	case "infinity", "+infinity", "inf":
		out[0] = 0x78 // combination 11110
		return out, nil
	case "-infinity", "-inf":
		out[0] = 0xF8
		return out, nil
	}
	coef, scale, err := ParseDecimal(t)
	if err != nil {
		return nil, err
	}
	neg := coef.Sign() < 0 || strings.HasPrefix(t, "-")
	coef.Abs(coef)
	exp := -scale
	maxE := 3<<ecbits - 1 // biased exponent range 0 .. 3*2^ecbits-1
	digits := coef.String()
	// Too many digits: drop trailing zeros into the exponent.
	for len(digits) > precision && strings.HasSuffix(digits, "0") {
		digits, exp = digits[:len(digits)-1], exp+1
	}
	if len(digits) > precision {
		return nil, fmt.Errorf("encode: %s has more than the %d significant digits of DECFLOAT(%d): %w", s, precision, precision, ErrNotRepresentable)
	}
	// Exponent too small: drop trailing zeros; too large: append them.
	for exp+bias < 0 && len(digits) > 1 && strings.HasSuffix(digits, "0") {
		digits, exp = digits[:len(digits)-1], exp+1
	}
	for exp+bias > maxE && len(digits) < precision && digits != "0" {
		digits, exp = digits+"0", exp-1
	}
	if digits == "0" {
		if exp+bias < 0 {
			exp = -bias
		}
		if exp+bias > maxE {
			exp = maxE - bias
		}
	}
	if exp+bias < 0 || exp+bias > maxE {
		return nil, fmt.Errorf("encode: %s is outside the DECFLOAT(%d) exponent range: %w", s, precision, ErrOverflow)
	}
	digits = strings.Repeat("0", precision-len(digits)) + digits
	e := exp + bias
	msd := int(digits[0] - '0')
	emsb := e >> ecbits
	var combo int
	if msd < 8 {
		combo = emsb<<3 | msd
	} else {
		combo = 0x18 | emsb<<1 | msd&1
	}
	if neg {
		out[0] = 0x80
	}
	setBits(out, nbits-6, 5, combo)
	setBits(out, nbits-6-ecbits, ecbits, e&(1<<ecbits-1))
	base := nbits - 6 - ecbits - declets*10
	tbl := dpdTable()
	for i := 0; i < declets; i++ {
		g := digits[1+3*i : 4+3*i]
		v := int(g[0]-'0')*100 + int(g[1]-'0')*10 + int(g[2]-'0')
		setBits(out, base+(declets-1-i)*10, 10, int(tbl[v]))
	}
	return out, nil
}

// setBits writes the low n bits of v at bit position pos (0 = least
// significant bit of the last byte), the inverse of decode's bitsAt.
func setBits(raw []byte, pos, n, v int) {
	for i := 0; i < n; i++ {
		bit := pos + i
		idx := len(raw) - 1 - bit/8
		mask := byte(1) << uint(bit%8)
		if v>>uint(i)&1 == 1 {
			raw[idx] |= mask
		} else {
			raw[idx] &^= mask
		}
	}
}

var (
	dpdOnce sync.Once
	dpdEnc  [1000]uint16
)

// dpdTable maps 0..999 to its canonical declet. It is built by running the
// decoder's own expansion over every 10-bit code and keeping, for each value,
// the lowest code: the 24 non-canonical codes differ from a canonical one
// only in bits the expansion ignores, which are 0 in the canonical form.
func dpdTable() *[1000]uint16 {
	dpdOnce.Do(func() {
		seen := [1000]bool{}
		for d := 0; d < 1024; d++ {
			v := declet(d)
			if !seen[v] {
				seen[v], dpdEnc[v] = true, uint16(d)
			}
		}
	})
	return &dpdEnc
}

// declet expands a 10-bit DPD code to its value by decoding a decimal64 that
// holds it as its only non-zero declet with exponent 0.
func declet(d int) int {
	raw := make([]byte, 8)
	// biased exponent 398 = 0b01_10001110: emsb 01, continuation 0x8E.
	setBits(raw, 64-6, 5, 1<<3)
	setBits(raw, 64-6-8, 8, 398&0xFF)
	setBits(raw, 0, 10, d)
	s, _ := decode.DecodeDecFloat(raw)
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return 0
	}
	return int(v.Int64())
}
