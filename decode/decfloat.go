package decode

import (
	"fmt"
	"strings"
)

// DecodeDecFloat decodes an IBM DB2 DECFLOAT value — IEEE 754-2008 decimal
// floating point in Densely Packed Decimal (DPD) encoding — to a normalized
// decimal string. 8 bytes is DECFLOAT(16) (decimal64); 16 bytes is DECFLOAT(34)
// (decimal128). Bytes are big-endian (DB2 z/OS and AIX). Non-finite values
// return "Infinity" / "-Infinity" / "NaN".
//
// A string is returned rather than a float because DECFLOAT carries up to 34
// significant digits and a wide exponent — well beyond float64/int64.
func DecodeDecFloat(raw []byte) (string, error) {
	var declets, ecbits, bias int
	switch len(raw) {
	case 8:
		declets, ecbits, bias = 5, 8, 398
	case 16:
		declets, ecbits, bias = 11, 12, 6176
	default:
		return "", fmt.Errorf("decode: DECFLOAT must be 8 or 16 bytes, got %d", len(raw))
	}
	precision := 1 + declets*3 // 16 for decimal64, 34 for decimal128
	nbits := len(raw) * 8

	sign := raw[0] >> 7
	combo := (raw[0] >> 2) & 0x1F // top bit is sign, next 5 are the combination field
	g0 := (combo >> 4) & 1
	g1 := (combo >> 3) & 1
	g2 := (combo >> 2) & 1
	g3 := (combo >> 1) & 1
	g4 := combo & 1

	var msd, emsb int
	if g0 == 1 && g1 == 1 {
		if g2 == 1 && g3 == 1 {
			if g4 == 1 {
				return "NaN", nil
			}
			if sign == 1 {
				return "-Infinity", nil
			}
			return "Infinity", nil
		}
		msd = 8 | int(g4)
		emsb = int(g2)<<1 | int(g3)
	} else {
		msd = int(g2)<<2 | int(g3)<<1 | int(g4)
		emsb = int(g0)<<1 | int(g1)
	}

	// Exponent continuation follows the 6 leading bits (sign + combination).
	expCont := bitsAt(raw, nbits-6-ecbits, ecbits)
	exp := (emsb<<ecbits | expCont) - bias

	// Coefficient: leading digit then the declets (3 digits each).
	var b strings.Builder
	b.WriteByte(byte('0' + msd)) // #nosec G115 -- msd is 8|g4 or a 3-bit field from the combination bits above, so 0-9
	base := nbits - 6 - ecbits - declets*10
	for i := 0; i < declets; i++ {
		d := bitsAt(raw, base+(declets-1-i)*10, 10)
		d2, d1, d0 := dpd2bcd(uint16(d)) // #nosec G115 -- bitsAt reads exactly 10 bits, so d < 1024
		// dpd2bcd maps every 10-bit declet, canonical or not, to three digits
		// 0-9 (TestDPDDigitsInRange checks all 1024), so these bytes are '0'-'9'.
		b.WriteByte(byte('0' + d2)) // #nosec G115 -- hundreds digit of the declet, 0-9 (see above)
		b.WriteByte(byte('0' + d1)) // #nosec G115 -- tens digit of the declet, 0-9 (see above)
		b.WriteByte(byte('0' + d0)) // #nosec G115 -- units digit of the declet, 0-9 (see above)
	}
	return formatDecFloat(sign == 1, b.String(), exp, precision), nil
}

// bitsAt extracts n bits from a big-endian byte slice starting at bit position
// pos (0 = least-significant bit of the last byte).
func bitsAt(raw []byte, pos, n int) int {
	v := 0
	for i := 0; i < n; i++ {
		bit := pos + i
		byteIdx := len(raw) - 1 - bit/8
		if byteIdx < 0 || byteIdx >= len(raw) {
			continue
		}
		b := (raw[byteIdx] >> uint(bit%8)) & 1
		v |= int(b) << uint(i)
	}
	return v
}

// dpd2bcd expands one 10-bit DPD declet into three decimal digits, using the
// Boolean expansion from Cowlishaw's Densely Packed Decimal reference.
func dpd2bcd(D uint16) (d2, d1, d0 int) {
	p := int((D >> 9) & 1)
	q := int((D >> 8) & 1)
	r := int((D >> 7) & 1)
	s := int((D >> 6) & 1)
	t := int((D >> 5) & 1)
	u := int((D >> 4) & 1)
	v := int((D >> 3) & 1)
	w := int((D >> 2) & 1)
	x := int((D >> 1) & 1)
	y := int(D & 1)
	n := func(z int) int { return z ^ 1 }
	or := func(vals ...int) int {
		for _, z := range vals {
			if z == 1 {
				return 1
			}
		}
		return 0
	}
	and := func(vals ...int) int {
		for _, z := range vals {
			if z == 0 {
				return 0
			}
		}
		return 1
	}
	a := and(v, w, or(n(s), t, n(x)))
	b := and(p, or(n(v), n(w), and(s, n(t), x)))
	c := and(q, or(n(v), n(w), and(s, n(t), x)))
	d := r
	e := and(v, or(and(n(w), x), and(n(t), x), and(s, x)))
	f := or(and(s, or(n(v), n(x))), and(p, n(s), t, v, w, x))
	g := or(and(t, or(n(v), n(x))), and(q, n(s), t, w))
	h := u
	i := and(v, or(and(n(w), n(x)), and(w, x, or(s, t))))
	j := or(and(n(v), w), and(s, v, n(w), x), and(p, w, or(n(x), and(n(s), n(t)))))
	k := or(and(n(v), x), and(t, n(w), x), and(q, v, w, or(n(x), and(n(s), n(t)))))
	m := y
	d2 = a<<3 | b<<2 | c<<1 | d
	d1 = e<<3 | f<<2 | g<<1 | h
	d0 = i<<3 | j<<2 | k<<1 | m
	return d2, d1, d0
}

// formatDecFloat renders coefficient digits × 10^exp as a plain decimal string.
//
// A zero coefficient still carries an exponent (the DECFLOAT "quantum"), which
// is preserved as trailing fractional zeros so that a stored 0.00 round-trips as
// "0.00". That is only meaningful while the quantum is within the format's
// precision: an all-bits-zero cell encodes 0E-398, whose literal rendering would
// be a 400-character string. Outside the precision — or for a positive exponent,
// where trailing zeros would fabricate significant digits — a zero coefficient
// collapses to "0".
func formatDecFloat(neg bool, digits string, exp, precision int) string {
	d := strings.TrimLeft(digits, "0")
	if d == "" {
		if exp > 0 || exp < -precision {
			return "0"
		}
		d = "0"
	}
	var out string
	if exp >= 0 {
		out = d + strings.Repeat("0", exp)
	} else {
		f := -exp
		if len(d) > f {
			out = d[:len(d)-f] + "." + d[len(d)-f:]
		} else {
			out = "0." + strings.Repeat("0", f-len(d)) + d
		}
	}
	if neg && strings.IndexFunc(out, func(r rune) bool { return r >= '1' && r <= '9' }) >= 0 {
		out = "-" + out
	}
	return out
}
