package encoding

import (
	"errors"
	"testing"
)

// builtinPages is every single-byte page NewDecoder knows by name.
var builtinPages = []string{
	"cp037", "cp1047", "cp1140", "cp273", "cp1141", "cp277", "cp1142",
	"cp278", "cp1143", "cp280", "cp1144", "cp284", "cp1145", "cp285", "cp1146",
	"cp297", "cp1147", "cp500", "cp1148", "cp871", "cp1149",
	"ascii", "latin1", "windows-1252",
}

var unassigned1252 = map[byte]bool{0x81: true, 0x8D: true, 0x8F: true, 0x90: true, 0x9D: true}

// TestEncoderInvertsDecoder holds every built-in page to the property the
// writer depends on: each byte decodes to a rune that encodes back to the same
// byte. A page that broke it would make some byte unwritable.
func TestEncoderInvertsDecoder(t *testing.T) {
	for _, page := range builtinPages {
		d, err := NewDecoderWithPolicy(page, TrimNone)
		if err != nil {
			t.Fatal(err)
		}
		e, err := NewEncoder(page)
		if err != nil {
			t.Fatal(err)
		}
		bad := 0
		for b := 0; b < 256; b++ {
			r := d.decodeByte(byte(b))
			if page == "windows-1252" && unassigned1252[byte(b)] {
				// Unassigned in windows-1252: the decoder reads U+FFFD, so
				// no text can ask for these bytes.
				if r != 0xFFFD {
					t.Errorf("windows-1252 0x%02X: want U+FFFD, got U+%04X", b, r)
				}
				continue
			}
			got, ok := e.Byte(r)
			if !ok || got != byte(b) {
				bad++
				if bad < 4 {
					t.Errorf("%s: byte 0x%02X decodes to U+%04X which encodes to 0x%02X (ok=%v)", page, b, r, got, ok)
				}
			}
		}
	}
}

func TestEncoderSpaceAndErrors(t *testing.T) {
	e, _ := NewEncoder("cp037")
	if e.Space() != 0x40 || e.Sub() != 0x3F || e.IsASCII() {
		t.Fatalf("cp037 space/sub: %x %x", e.Space(), e.Sub())
	}
	b, err := e.Bytes("AZ az09 é")
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0xC1, 0xE9, 0x40, 0x81, 0xA9, 0xF0, 0xF9, 0x40, 0x51}
	if string(b) != string(want) {
		t.Fatalf("got % X want % X", b, want)
	}
	_, err = e.Bytes("ok€")
	var ue *UnmappableError
	if !errors.As(err, &ue) || ue.Rune != '€' || ue.Pos != 2 {
		t.Fatalf("want unmappable euro at 2, got %v", err)
	}
	if got := e.Substitute("a€"); string(got) != "\x81\x3F" {
		t.Fatalf("substitute: % X", got)
	}
	e1140, _ := NewEncoder("cp1140")
	if b, err := e1140.Bytes("€"); err != nil || b[0] != 0x9F {
		t.Fatalf("cp1140 euro: % X %v", b, err)
	}
	a, _ := NewEncoder("ascii")
	if a.Space() != 0x20 || !a.IsASCII() {
		t.Fatal("ascii space")
	}
	if _, err := NewEncoder("cp9999"); err == nil {
		t.Fatal("unknown page accepted")
	}
}

func TestMixedEncoderRoundTrip(t *testing.T) {
	RegisterDBCS("cp037", DBCSTable{0x4481: 'あ', 0x4482: 'い'}, "test-mixed-enc")
	m, err := NewMixedEncoder("test-mixed-enc")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Mixed("Aあい B")
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0xC1, 0x0E, 0x44, 0x81, 0x44, 0x82, 0x0F, 0x40, 0xC2}
	if string(b) != string(want) {
		t.Fatalf("mixed: % X", b)
	}
	md, _ := NewMixedDecoder("test-mixed-enc", TrimNone)
	if got := md.DecodeMixed(b); got != "Aあい B" {
		t.Fatalf("decode back: %q", got)
	}
	d, err := m.Double("いあ　")
	if err != nil || string(d) != "\x44\x82\x44\x81\x40\x40" {
		t.Fatalf("double: % X %v", d, err)
	}
	if _, err := m.Double("A"); err == nil {
		t.Fatal("single-byte char accepted in a pure double-byte field")
	}
	if _, err := m.Mixed("漢"); err == nil {
		t.Fatal("unmapped char accepted")
	}
	if m.SBCS() == nil {
		t.Fatal("no sbcs")
	}
	if _, err := NewMixedEncoder("nope"); err == nil {
		t.Fatal("unregistered page accepted")
	}
}
