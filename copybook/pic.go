package copybook

import (
	"fmt"
	"strconv"
	"strings"
)

// MaxPictureRepeat bounds a PICTURE repeat count, e.g. the 20 in X(20). A
// copybook is untrusted input — it typically arrives alongside the data being
// converted — so an unbounded count would let "PIC X(855555555)" drive a
// multi-gigabyte allocation. The limit is IBM Enterprise COBOL's maximum
// alphanumeric item size, so it rejects nothing a real compiler would accept.
const MaxPictureRepeat = 16777215

// readRepeat consumes an optional "(n)" repeat count at *i and returns n (1 when
// absent). It advances *i past the closing parenthesis.
func readRepeat(up string, i *int, orig string) (int, error) {
	if *i >= len(up) || up[*i] != '(' {
		return 1, nil
	}
	rel := strings.IndexByte(up[*i:], ')')
	if rel < 0 {
		return 0, fmt.Errorf("copybook: malformed PICTURE %q", orig)
	}
	n, err := strconv.Atoi(strings.TrimSpace(up[*i+1 : *i+rel]))
	if err != nil {
		return 0, fmt.Errorf("copybook: bad repeat count in PICTURE %q: %w", orig, err)
	}
	if n < 1 {
		return 0, fmt.Errorf("copybook: non-positive repeat count %d in PICTURE %q", n, orig)
	}
	if n > MaxPictureRepeat {
		return 0, fmt.Errorf("copybook: repeat count %d in PICTURE %q exceeds the maximum item size %d", n, orig, MaxPictureRepeat)
	}
	*i += rel + 1
	return n, nil
}

// parsePicture parses a PICTURE string such as "S9(7)V99", "X(20)" or "9(4)".
//
// Supported symbols: 9 (digit), X/A (character), S (sign), V (implied decimal
// point), P (decimal scaling position, no storage). Report-editing symbols
// (Z 0 , . / $ + - * B CR DB) are handled by parseEditedPicture.
//
// Positions are counted arithmetically rather than materialized, so a large
// repeat count costs nothing beyond the bounds check in readRepeat.
func parsePicture(s string) (*PicInfo, error) {
	up := strings.ToUpper(strings.TrimSpace(s))
	signed := strings.ContainsRune(up, 'S')

	// "PIC S9(3).99" is a plain zoned numeric that stores a literal decimal
	// point, not a report-edited string: its digits still carry an overpunched
	// sign. Handle it before the report-editing path, which would decode the
	// bytes as formatted text and lose the sign.
	if isExplicitPointNumeric(up) {
		return parseExplicitPointPicture(up, s)
	}

	// Report-editing PICTUREs (Z 0 , . / B * $ + - CR DB) describe an already-
	// formatted DISPLAY string; size and classify them separately.
	if isEditedPicture(up) {
		return parseEditedPicture(up, s)
	}

	digits, alnum, dbcs, scale, scaleUp := 0, 0, 0, 0, 0
	seenV, seen9 := false, false
	i := 0
	for i < len(up) {
		c := up[i]
		switch c {
		case 'S':
			i++
			continue
		case 'V':
			seenV = true
			i++
			continue
		case '9', 'X', 'A', 'P', 'N', 'G':
		default:
			i++ // unsupported symbol; skip
			continue
		}
		i++
		count, err := readRepeat(up, &i, s)
		if err != nil {
			return nil, err
		}
		switch c {
		case '9':
			digits += count
			if seenV {
				scale += count
			}
			seen9 = true
		case 'X', 'A':
			alnum += count
		case 'N', 'G':
			dbcs += count
		case 'P':
			if !seen9 { // leading P: fractional scaling position
				scale += count
				seenV = true
			} else { // trailing P: integer scaling (value * 10^n)
				scaleUp += count
			}
		}
	}

	if dbcs > 0 {
		return &PicInfo{Category: CatDBCS, Chars: dbcs}, checkSize(dbcs*2, s)
	}
	if alnum > 0 {
		return &PicInfo{Category: CatAlnum, Chars: alnum}, checkSize(alnum, s)
	}
	if digits == 0 {
		return nil, fmt.Errorf("copybook: PICTURE %q has no data positions", s)
	}
	return &PicInfo{Category: CatNumeric, Digits: digits, Scale: scale, ScaleUp: scaleUp, Signed: signed}, checkSize(digits, s)
}

// checkSize rejects a PICTURE whose positions sum past the maximum item size,
// which readRepeat's per-count limit alone does not catch (e.g. "X(9000000)X(9000000)").
func checkSize(n int, orig string) error {
	if n > MaxPictureRepeat {
		return fmt.Errorf("copybook: PICTURE %q describes %d positions, over the maximum item size %d", orig, n, MaxPictureRepeat)
	}
	return nil
}

// isExplicitPointNumeric reports whether up is a numeric PICTURE whose only
// non-numeric symbol is a single '.' — an explicit decimal point. Such an item
// is stored as zoned digits with the point as a literal byte, so it decodes like
// any other DISPLAY numeric once that byte is removed.
func isExplicitPointNumeric(up string) bool {
	dots, digits, depth := 0, 0, 0
	for i := 0; i < len(up); i++ {
		switch c := up[i]; {
		case c == '(':
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case depth > 0: // inside a repeat count
		case c == '.':
			dots++
		case c == '9':
			digits++
		case c == 'S' || c == 'V' || c == 'P':
		default:
			return false // any other symbol means real report editing
		}
	}
	return dots == 1 && digits > 0
}

// parseExplicitPointPicture sizes a numeric PICTURE with a literal decimal
// point: one stored byte per digit plus one for the point itself.
func parseExplicitPointPicture(up, orig string) (*PicInfo, error) {
	digits, scale := 0, 0
	afterPoint := false
	signed := strings.ContainsRune(up, 'S')
	i := 0
	for i < len(up) {
		c := up[i]
		switch c {
		case 'S':
			i++
			continue
		case '.', 'V':
			afterPoint = true
			i++
			continue
		case '9', 'P':
		default:
			// Not reachable while isExplicitPointNumeric guards this function —
			// it rejects every symbol other than S . V 9 P. Kept so the two stay
			// safe if that guard is ever loosened.
			i++
			continue
		}
		i++
		count, err := readRepeat(up, &i, orig)
		if err != nil {
			return nil, err
		}
		digits += count
		if afterPoint {
			scale += count
		}
	}
	if digits == 0 {
		// Also unreachable: isExplicitPointNumeric requires at least one '9'.
		return nil, fmt.Errorf("copybook: PICTURE %q has no data positions", orig)
	}
	return &PicInfo{
		Category: CatNumeric, Digits: digits, Scale: scale,
		Signed: signed, ExplicitPoint: true,
	}, checkSize(digits, orig)
}

// isEditedPicture reports whether up (an upper-cased PICTURE) uses report-editing
// symbols. It scans outside of (n) repeat counts so that digits inside a count —
// e.g. the 0 in 9(10) — do not trigger a false positive.
func isEditedPicture(up string) bool {
	depth := 0
	for i := 0; i < len(up); i++ {
		c := up[i]
		switch c {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth > 0 {
				continue
			}
			switch c {
			case 'Z', '*', '$', '+', '-', '.', ',', '/', 'B':
				return true
			case 'C':
				if i+1 < len(up) && up[i+1] == 'R' {
					return true
				}
			case 'D':
				if i+1 < len(up) && up[i+1] == 'B' {
					return true
				}
			}
		}
	}
	return false
}

// parseEditedPicture computes the stored character width, fractional scale and
// sign presence of a report-editing PICTURE. The stored field holds the edited
// display string of that width; decode.ParseEdited recovers the numeric value.
func parseEditedPicture(up, orig string) (*PicInfo, error) {
	width, scale := 0, 0
	signed, afterDecimal := false, false
	for i := 0; i < len(up); {
		c := up[i]
		// Two-letter sign tokens.
		if c == 'C' && i+1 < len(up) && up[i+1] == 'R' {
			width += 2
			signed = true
			i += 2
			continue
		}
		if c == 'D' && i+1 < len(up) && up[i+1] == 'B' {
			width += 2
			signed = true
			i += 2
			continue
		}
		i++
		count, err := readRepeat(up, &i, orig)
		if err != nil {
			return nil, err
		}
		switch c {
		case '9', 'Z', '*', '0':
			width += count
			if afterDecimal {
				scale += count
			}
		case 'X', 'A':
			// Alphanumeric-edited: "X(3)BBX(3)" is 8 stored characters. The
			// character positions count toward the width exactly like digits do;
			// omitting them sized the field by its insertion characters alone.
			width += count
		case ',', '/', 'B':
			width += count
		case '$', '+', '-':
			width += count
			if c == '+' || c == '-' {
				signed = true
			}
		case '.':
			width += count
			afterDecimal = true
		case 'S':
			signed = true // no storage position
		case 'V':
			// implied decimal point: no storage position, but everything after
			// it is fractional
			afterDecimal = true
		case 'P':
			// scaling position: no storage
		default:
			// unknown symbol: ignore (does not consume a storage byte)
		}
	}
	if width == 0 {
		// Unreachable while isEditedPicture guards this function: every symbol
		// that makes a PICTURE "edited" (Z * $ + - . , / B CR DB) adds width.
		return nil, fmt.Errorf("copybook: edited PICTURE %q has no positions", orig)
	}
	return &PicInfo{Category: CatEdited, Chars: width, Scale: scale, Signed: signed}, checkSize(width, orig)
}
