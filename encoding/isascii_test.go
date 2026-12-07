package encoding

import "testing"

func TestDecoderIsASCII(t *testing.T) {
	for _, cp := range []string{"ascii", "US-ASCII", " latin1 ", "iso-8859-1", "iso8859-1", "windows-1252", "cp1252", "1252"} {
		d, err := NewDecoder(cp, true)
		if err != nil || !d.IsASCII() {
			t.Errorf("%q: IsASCII false (%v)", cp, err)
		}
	}
	for _, cp := range []string{"", "cp037", "cp1047", "cp1140", "cp500", "cp273", "cp1149"} {
		d, err := NewDecoder(cp, true)
		if err != nil || d.IsASCII() {
			t.Errorf("%q: IsASCII true (%v)", cp, err)
		}
	}
	var nilDec *Decoder
	if nilDec.IsASCII() {
		t.Error("nil Decoder reported ASCII")
	}
	Register("test-custom-ascii-check", [256]rune{})
	if d, err := NewDecoder("test-custom-ascii-check", false); err != nil || d.IsASCII() {
		t.Errorf("a registered page is EBCDIC: %v", err)
	}
}
