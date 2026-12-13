package encoding

import "testing"

func mustDec(t *testing.T, cp string, p TrimPolicy) *Decoder {
	t.Helper()
	d, err := NewDecoderWithPolicy(cp, p)
	if err != nil {
		t.Fatalf("NewDecoderWithPolicy(%q): %v", cp, err)
	}
	return d
}

func TestCP037Basic(t *testing.T) {
	d := mustDec(t, "cp037", TrimRight)
	// EBCDIC: A=0xC1 B=0xC2 C=0xC3, space=0x40
	if got := d.String([]byte{0xC1, 0xC2, 0xC3}); got != "ABC" {
		t.Fatalf("cp037 ABC: got %q", got)
	}
	if got := d.String([]byte{0xF0, 0xF9}); got != "09" { // digits F0..F9
		t.Fatalf("cp037 digits: got %q", got)
	}
}

func TestTrimPolicies(t *testing.T) {
	cell := []byte{0x40, 0xC1, 0xC2, 0x40, 0x40} // " AB  "
	cases := map[TrimPolicy]string{
		TrimRight:   " AB",
		TrimBoth:    "AB",
		TrimNone:    " AB  ",
		TrimKeepAll: " AB  ",
	}
	for p, want := range cases {
		if got := mustDec(t, "cp037", p).String(cell); got != want {
			t.Errorf("policy %d: got %q want %q", p, got, want)
		}
	}
}

func TestASCIIAndLatin1(t *testing.T) {
	if got := mustDec(t, "ascii", TrimRight).String([]byte{0x41, 0x42}); got != "AB" {
		t.Errorf("ascii: got %q", got)
	}
	// latin1 0xE9 -> é
	if got := mustDec(t, "latin1", TrimNone).String([]byte{0x41, 0xE9}); got != "A\u00e9" {
		t.Errorf("latin1: got %q", got)
	}
}

func TestCP500(t *testing.T) {
	d := mustDec(t, "cp500", TrimNone)
	// Shared-with-cp037 positions plus the 7 IBM500-specific ones, as in ICU's
	// ibm-500_P100-1995.ucm.
	cases := map[byte]rune{
		0x40: ' ', 0xC1: 'A', 0xC9: 'I', 0xD1: 'J', 0xE2: 'S', 0xF0: '0', 0xF9: '9', 0x81: 'a',
		0x4A: '[', 0x4F: '!', 0x5A: ']', 0x5F: '^', 0xB0: '\u00A2', 0xBA: '\u00AC', 0xBB: '|',
	}
	for b, want := range cases {
		if got := d.String([]byte{b}); got != string(want) {
			t.Errorf("cp500[0x%02X]: got %q want %q", b, got, string(want))
		}
	}
	// cp500 must differ from cp037 at exactly the overridden positions.
	c037 := mustDec(t, "cp037", TrimNone)
	if c037.String([]byte{0x4A}) == d.String([]byte{0x4A}) {
		t.Error("cp500 0x4A should differ from cp037")
	}
}

func TestCP273German(t *testing.T) {
	d := mustDec(t, "cp273", TrimNone)
	cases := map[byte]rune{
		0x40: ' ', 0xC1: 'A', 0xF0: '0', 0x81: 'a', // invariants
		0x4A: 'Ä', 0x5A: 'Ü', 0x6A: 'ö', 0xC0: 'ä', 0xD0: 'ü', 0xE0: 'Ö',
		0xA1: 'ß', 0x7C: '§', 0x4F: '!', 0x9F: '\u00A4', // universal currency
	}
	for b, want := range cases {
		if got := d.String([]byte{b}); got != string(want) {
			t.Errorf("cp273[0x%02X]: got %q want %q", b, got, string(want))
		}
	}
}

func TestCP1141Euro(t *testing.T) {
	d := mustDec(t, "cp1141", TrimNone)
	// euro update: 0x9F is € instead of ¤; everything else matches cp273.
	if got := d.String([]byte{0x9F}); got != "\u20AC" {
		t.Errorf("cp1141[0x9F]: got %q want €", got)
	}
	if got := d.String([]byte{0x4A}); got != "Ä" {
		t.Errorf("cp1141[0x4A]: got %q want Ä", got)
	}
}

func TestNationalCodePages(t *testing.T) {
	// Distinctive national characters per page, as in ICU's ibm-NNN .ucm
	// files. Every page also gets checked for the invariant anchors
	// (space, A, 0, a) via the shared block below.
	pages := map[string]map[byte]rune{
		"cp273": {0x4A: 'Ä', 0xC0: 'ä'},
		"cp277": {0x47: '}', 0x5B: 'Å', 0x6A: 'ø', 0x7B: 'Æ', 0x7C: 'Ø', 0xC0: 'æ', 0xD0: 'å', 0x5A: '\u00A4'},
		"cp278": {0x43: '{', 0x4A: '§', 0x5B: 'Å', 0x7B: 'Ä', 0x7C: 'Ö', 0x9E: 'Æ', 0xC0: 'ä', 0xD0: 'å', 0x5A: '\u00A4', 0x71: '\\', 0xE0: 'É'},
		"cp280": {0x44: '{', 0x5A: 'é', 0x6A: 'ò', 0x79: 'ù', 0x7C: '§', 0xA1: 'ì', 0xC0: 'à', 0xD0: 'è', 0x9F: '\u00A4'},
		"cp284": {0x6A: 'ñ', 0x7B: 'Ñ', 0xBB: '!', 0x4F: '|', 0x5A: ']', 0x9F: '\u00A4'},
		"cp285": {0x4A: '$', 0x4F: '|', 0x5A: '!', 0x5B: '£', 0x7B: '#', 0x7C: '@', 0xC0: '{', 0xD0: '}', 0x9F: '\u00A4', 0xA1: '¯', 0xBC: '~'},
		"cp297": {0x44: '@', 0x51: '{', 0x54: '}', 0x5A: '§', 0x7B: '£', 0x7C: 'à', 0x6A: 'ù', 0xC0: 'é', 0xD0: 'è', 0x9F: '\u00A4'},
		"cp871": {0x4A: 'Þ', 0x5A: 'Æ', 0x5F: 'Ö', 0x79: 'ð', 0x7C: 'Ð', 0xA1: 'ö', 0xC0: 'þ', 0xD0: 'æ', 0x9F: '\u00A4'},
	}
	// 0xFF is the EO control (U+009F) in every EBCDIC page, as in cp037, and
	// 0x07 is DEL; neither is the other.
	invariants := map[byte]rune{0x40: ' ', 0xC1: 'A', 0xC9: 'I', 0xD1: 'J', 0xE2: 'S', 0xF0: '0', 0xF9: '9', 0x81: 'a', 0x91: 'j', 0xA2: 's', 0x07: '\u007F', 0xFF: '\u009F'}
	for cp, cases := range pages {
		d := mustDec(t, cp, TrimNone)
		for b, want := range invariants {
			if got := d.String([]byte{b}); got != string(want) {
				t.Errorf("%s[0x%02X] invariant: got %q want %q", cp, b, got, string(want))
			}
		}
		for b, want := range cases {
			if got := d.String([]byte{b}); got != string(want) {
				t.Errorf("%s[0x%02X]: got %q want %q", cp, b, got, string(want))
			}
		}
	}
}

func TestNationalEuroVariants(t *testing.T) {
	// Each euro CCSID replaces the universal currency sign (¤) at that page's
	// currency byte with € (U+20AC), leaving all other positions identical.
	euro := []struct {
		base, eu string
		curByte  byte
	}{
		{"cp277", "cp1142", 0x5A}, {"cp278", "cp1143", 0x5A}, {"cp280", "cp1144", 0x9F},
		{"cp284", "cp1145", 0x9F}, {"cp285", "cp1146", 0x9F}, {"cp297", "cp1147", 0x9F},
		{"cp871", "cp1149", 0x9F},
	}
	for _, e := range euro {
		b := mustDec(t, e.base, TrimNone)
		u := mustDec(t, e.eu, TrimNone)
		if got := b.String([]byte{e.curByte}); got != "\u00A4" {
			t.Errorf("%s[0x%02X]: got %q want ¤", e.base, e.curByte, got)
		}
		if got := u.String([]byte{e.curByte}); got != "\u20AC" {
			t.Errorf("%s[0x%02X]: got %q want €", e.eu, e.curByte, got)
		}
		// A non-currency position must be identical between base and euro pages.
		if b.String([]byte{0xC1}) != u.String([]byte{0xC1}) {
			t.Errorf("%s/%s diverge at 0xC1 (A)", e.base, e.eu)
		}
	}
}

func TestUnknownCodePageErrors(t *testing.T) {
	if _, err := NewDecoderWithPolicy("cp999", TrimRight); err == nil {
		t.Error("expected error for unknown code page")
	}
}

func TestRegisterCustomPage(t *testing.T) {
	var tbl [256]rune
	for i := range tbl {
		tbl[i] = rune(i)
	}
	tbl[0xC1] = 'Z' // remap
	Register("mycp", tbl)
	d := mustDec(t, "mycp", TrimNone)
	if got := d.String([]byte{0xC1, 0x42}); got != "ZB" {
		t.Errorf("custom page: got %q", got)
	}
}

func TestCP1148Euro(t *testing.T) {
	base := mustDec(t, "cp500", TrimNone)
	eu := mustDec(t, "cp1148", TrimNone)
	if got := base.String([]byte{0x9F}); got != "\u00A4" {
		t.Errorf("cp500[0x9F]: got %q want ¤", got)
	}
	if got := eu.String([]byte{0x9F}); got != "\u20AC" {
		t.Errorf("cp1148[0x9F]: got %q want €", got)
	}
	if base.String([]byte{0xC1}) != eu.String([]byte{0xC1}) {
		t.Error("cp500/cp1148 diverge at 0xC1 (A)")
	}
}
