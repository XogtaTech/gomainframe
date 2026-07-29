package encoding

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// This file adds decoding for the East-Asian *host* EBCDIC code pages —
// Japanese (cp930/939), Korean (cp933), Simplified Chinese (cp935) and
// Traditional Chinese (cp937). These differ fundamentally from the single-byte
// Latin pages in codepages.go:
//
//   - They are MIXED single-byte / double-byte (MBCS). A single-byte half
//     (Katakana, Hangul-jamo or Latin, depending on the page) coexists with a
//     large double-byte half (Kanji / Hangul / Hanzi).
//   - In alphanumeric DISPLAY data the two halves are separated by the EBCDIC
//     shift codes SO (0x0E, "shift-out" → enter double-byte mode) and SI
//     (0x0F, "shift-in" → return to single-byte mode).
//   - In COBOL, a pure double-byte field is declared PIC G/PIC N USAGE
//     DISPLAY-1: it carries no SI/SO and is simply 2 bytes per character.
//
// The character repertoire (thousands of code points) is NOT hand-written: the
// tables are generated from the authoritative ICU .ucm mapping files by
// tools/ucm2go.py (see that script). This file provides only the decode
// machinery and the registry those generated tables plug into.

const (
	shiftOut = 0x0E // SO: single-byte → double-byte
	shiftIn  = 0x0F // SI: double-byte → single-byte
)

// DBCSTable maps a host double-byte code (first byte in the high 8 bits, second
// byte in the low 8 bits) to a Unicode rune. Entry 0x4040 is conventionally the
// double-byte ("ideographic") space, U+3000.
type DBCSTable map[uint16]rune

// dbcsSpec pairs a double-byte table with the name of the single-byte code page
// used for the SBCS half (e.g. cp930's SBCS half is cp290 Katakana; cp939's is
// cp1027 Latin).
type dbcsSpec struct {
	sbcsPage string
	table    DBCSTable
}

var dbcsPages = map[string]dbcsSpec{}

// RegisterDBCS registers a mixed host code page under one or more names. sbcsPage
// is the single-byte page for the SBCS half (must resolve via
// NewDecoderWithPolicy); table is the generated double-byte repertoire. Generated
// table files call this from an init() so the page becomes available as a
// -codepage value.
func RegisterDBCS(sbcsPage string, table DBCSTable, names ...string) {
	spec := dbcsSpec{sbcsPage: strings.ToLower(strings.TrimSpace(sbcsPage)), table: table}
	for _, n := range names {
		dbcsPages[strings.ToLower(strings.TrimSpace(n))] = spec
	}
}

// IsDBCS reports whether name refers to a registered mixed host code page.
func IsDBCS(name string) bool {
	_, ok := dbcsPages[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// MixedDecoder decodes mixed single-byte/double-byte host EBCDIC. The zero value
// is not usable; construct with NewMixedDecoder.
type MixedDecoder struct {
	sbcs   *Decoder
	dbcs   DBCSTable
	policy TrimPolicy
	sub    rune // substitution rune for unmapped double-byte codes
}

// NewMixedDecoder builds a decoder for a registered mixed page (cp930, cp939,
// cp933, cp935, cp937, …).
func NewMixedDecoder(name string, policy TrimPolicy) (*MixedDecoder, error) {
	spec, ok := dbcsPages[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, fmt.Errorf("encoding: %q is not a registered mixed (DBCS) host code page", name)
	}
	sbcs, err := NewDecoderWithPolicy(spec.sbcsPage, TrimNone)
	if err != nil {
		return nil, err
	}
	return &MixedDecoder{sbcs: sbcs, dbcs: spec.table, policy: policy, sub: '\uFFFD'}, nil
}

// lookupDBCS resolves one host double-byte code, falling back to the ideographic
// space for 0x4040 (even if the table omits it) and to sub otherwise.
func (m *MixedDecoder) lookupDBCS(code uint16) rune {
	if r, ok := m.dbcs[code]; ok {
		return r
	}
	if code == 0x4040 {
		return '\u3000'
	}
	return m.sub
}

// DecodeDouble decodes a *pure* double-byte field (COBOL PIC G / PIC N USAGE
// DISPLAY-1): no SI/SO framing, exactly two bytes per character. A trailing odd
// byte (malformed cell) yields the substitution rune.
func (m *MixedDecoder) DecodeDouble(raw []byte) string {
	var b strings.Builder
	b.Grow(len(raw)) // ~1 rune per 2 bytes, but runes can be 3 bytes in UTF-8
	i := 0
	for ; i+1 < len(raw); i += 2 {
		b.WriteRune(m.lookupDBCS(uint16(raw[i])<<8 | uint16(raw[i+1])))
	}
	if i < len(raw) {
		b.WriteRune(m.sub) // dangling half-character
	}
	return applyTrim(b.String(), m.policy)
}

// DecodeMixed decodes an alphanumeric DISPLAY field that may contain SI/SO
// shifts. It starts in single-byte mode, switches to double-byte on SO (0x0E)
// and back on SI (0x0F). Shift codes themselves produce no output.
func (m *MixedDecoder) DecodeMixed(raw []byte) string {
	var b strings.Builder
	b.Grow(len(raw))
	double := false
	i := 0
	for i < len(raw) {
		c := raw[i]
		if !double {
			switch c {
			case shiftOut:
				double = true
				i++
			case shiftIn:
				i++ // redundant SI in single-byte mode: ignore
			default:
				b.WriteRune(m.sbcs.decodeByte(c))
				i++
			}
			continue
		}
		// double-byte mode
		switch c {
		case shiftIn:
			double = false
			i++
		case shiftOut:
			i++ // redundant SO in double-byte mode: ignore
		default:
			if i+1 < len(raw) {
				b.WriteRune(m.lookupDBCS(uint16(c)<<8 | uint16(raw[i+1])))
				i += 2
			} else {
				b.WriteRune(m.sub)
				i++
			}
		}
	}
	return applyTrim(b.String(), m.policy)
}

// applyTrim trims a decoded East-Asian string. Both the ASCII space (from the
// SBCS half) and the ideographic space U+3000 (from the DBCS half) count as
// padding for right/both trimming.
func applyTrim(s string, p TrimPolicy) string {
	const cut = " \x00\u3000"
	switch p {
	case TrimRight:
		return strings.TrimRight(s, cut)
	case TrimLeft:
		return strings.TrimLeft(s, cut)
	case TrimBoth:
		return strings.Trim(s, cut)
	default:
		return s
	}
}

// SBCS returns the single-byte decoder used for the SBCS half of the mixed
// page (and for the shift-in state of DecodeMixed). Callers that thread a plain
// *Decoder through their pipeline can use this as that decoder.
func (m *MixedDecoder) SBCS() *Decoder { return m.sbcs }

// BuildDecoders resolves a code page to the decoders a conversion pipeline
// needs. For a mixed East-Asian host page it returns both the SBCS-half decoder
// (as dec) and the mixed decoder; for any other page it returns just dec and a
// nil mixed decoder. This is the single place callers branch on IsDBCS.
func BuildDecoders(codePage string, policy TrimPolicy) (dec *Decoder, mixed *MixedDecoder, err error) {
	if IsDBCS(codePage) {
		mixed, err = NewMixedDecoder(codePage, policy)
		if err != nil {
			return nil, nil, err
		}
		return mixed.SBCS(), mixed, nil
	}
	dec, err = NewDecoderWithPolicy(codePage, policy)
	return dec, nil, err
}

// ValidString reports whether the decoder produced valid UTF-8 (a cheap guard
// callers can use before writing to Parquet).
func ValidString(s string) bool { return utf8.ValidString(s) }
