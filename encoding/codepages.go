package encoding

import "golang.org/x/text/encoding/charmap"

// This file holds the EBCDIC code pages not shipped by golang.org/x/text: the
// Latin-1 national pages cp273/277/278/280/284/285/297/500/871 and their euro
// updates cp1141-cp1149. Each is the cp037 control range (0x00-0x3F, identical
// across these pages) from golang.org/x/text plus the printable range
// (0x40-0xFF) in codepages_table.go, which tools/ucm2go.py generates from the
// ICU .ucm mapping files (IBM's CDRA mappings). Nothing here is entered by
// hand; regenerate codepages_table.go rather than editing it.

// buildFromPrintable composes a full 256-rune table: cp037 controls + the given
// printable range for 0x40-0xFF.
func buildFromPrintable(printable *[192]rune) *[256]rune {
	var t [256]rune
	for b := 0; b < 0x40; b++ {
		t[b] = charmap.CodePage037.DecodeByte(byte(b))
	}
	for i := 0; i < 192; i++ {
		t[0x40+i] = printable[i]
	}
	return &t
}

var (
	cp273  = buildFromPrintable(&cp273Printable)  // Germany / Austria
	cp1141 = buildFromPrintable(&cp1141Printable) // cp273 euro update
	cp277  = buildFromPrintable(&cp277Printable)  // Denmark / Norway
	cp1142 = buildFromPrintable(&cp1142Printable) // cp277 euro update
	cp278  = buildFromPrintable(&cp278Printable)  // Finland / Sweden
	cp1143 = buildFromPrintable(&cp1143Printable) // cp278 euro update
	cp280  = buildFromPrintable(&cp280Printable)  // Italy
	cp1144 = buildFromPrintable(&cp1144Printable) // cp280 euro update
	cp284  = buildFromPrintable(&cp284Printable)  // Spain / Latin America
	cp1145 = buildFromPrintable(&cp1145Printable) // cp284 euro update
	cp285  = buildFromPrintable(&cp285Printable)  // United Kingdom / Ireland
	cp1146 = buildFromPrintable(&cp1146Printable) // cp285 euro update
	cp297  = buildFromPrintable(&cp297Printable)  // France
	cp1147 = buildFromPrintable(&cp1147Printable) // cp297 euro update
	cp500  = buildFromPrintable(&cp500Printable)  // International
	cp1148 = buildFromPrintable(&cp1148Printable) // cp500 euro update
	cp871  = buildFromPrintable(&cp871Printable)  // Iceland
	cp1149 = buildFromPrintable(&cp1149Printable) // cp871 euro update
)
