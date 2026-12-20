package encoding

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Encoder converts UTF-8 text to the bytes of a single-byte code page: the
// inverse of Decoder.
//
// It is built by inverting the very table the Decoder reads with, byte by
// byte, so the two cannot drift apart: for every byte b of a built-in page,
// encoding the rune that b decodes to gives b back. A page whose table maps
// two bytes to one rune would make that impossible for one of them; none of
// the built-in pages does, and a test holds every one of them to it. For a
// page registered with Register that does, the lowest such byte is the one
// written.
//
// A rune the page has no byte for is an error, never a silent substitute:
// writing a '?' into a name a legacy program matches on is a data change
// nobody asked for. Substitute is the explicit opt-in.
type Encoder struct {
	page  string
	table map[rune]byte
	ascii bool
	space byte
	sub   byte
}

// NewEncoder returns the Encoder for a code page, accepting every name
// NewDecoder accepts for a single-byte page (cp037, cp1047, cp1140-cp1149, the
// Latin-1 national pages, ascii, latin1, windows-1252 and pages added with
// Register). The mixed East-Asian host pages are handled by MixedEncoder.
func NewEncoder(codePage string) (*Encoder, error) {
	d, err := NewDecoderWithPolicy(codePage, TrimNone)
	if err != nil {
		return nil, err
	}
	return encoderFor(codePage, d), nil
}

func encoderFor(codePage string, d *Decoder) *Encoder {
	e := &Encoder{page: codePage, table: make(map[rune]byte, 256), ascii: d.ascii}
	for b := 0; b < 256; b++ {
		r := d.decodeByte(byte(b))
		if r == utf8.RuneError {
			continue // a byte the page leaves unassigned
		}
		if _, dup := e.table[r]; !dup {
			e.table[r] = byte(b)
		}
	}
	e.space, e.sub = 0x40, 0x3F // EBCDIC space and SUB
	if e.ascii {
		e.space, e.sub = 0x20, 0x1A
	}
	if sp, ok := e.table[' ']; ok {
		e.space = sp
	}
	return e
}

// IsASCII reports whether the page is ASCII-family (digits 0x30-0x39), which
// decides how zoned-decimal digits and signs are written.
func (e *Encoder) IsASCII() bool { return e.ascii }

// Space returns the page's space character: 0x40 in EBCDIC, 0x20 in ASCII.
func (e *Encoder) Space() byte { return e.space }

// Sub returns the byte Substitute writes for a character the page cannot
// represent: the SUB control, 0x3F in EBCDIC and 0x1A in ASCII.
func (e *Encoder) Sub() byte { return e.sub }

// Byte returns the page's byte for r and whether there is one.
func (e *Encoder) Byte(r rune) (byte, bool) {
	b, ok := e.table[r]
	return b, ok
}

// UnmappableError reports a character the code page has no byte for.
type UnmappableError struct {
	Page string
	Rune rune
	Pos  int // character position (0-based) within the string
}

func (e *UnmappableError) Error() string {
	return fmt.Sprintf("encoding: character %q (U+%04X) at position %d is not in code page %s", e.Rune, e.Rune, e.Pos, e.Page)
}

// Bytes encodes s, returning an *UnmappableError for the first character the
// page cannot represent. Invalid UTF-8 is reported the same way, as U+FFFD.
func (e *Encoder) Bytes(s string) ([]byte, error) {
	return e.encode(s, false)
}

// Substitute encodes s, writing Sub for every character the page cannot
// represent. It is lossy by design and is never the default.
func (e *Encoder) Substitute(s string) []byte {
	b, _ := e.encode(s, true)
	return b
}

func (e *Encoder) encode(s string, sub bool) ([]byte, error) {
	out := make([]byte, 0, len(s))
	pos := 0
	for _, r := range s {
		b, ok := e.table[r]
		if !ok {
			if !sub {
				return nil, &UnmappableError{Page: e.page, Rune: r, Pos: pos}
			}
			b = e.sub
		}
		out = append(out, b)
		pos++
	}
	return out, nil
}

// MixedEncoder writes the mixed single/double-byte East-Asian host pages, the
// inverse of MixedDecoder: single-byte characters through the page's SBCS
// half, double-byte characters between SO (0x0E) and SI (0x0F).
type MixedEncoder struct {
	page string
	sbcs *Encoder
	dbcs map[rune]uint16
}

// NewMixedEncoder builds the encoder for a page registered with RegisterDBCS.
func NewMixedEncoder(name string) (*MixedEncoder, error) {
	spec, ok := dbcsPages[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, fmt.Errorf("encoding: %q is not a registered mixed (DBCS) host code page", name)
	}
	sbcs, err := NewEncoder(spec.sbcsPage)
	if err != nil {
		return nil, err
	}
	inv := make(map[rune]uint16, len(spec.table))
	for code, r := range spec.table {
		if old, dup := inv[r]; !dup || code < old {
			inv[r] = code // deterministic: the lowest code wins a collision
		}
	}
	if _, ok := inv['　']; !ok {
		inv['　'] = 0x4040 // the decoder's own fallback for 0x4040
	}
	return &MixedEncoder{page: name, sbcs: sbcs, dbcs: inv}, nil
}

// SBCS returns the encoder for the single-byte half.
func (m *MixedEncoder) SBCS() *Encoder { return m.sbcs }

// Double encodes a pure double-byte field (PIC G / PIC N): two bytes per
// character, no shift codes. The result is padded by the caller with the
// double-byte space 0x4040.
func (m *MixedEncoder) Double(s string) ([]byte, error) {
	out := make([]byte, 0, 2*len(s))
	pos := 0
	for _, r := range s {
		code, ok := m.dbcs[r]
		if !ok {
			return nil, &UnmappableError{Page: m.page, Rune: r, Pos: pos}
		}
		out = append(out, byte(code>>8), byte(code)) // #nosec G115 -- byte packing of a 16-bit DBCS code
		pos++
	}
	return out, nil
}

// Mixed encodes an alphanumeric field that may hold both halves: a run of
// double-byte characters is wrapped in SO ... SI. A character in both halves
// is written single-byte, which is the shorter form.
func (m *MixedEncoder) Mixed(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	double := false
	pos := 0
	for _, r := range s {
		if b, ok := m.sbcs.table[r]; ok && b != shiftOut && b != shiftIn {
			if double {
				out = append(out, shiftIn)
				double = false
			}
			out = append(out, b)
		} else if code, ok := m.dbcs[r]; ok {
			if !double {
				out = append(out, shiftOut)
				double = true
			}
			out = append(out, byte(code>>8), byte(code)) // #nosec G115 -- byte packing of a 16-bit DBCS code
		} else {
			return nil, &UnmappableError{Page: m.page, Rune: r, Pos: pos}
		}
		pos++
	}
	if double {
		out = append(out, shiftIn)
	}
	return out, nil
}
