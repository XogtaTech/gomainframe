// Package decode implements the low-level numeric decoders for EBCDIC
// mainframe fields: zoned decimal (USAGE DISPLAY), packed decimal (COMP-3),
// binary (COMP/COMP-4/BINARY) and native floating point (COMP-1/COMP-2).
//
// These functions operate on raw bytes only and have no dependency beyond the
// standard library, which keeps the arithmetic core independently testable.
// Every numeric decoder returns the *unscaled* integer value as a *big.Int;
// the caller is responsible for applying the PICTURE scale (the V position).
package decode

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
)

// DecodeZoned decodes a zoned-decimal (USAGE DISPLAY numeric) field. raw holds
// exactly one byte per digit. When signed, the sign lives in the zone (high)
// nibble of the trailing byte, or the leading byte when signLeading is set:
// a high nibble of 0xD (or 0xB) means negative; 0xC/0xF mean positive.
// The digit value is always the low nibble, so overpunch sign bytes such as
// EBCDIC '{' 'A'..'I' (positive) and '}' 'J'..'R' (negative) decode correctly.
func DecodeZoned(raw []byte, signed, signLeading bool) (*big.Int, error) {
	return DecodeZonedStrict(raw, signed, signLeading, false)
}

// DecodeZonedStrict is DecodeZoned with strict_sign_overpunch: when strict is
// set and the field is unsigned, a sign/overpunch zone (trailing high nibble
// other than 0xF) is rejected rather than silently accepted.
//
// Regardless of strict, a byte whose digit (low) nibble is not 0-9 is rejected:
// such a byte cannot be a zoned digit under any code page, so accepting it would
// silently yield a wrong number. strict additionally requires the zone (high)
// nibble of every non-sign byte to be 0xF, which is what rejects EBCDIC text
// that happens to have digit-valued low nibbles (e.g. "ABC" -> 123).
//
// It assumes EBCDIC, strict or not. For a field in an ASCII-family file use
// DecodeZonedCharset, which reads the ASCII overpunch table and whose strict
// check expects ASCII digits.
func DecodeZonedStrict(raw []byte, signed, signLeading, strict bool) (*big.Int, error) {
	if len(raw) == 0 {
		return nil, errors.New("decode: empty zoned field")
	}
	if strict && !signed {
		hi := (signByte(raw, signLeading) >> 4) & 0x0F
		if hi != 0x0F {
			return nil, fmt.Errorf("decode: unexpected sign overpunch (zone 0x%X) on unsigned field", hi)
		}
	}
	signIdx := len(raw) - 1
	if signLeading {
		signIdx = 0
	}
	// int64 while the digits fit, as in DecodePacked: one byte is one digit
	// here, so a field of 18 bytes or fewer cannot overflow.
	if len(raw) <= 18 {
		var acc int64
		for i, b := range raw {
			if d := b & 0x0F; d > 9 {
				return nil, fmt.Errorf("decode: invalid zoned digit nibble 0x%X at byte %d", d, i)
			}
			if strict && i != signIdx {
				if hi := (b >> 4) & 0x0F; hi != 0x0F {
					return nil, fmt.Errorf("decode: invalid zone nibble 0x%X at byte %d (want 0xF)", hi, i)
				}
			}
			acc = acc*10 + int64(b&0x0F)
		}
		if signed && isNegativeZone(signByte(raw, signLeading)) {
			acc = -acc
		}
		return big.NewInt(acc), nil
	}

	v := new(big.Int)
	ten := big.NewInt(10)
	for i, b := range raw {
		if d := b & 0x0F; d > 9 {
			return nil, fmt.Errorf("decode: invalid zoned digit nibble 0x%X at byte %d", d, i)
		}
		if strict && i != signIdx {
			if hi := (b >> 4) & 0x0F; hi != 0x0F {
				return nil, fmt.Errorf("decode: invalid zone nibble 0x%X at byte %d (want 0xF)", hi, i)
			}
		}
		v.Mul(v, ten)
		v.Add(v, big.NewInt(int64(b&0x0F)))
	}
	if signed && isNegativeZone(signByte(raw, signLeading)) {
		v.Neg(v)
	}
	return v, nil
}

// Charset names the character set a zoned-decimal field's bytes are written
// in. It decides which bytes strict checking accepts, how an overpunched sign
// position is read (an EBCDIC zone, or the ASCII overpunch table), and which
// bytes are a SIGN SEPARATE '+' and '-'. The zero value is EBCDIC, which is
// what DecodeZonedStrict and DecodeZonedSeparate assume.
type Charset uint8

const (
	// EBCDIC digits are 0xF0-0xF9; a sign overpunch changes the zone (high)
	// nibble, 0xC/0xF positive and 0xD/0xB negative.
	EBCDIC Charset = iota
	// ASCII covers US-ASCII and its 8-bit supersets (ISO-8859-1,
	// Windows-1252): digits are '0'-'9' (0x30-0x39).
	ASCII
)

// String returns "ebcdic" or "ascii".
func (c Charset) String() string {
	switch c {
	case EBCDIC:
		return "ebcdic"
	case ASCII:
		return "ascii"
	}
	return fmt.Sprintf("Charset(%d)", uint8(c))
}

// DecodeZonedCharset is DecodeZonedStrict for a field written in charset cs.
//
// With cs == EBCDIC it is exactly DecodeZonedStrict(raw, signed, signLeading,
// strict): same value, same error.
//
// With cs == ASCII the sign position (the last byte, or the first with
// signLeading) is read with the ASCII overpunch table rather than an EBCDIC
// zone:
//
//	'0'-'9'  +0 to +9   (an unsigned digit, or a positive value)
//	'{'      +0
//	'A'-'I'  +1 to +9
//	'}'      -0
//	'J'-'R'  -1 to -9
//	'p'-'y'  -0 to -9   (Micro Focus SIGN"ASCII", its default, and GnuCOBOL)
//
// On an unsigned field the digit is taken and the sign ignored, as the EBCDIC
// lenient decode ignores an unsigned field's zone. Every other byte, in any
// position, is read as DecodeZonedStrict reads it (the digit from the low
// nibble), so nothing outside the table changes.
//
// With strict set, ASCII bytes are checked first and then decoded as above, so
// strict never reads a value differently from the lenient decode; it only
// errors. Strict ASCII accepts:
//
//   - every byte other than the sign position: '0'-'9' only;
//   - an unsigned field's sign position: '0'-'9' only (no overpunch);
//   - a signed field's sign position: any byte of the table above.
//
// An unknown cs is an error.
func DecodeZonedCharset(raw []byte, signed, signLeading, strict bool, cs Charset) (*big.Int, error) {
	switch cs {
	case EBCDIC:
		return DecodeZonedStrict(raw, signed, signLeading, strict)
	case ASCII:
	default:
		return nil, fmt.Errorf("decode: unknown zoned charset %d", uint8(cs))
	}
	if len(raw) == 0 {
		return nil, errors.New("decode: empty zoned field")
	}
	signIdx := len(raw) - 1
	if signLeading {
		signIdx = 0
	}
	if strict {
		for i, b := range raw {
			if b >= '0' && b <= '9' {
				continue
			}
			if i == signIdx {
				if !signed {
					return nil, fmt.Errorf("decode: unexpected sign overpunch (byte 0x%02X) on unsigned ASCII field", b)
				}
				if _, _, ok := asciiOverpunch(b); ok {
					continue
				}
				return nil, fmt.Errorf("decode: invalid ASCII sign byte 0x%02X at byte %d (strict accepts '0'-'9', '{', 'A'-'I', '}', 'J'-'R' and 'p'-'y')", b, i)
			}
			return nil, fmt.Errorf("decode: invalid ASCII digit 0x%02X at byte %d (want '0'-'9')", b, i)
		}
	}
	d, neg, ok := asciiOverpunch(raw[signIdx])
	if !ok {
		return DecodeZonedStrict(raw, signed, signLeading, false)
	}
	neg = neg && signed
	if len(raw) <= 18 {
		var acc int64
		for i, b := range raw {
			x := b & 0x0F
			if i == signIdx {
				x = d
			} else if x > 9 {
				return nil, fmt.Errorf("decode: invalid zoned digit nibble 0x%X at byte %d", x, i)
			}
			acc = acc*10 + int64(x)
		}
		if neg {
			acc = -acc
		}
		return big.NewInt(acc), nil
	}
	v := new(big.Int)
	ten := big.NewInt(10)
	for i, b := range raw {
		x := b & 0x0F
		if i == signIdx {
			x = d
		} else if x > 9 {
			return nil, fmt.Errorf("decode: invalid zoned digit nibble 0x%X at byte %d", x, i)
		}
		v.Mul(v, ten)
		v.Add(v, big.NewInt(int64(x)))
	}
	if neg {
		v.Neg(v)
	}
	return v, nil
}

// asciiOverpunch reads an ASCII zoned sign-position byte: its digit, whether
// it marks a negative value, and whether it is in the table at all.
//
// The uppercase forms are the IBM card-punch convention carried into ASCII
// ('{' and 'A'-'I' positive, '}' and 'J'-'R' negative). The lowercase 'p'-'y'
// (0x70-0x79, the digit plus 0x40) are how Micro Focus COBOL stores a negative
// trailing or leading sign under SIGN"ASCII", its default, and how GnuCOBOL
// stores one on an ASCII machine; positive values there are plain '0'-'9'.
// The two sets do not overlap, so one table reads both.
func asciiOverpunch(b byte) (digit byte, neg, ok bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', false, true
	case b == '{':
		return 0, false, true
	case b >= 'A' && b <= 'I':
		return b - 'A' + 1, false, true
	case b == '}':
		return 0, true, true
	case b >= 'J' && b <= 'R':
		return b - 'J' + 1, true, true
	case b >= 'p' && b <= 'y':
		return b - 'p', true, true
	}
	return 0, false, false
}

// DecodeExplicitPoint decodes a numeric DISPLAY field that stores a literal
// decimal point, e.g. "PIC S9(3).99". Such a field turns up in two shapes in
// real extracts and both must work:
//
//   - fully populated and right-justified, with the sign overpunched onto the
//     final digit — "305.0" followed by 0xD3 ('L') is -305.03;
//   - left-justified text padded with blanks — "789.09     " is 789.09.
//
// so the bytes are read as digits and point characters, blanks are ignored, and
// an overpunched zone on the last digit or a leading/trailing +/- sets the sign.
// scale supplies the implied decimal position when the stored text has no point.
func DecodeExplicitPoint(raw []byte, scale int) (string, error) {
	// Trim the padding blanks and low-values that surround a left-justified value.
	trimmed := raw
	for len(trimmed) > 0 && isPad(trimmed[0]) {
		trimmed = trimmed[1:]
	}
	for len(trimmed) > 0 && isPad(trimmed[len(trimmed)-1]) {
		trimmed = trimmed[:len(trimmed)-1]
	}
	if len(trimmed) == 0 {
		return "0", nil
	}

	neg := false
	// A separate sign character at either end.
	switch {
	case trimmed[0] == 0x60 || trimmed[0] == '-':
		neg, trimmed = true, trimmed[1:]
	case trimmed[0] == 0x4E || trimmed[0] == '+':
		trimmed = trimmed[1:]
	}
	if n := len(trimmed); n > 0 {
		switch trimmed[n-1] {
		case 0x60, '-':
			neg, trimmed = true, trimmed[:n-1]
		case 0x4E, '+':
			trimmed = trimmed[:n-1]
		}
	}
	if len(trimmed) == 0 {
		return "0", nil
	}
	// An overpunched sign zone on the final digit.
	if last := trimmed[len(trimmed)-1]; !isPoint(last) {
		if hi := (last >> 4) & 0x0F; hi == 0x0D || hi == 0x0B {
			neg = true
		}
	}

	var b strings.Builder
	sawPoint := false
	for i, c := range trimmed {
		if isPoint(c) {
			if sawPoint {
				return "", fmt.Errorf("decode: more than one decimal point in explicit-point field")
			}
			sawPoint = true
			b.WriteByte('.')
			continue
		}
		d := c & 0x0F
		if d > 9 {
			return "", fmt.Errorf("decode: invalid digit nibble 0x%X at byte %d of explicit-point field", d, i)
		}
		b.WriteByte('0' + d)
	}
	out := b.String()
	if !sawPoint && scale > 0 {
		out = insertPoint(out, scale)
	}
	if out == "" || out == "." {
		return "0", nil
	}
	if strings.HasPrefix(out, ".") {
		out = "0" + out
	}
	if neg && strings.ContainsFunc(out, func(r rune) bool { return r >= '1' && r <= '9' }) {
		out = "-" + out
	}
	return out, nil
}

func isPad(b byte) bool   { return b == 0x40 || b == 0x20 || b == 0x00 }
func isPoint(b byte) bool { return b == 0x4B || b == 0x2E }

// insertPoint places a decimal point scale digits from the right of a digit
// string, padding with leading zeros when the string is too short.
func insertPoint(d string, scale int) string {
	if len(d) <= scale {
		d = strings.Repeat("0", scale-len(d)+1) + d
	}
	return d[:len(d)-scale] + "." + d[len(d)-scale:]
}

// DecodeZonedSeparate decodes a zoned-decimal field declared SIGN SEPARATE,
// where the sign is a distinct EBCDIC character — '+' (0x4E) or '-' (0x60) —
// rather than overpunched into a digit. With signLeading the sign is the first
// byte and the digits follow; otherwise the sign is the last byte and the digits
// precede it. The digit bytes are plain zoned digits (value in the low nibble).
// The field width therefore includes the extra sign byte (layout accounts for
// this via the +1 in elemBytes).
//
// It is DecodeZonedSeparateCharset(raw, signLeading, false, EBCDIC). A field in
// an ASCII-family file, or one checked strictly, goes there instead.
func DecodeZonedSeparate(raw []byte, signLeading bool) (*big.Int, error) {
	return DecodeZonedSeparateCharset(raw, signLeading, false, EBCDIC)
}

// DecodeZonedSeparateCharset decodes a SIGN SEPARATE zoned-decimal field
// written in charset cs. The sign byte is that charset's '+' or '-': 0x4E and
// 0x60 for EBCDIC, 0x2B and 0x2D for ASCII. Nothing else is a sign, a blank
// included, under either charset.
//
// Without strict a digit byte is read from its low nibble, as DecodeZonedSeparate
// always has. With strict every digit byte must be a digit of cs: 0xF0-0xF9 for
// EBCDIC, '0'-'9' for ASCII. Strict only adds errors: a value it accepts is the
// value the lenient decode gives.
//
// An unknown cs is an error.
func DecodeZonedSeparateCharset(raw []byte, signLeading, strict bool, cs Charset) (*big.Int, error) {
	var plus, minus, zone byte
	switch cs {
	case EBCDIC:
		plus, minus, zone = 0x4E, 0x60, 0xF0
	case ASCII:
		plus, minus, zone = '+', '-', 0x30
	default:
		return nil, fmt.Errorf("decode: unknown zoned charset %d", uint8(cs))
	}
	if len(raw) < 2 {
		return nil, fmt.Errorf("decode: SIGN SEPARATE field too short (%d byte(s))", len(raw))
	}
	var sign byte
	var digits []byte
	if signLeading {
		sign, digits = raw[0], raw[1:]
	} else {
		sign, digits = raw[len(raw)-1], raw[:len(raw)-1]
	}
	v := new(big.Int)
	ten := big.NewInt(10)
	for i, b := range digits {
		if d := b & 0x0F; d > 9 {
			return nil, fmt.Errorf("decode: invalid zoned digit nibble 0x%X at byte %d", d, i)
		}
		if strict && b&0xF0 != zone {
			return nil, fmt.Errorf("decode: invalid %s digit 0x%02X at byte %d of SIGN SEPARATE field", cs, b, i)
		}
		v.Mul(v, ten)
		v.Add(v, big.NewInt(int64(b&0x0F)))
	}
	switch sign {
	case minus:
		v.Neg(v)
	case plus:
		// positive; leave as-is
	default:
		return nil, fmt.Errorf("decode: invalid SIGN SEPARATE byte 0x%02X (want '+' 0x%02X or '-' 0x%02X)", sign, plus, minus)
	}
	return v, nil
}

func signByte(raw []byte, leading bool) byte {
	if leading {
		return raw[0]
	}
	return raw[len(raw)-1]
}

func isNegativeZone(b byte) bool {
	hi := (b >> 4) & 0x0F
	return hi == 0x0D || hi == 0x0B
}

// DecodePacked decodes a packed-decimal (COMP-3 / PACKED-DECIMAL) field. Each
// nibble is a decimal digit except the final low nibble, which is the sign:
// 0xD/0xB negative; 0xC/0xF/0xA/0xE positive.
func DecodePacked(raw []byte, signed bool) (*big.Int, error) {
	if len(raw) == 0 {
		return nil, errors.New("decode: empty packed field")
	}
	nibbles := len(raw) * 2
	digits := nibbles - 1 // every nibble except the trailing sign

	// An int64 accumulator for anything that fits in one, which is every
	// COMP-3 field of 18 digits or fewer — in practice almost all of them.
	//
	// The general path below costs two big.Int operations and an allocation
	// *per digit*: v.Mul(v, ten) then v.Add(v, big.NewInt(nib)). A nine-digit
	// amount is eighteen of those, for every value in every row, and a CPU
	// profile of a 2M-row unload found math/big arithmetic inside the Parquet
	// writer's hottest path. Eighteen digits is the most that always fits:
	// int64 holds 9,223,372,036,854,775,807, which is nineteen.
	if digits <= 18 {
		var acc int64
		for i := 0; i < digits; i++ {
			b := raw[i/2]
			var nib byte
			if i%2 == 0 {
				nib = (b >> 4) & 0x0F
			} else {
				nib = b & 0x0F
			}
			if nib > 9 {
				return nil, fmt.Errorf("decode: invalid packed nibble 0x%X", nib)
			}
			acc = acc*10 + int64(nib)
		}
		if signed {
			switch sign := raw[len(raw)-1] & 0x0F; sign {
			case 0xA, 0xC, 0xE, 0xF:
			case 0xB, 0xD:
				acc = -acc
			default:
				return nil, fmt.Errorf("decode: invalid packed sign nibble 0x%X", sign)
			}
		}
		return big.NewInt(acc), nil
	}

	v := new(big.Int)
	ten := big.NewInt(10)
	for i := 0; i < nibbles-1; i++ { // every nibble except the trailing sign
		b := raw[i/2]
		var nib byte
		if i%2 == 0 {
			nib = (b >> 4) & 0x0F
		} else {
			nib = b & 0x0F
		}
		if nib > 9 {
			return nil, fmt.Errorf("decode: invalid packed nibble 0x%X", nib)
		}
		v.Mul(v, ten)
		v.Add(v, big.NewInt(int64(nib)))
	}
	if signed {
		// The sign nibble must be one of the six overpunch codes. A digit
		// (0x0-0x9) in the sign position means the record is mis-framed — an
		// offset shift or a wrong record length — and decoding it as positive
		// would hand the pipeline plausible numbers instead of an error, which
		// is the worst kind of wrong: undetectable downstream. A/E/F are
		// positive, B/D negative, per COBOL.
		switch sign := raw[len(raw)-1] & 0x0F; sign {
		case 0xA, 0xC, 0xE, 0xF:
		case 0xB, 0xD:
			v.Neg(v)
		default:
			return nil, fmt.Errorf("decode: invalid packed sign nibble 0x%X", sign)
		}
	}
	return v, nil
}

// DecodePackedUnsigned decodes an unsigned packed-decimal field (COMP-3U): every
// nibble, including the last, is a decimal digit — there is no sign nibble. A
// COMP-3U field therefore holds exactly 2 digits per byte.
//
// This differs from DecodePacked(raw, false), which still treats the final
// nibble as a (ignored) sign position and so reads one digit fewer.
func DecodePackedUnsigned(raw []byte) (*big.Int, error) {
	if len(raw) == 0 {
		return nil, errors.New("decode: empty packed field")
	}
	// int64 while the digits fit; two digits per byte, so 9 bytes is 18 digits.
	if len(raw)*2 <= 18 {
		var acc int64
		for i := 0; i < len(raw)*2; i++ {
			b := raw[i/2]
			var nib byte
			if i%2 == 0 {
				nib = (b >> 4) & 0x0F
			} else {
				nib = b & 0x0F
			}
			if nib > 9 {
				return nil, fmt.Errorf("decode: invalid packed nibble 0x%X", nib)
			}
			acc = acc*10 + int64(nib)
		}
		return big.NewInt(acc), nil
	}

	v := new(big.Int)
	ten := big.NewInt(10)
	for i := 0; i < len(raw)*2; i++ {
		b := raw[i/2]
		var nib byte
		if i%2 == 0 {
			nib = (b >> 4) & 0x0F
		} else {
			nib = b & 0x0F
		}
		if nib > 9 {
			return nil, fmt.Errorf("decode: invalid unsigned packed nibble 0x%X", nib)
		}
		v.Mul(v, ten)
		v.Add(v, big.NewInt(int64(nib)))
	}
	return v, nil
}

// DecodeBinary decodes a big-endian binary integer (COMP / COMP-4 / COMP-5 /
// BINARY). Mainframe binary is network byte order; signed values are two's
// complement.
func DecodeBinary(raw []byte, signed bool) (*big.Int, error) {
	return DecodeBinaryEndian(raw, signed, true)
}

// DecodeBinaryEndian decodes a binary integer with explicit byte order. Use
// bigEndian=false for COMP-9 (little-endian binary).
func DecodeBinaryEndian(raw []byte, signed, bigEndian bool) (*big.Int, error) {
	if len(raw) == 0 {
		return nil, errors.New("decode: empty binary field")
	}
	b := raw
	if !bigEndian {
		b = make([]byte, len(raw))
		for i := range raw {
			b[len(raw)-1-i] = raw[i]
		}
	}
	v := new(big.Int).SetBytes(b)
	if signed && b[0]&0x80 != 0 {
		mod := new(big.Int).Lsh(big.NewInt(1), uint(8*len(b)))
		v.Sub(v, mod)
	}
	return v, nil
}

// IsNull reports whether a raw field should be treated as SQL null under
// improved_null_detection: all low-values (0x00), all EBCDIC spaces (0x40) or
// all ASCII spaces (0x20). The ASCII case matters because the library also
// reads ASCII/Latin-1 extracts, where padding is 0x20 rather than 0x40; 0x20 is
// an unprintable control byte in EBCDIC, so accepting both is unambiguous.
func IsNull(raw []byte) bool {
	if len(raw) == 0 {
		return true
	}
	allZero, allEBCDICSpace, allASCIISpace := true, true, true
	for _, b := range raw {
		if b != 0x00 {
			allZero = false
		}
		if b != 0x40 {
			allEBCDICSpace = false
		}
		if b != 0x20 {
			allASCIISpace = false
		}
	}
	return allZero || allEBCDICSpace || allASCIISpace
}

// DecodeFloatHFP decodes IBM System/360 hexadecimal floating point (used by
// legacy COMP-1/COMP-2 when floating_point_format=IBM). Format: sign bit,
// 7-bit excess-64 base-16 exponent, then a hex fraction (6 digits single / 14
// double).
func DecodeFloatHFP(raw []byte) (float64, error) {
	// Validate the width before touching raw[0]: a zero-length cell must be an
	// error, not a panic.
	var frac uint64
	var expOffset int
	switch len(raw) {
	case 4:
		frac = uint64(binary.BigEndian.Uint32(raw)) & 0x00FFFFFF
		expOffset = 70 // 64 bias + 6 hex fraction digits
	case 8:
		frac = binary.BigEndian.Uint64(raw) & 0x00FFFFFFFFFFFFFF
		expOffset = 78 // 64 bias + 14 hex fraction digits
	default:
		return 0, fmt.Errorf("decode: unexpected HFP width %d (want 4 or 8)", len(raw))
	}
	sign := 1.0
	if raw[0]&0x80 != 0 {
		sign = -1.0
	}
	exp := int(raw[0] & 0x7F)
	return sign * math.Ldexp(float64(frac), 4*(exp-expOffset)), nil
}

// DecodeFloat decodes a COMP-1 (4-byte) or COMP-2 (8-byte) field as IEEE-754
// big-endian.
//
// IEEE-754 is what modern compilers emit under FLOAT(IEEE). Legacy z/OS data
// may instead hold IBM System/360 hexadecimal floating point (HFP); decode that
// with DecodeFloatHFP, which canon selects when floating_point_format=IBM
// (canon.Options.FloatIBM).
func DecodeFloat(raw []byte) (float64, error) {
	switch len(raw) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(raw))), nil
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(raw)), nil
	default:
		return 0, fmt.Errorf("decode: unexpected float width %d", len(raw))
	}
}

// ParseEdited recovers a normalized numeric string from a COBOL report-edited
// DISPLAY value (the field already holds the formatted text, e.g. "$**1,234.56",
// "  123.45", "1234.56CR", "(1,234)"). It strips insertion/editing characters
// ($ , * B / and spaces), resolves the sign — leading/trailing +/-, surrounding
// parentheses, or trailing CR/DB — to a leading '-', and preserves the decimal
// point. An all-blank (zero-suppressed) value yields "0".
func ParseEdited(s string) string {
	up := strings.ToUpper(s)
	neg := strings.Contains(up, "CR") ||
		strings.Contains(up, "DB") ||
		strings.ContainsRune(s, '-') ||
		(strings.ContainsRune(s, '(') && strings.ContainsRune(s, ')'))

	var b strings.Builder
	for _, r := range s {
		if (r >= '0' && r <= '9') || r == '.' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" || out == "." {
		return "0"
	}
	if strings.HasPrefix(out, ".") {
		out = "0" + out
	}
	allZero := true
	for _, r := range out {
		if r >= '1' && r <= '9' {
			allZero = false
			break
		}
	}
	if neg && !allZero {
		out = "-" + out
	}
	return out
}
