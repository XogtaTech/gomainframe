package encoding

import (
	"testing"
	"unicode/utf8"
)

// allPages is every code page NewDecoderWithPolicy resolves without a prior
// Register call. Keeping the list here means a newly added page is exercised by
// the structural checks below even before anyone writes a character test for it.
var allPages = []string{
	"cp037", "cp273", "cp277", "cp278", "cp280", "cp284", "cp285", "cp297",
	"cp500", "cp871", "cp1047", "cp1140", "cp1141", "cp1142", "cp1143",
	"cp1144", "cp1145", "cp1146", "cp1147", "cp1148", "cp1149",
	"ascii", "latin1", "windows-1252",
}

// Every page must map all 256 byte values to something renderable: no page may
// produce invalid UTF-8, which would corrupt any downstream writer.
func TestAllPagesDecodeEveryByte(t *testing.T) {
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	for _, cp := range allPages {
		d := mustDec(t, cp, TrimNone)
		s := d.String(all)
		if !utf8.ValidString(s) {
			t.Errorf("%s: produced invalid UTF-8", cp)
		}
		if !ValidString(s) {
			t.Errorf("%s: ValidString disagrees with utf8.ValidString", cp)
		}
		if n := utf8.RuneCountInString(s); n != 256 {
			t.Errorf("%s: decoded %d runes from 256 bytes", cp, n)
		}
	}
}

// The EBCDIC invariant character set occupies the same code points in every
// national page. A generated or hand-edited table that moves one of them is a
// bug, whatever else it gets right.
func TestEBCDICInvariantsAcrossPages(t *testing.T) {
	invariants := map[byte]rune{
		0x40: ' ', 0x4B: '.', 0x50: '&', 0x5C: '*', 0x60: '-', 0x61: '/',
		0x6B: ',', 0x6C: '%', 0x6E: '>', 0x6F: '?', 0x7D: '\'', 0x7E: '=',
		0xC1: 'A', 0xC9: 'I', 0xD1: 'J', 0xD9: 'R', 0xE2: 'S', 0xE9: 'Z',
		0x81: 'a', 0x89: 'i', 0x91: 'j', 0x99: 'r', 0xA2: 's', 0xA9: 'z',
	}
	for _, cp := range allPages {
		if cp == "ascii" || cp == "latin1" || cp == "windows-1252" {
			continue // not EBCDIC
		}
		d := mustDec(t, cp, TrimNone)
		for b, want := range invariants {
			if got := d.String([]byte{b}); got != string(want) {
				t.Errorf("%s[0x%02X] = %q, want %q", cp, b, got, string(want))
			}
		}
		// Digits are contiguous at 0xF0..0xF9 in every EBCDIC page.
		for i := byte(0); i < 10; i++ {
			if got := d.String([]byte{0xF0 + i}); got != string(rune('0'+i)) {
				t.Errorf("%s[0x%02X] = %q, want %q", cp, 0xF0+i, got, string(rune('0'+i)))
			}
		}
	}
}

// BuildDecoders is the one place callers branch on IsDBCS; both arms need
// covering.
func TestBuildDecoders(t *testing.T) {
	dec, mixed, err := BuildDecoders("cp037", TrimRight)
	if err != nil {
		t.Fatal(err)
	}
	if mixed != nil {
		t.Error("cp037 is single-byte; mixed decoder should be nil")
	}
	if got := dec.String([]byte{0xC1, 0xC2, 0x40}); got != "AB" {
		t.Errorf("sbcs decode: %q", got)
	}

	dec, mixed, err = BuildDecoders("cptest", TrimRight) // registered in dbcs_test.go
	if err != nil {
		t.Fatal(err)
	}
	if mixed == nil {
		t.Fatal("a registered mixed page must return a mixed decoder")
	}
	if dec != mixed.SBCS() {
		t.Error("BuildDecoders must return the mixed page's SBCS half as dec")
	}
	if got := mixed.DecodeDouble([]byte{0x44, 0x8A}); got != "漢" {
		t.Errorf("mixed double-byte decode: %q", got)
	}
	if got := dec.String([]byte{0xC1, 0xC2}); got != "AB" {
		t.Errorf("SBCS half of the mixed page: %q", got)
	}

	if _, _, err := BuildDecoders("cp999", TrimRight); err == nil {
		t.Error("an unknown page must be an error")
	}
}

// The East-Asian host pages need a generated table. Asking for one without it
// must say so rather than reporting a generic "unsupported code page".
func TestEastAsianHostPageError(t *testing.T) {
	for _, cp := range []string{"cp930", "cp939", "cp933", "cp935", "cp937"} {
		_, err := NewDecoderWithPolicy(cp, TrimRight)
		if err == nil {
			t.Errorf("%s resolved unexpectedly; is a table now compiled in?", cp)
			continue
		}
		if !contains(err.Error(), "ucm2go.py") {
			t.Errorf("%s: error should point at the generator, got: %v", cp, err)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestMixedDecoderTrimAndEdgeCases(t *testing.T) {
	m, err := NewMixedDecoder("cptest", TrimRight)
	if err != nil {
		t.Fatal(err)
	}
	// Ideographic-space padding is trimmed alongside the ASCII space.
	if got := m.DecodeDouble([]byte{0x44, 0x8A, 0x40, 0x40}); got != "漢" {
		t.Errorf("trim ideographic space: %q", got)
	}
	// An unterminated shift-out must not run off the end.
	if got := m.DecodeMixed([]byte{0xC1, shiftOut, 0x44}); got != "A�" {
		t.Errorf("dangling SO: %q", got)
	}
	// Redundant shifts produce no output.
	if got := m.DecodeMixed([]byte{shiftIn, 0xC1, shiftOut, shiftOut, 0x44, 0x8A, shiftIn}); got != "A漢" {
		t.Errorf("redundant shifts: %q", got)
	}
	if got := m.DecodeDouble(nil); got != "" {
		t.Errorf("empty double-byte cell: %q", got)
	}
}
