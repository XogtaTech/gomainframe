// Package encoding converts EBCDIC bytes to UTF-8 text.
//
// Character mappings come from the golang.org/x/text code-page tables and from
// tables derived from the published IBM CCSID references, so they are correct by
// construction rather than hand-entered. cp037 is the US/Canada page and the
// default; the Latin-1 national family (cp273, cp277, cp278, cp280, cp284,
// cp285, cp297, cp500, cp871), their euro variants (cp1140-cp1149) and cp1047
// are all built in.
//
// A page that is not built in can be added at runtime with Register. The mixed
// single/double-byte East Asian host pages are handled by MixedDecoder; their
// tables are generated from ICU .ucm files rather than compiled in, because each
// runs to thousands of code points.
package encoding

import (
	"fmt"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

// TrimPolicy implements the standard string_trimming option.
type TrimPolicy int

// The trim policies for alphanumeric fields. Mainframe text is fixed-width and
// space-padded, so some trimming is almost always wanted.
//
// Note the zero value is TrimBoth, not TrimNone: a zero-valued TrimPolicy trims
// both ends. Construct decoders through NewDecoder or NewDecoderWithPolicy
// rather than relying on the zero value.
const (
	TrimBoth    TrimPolicy = iota // strip leading and trailing spaces and NULs
	TrimNone                      // keep the field exactly as stored
	TrimLeft                      // strip leading spaces and NULs only
	TrimRight                     // strip trailing spaces and NULs only
	TrimKeepAll                   // synonym for TrimNone, for callers mirroring string_trimming=keep_all
)

// customPages holds user-registered EBCDIC→Unicode tables.
var customPages = map[string]*[256]rune{}

// Register adds a custom code page as a full 256-entry byte→rune table. It lets
// callers support EBCDIC pages beyond the built-in set (cp037, cp1047, the
// Latin-1 national pages cp273/277/278/280/284/285/297/500/871 and their euro
// variants cp1140-cp1149) without a JVM-style class.
func Register(name string, table [256]rune) {
	t := table
	customPages[strings.ToLower(strings.TrimSpace(name))] = &t
}

// Decoder converts alphanumeric EBCDIC fields to Go strings.
type Decoder struct {
	decodeByte func(byte) rune
	policy     TrimPolicy
	ascii      bool // an ASCII-family page: digits are 0x30-0x39, not 0xF0-0xF9
}

// IsASCII reports whether d decodes an ASCII-family code page (ascii,
// us-ascii, latin1/ISO-8859-1, windows-1252) rather than an EBCDIC one. A
// caller checking zoned-decimal bytes strictly needs it: the digit zone is
// 0x3 in these pages and 0xF in EBCDIC. A nil Decoder is not ASCII.
func (d *Decoder) IsASCII() bool { return d != nil && d.ascii }

// NewDecoder returns a Decoder for the named code page. trimRight=true maps to
// TrimRight, false to TrimNone (kept for existing callers).
func NewDecoder(codePage string, trimRight bool) (*Decoder, error) {
	p := TrimNone
	if trimRight {
		p = TrimRight
	}
	return NewDecoderWithPolicy(codePage, p)
}

// cp500 (IBM500 "International") is not shipped by x/text. We derive it from the
// authoritative cp037 (US) table and override only the byte positions where
// IBM500 differs from IBM037 — the set {¢ | ! ¬ ^ [ ]} is rearranged across 7
// positions. Each target value is verified against the Compart IBM500 charset
// reference (https://www.compart.com/en/unicode/charsets/IBM500). Deriving from
// the library base keeps all 249 other positions (controls, letters, digits,
// punctuation) authoritative rather than hand-entered.
var cp500 = buildCP500()

// cp1148 is the euro update of cp500 (International): ¤ (0x9F) → €.
var cp1148 = withEuro256(cp500)

func buildCP500() *[256]rune {
	var t [256]rune
	for b := 0; b < 256; b++ {
		t[b] = charmap.CodePage037.DecodeByte(byte(b))
	}
	t[0x4A] = 0x005B // [   (IBM037: ¢)
	t[0x4F] = 0x0021 // !   (IBM037: |)
	t[0x5A] = 0x005D // ]   (IBM037: !)
	t[0x5F] = 0x005E // ^   (IBM037: ¬)
	t[0xB0] = 0x00A2 // ¢   (IBM037: ^)
	t[0xBA] = 0x00AC // ¬   (IBM037: [)
	t[0xBB] = 0x007C // |   (IBM037: ])
	return &t
}

// NewDecoderWithPolicy returns a Decoder with an explicit trim policy.
func NewDecoderWithPolicy(codePage string, policy TrimPolicy) (*Decoder, error) {
	switch strings.ToLower(strings.TrimSpace(codePage)) {
	case "ascii", "us-ascii":
		return &Decoder{decodeByte: func(b byte) rune { return rune(b) }, policy: policy, ascii: true}, nil
	case "latin1", "iso-8859-1", "iso8859-1":
		return &Decoder{decodeByte: charmap.ISO8859_1.DecodeByte, policy: policy, ascii: true}, nil
	case "windows-1252", "cp1252", "1252":
		return &Decoder{decodeByte: charmap.Windows1252.DecodeByte, policy: policy, ascii: true}, nil
	case "cp500", "ibm500", "500":
		return &Decoder{decodeByte: func(b byte) rune { return cp500[b] }, policy: policy}, nil
	case "cp1148", "ibm1148", "1148":
		return &Decoder{decodeByte: func(b byte) rune { return cp1148[b] }, policy: policy}, nil
	case "cp273", "ibm273", "273":
		return &Decoder{decodeByte: func(b byte) rune { return cp273[b] }, policy: policy}, nil
	case "cp1141", "ibm1141", "1141":
		return &Decoder{decodeByte: func(b byte) rune { return cp1141[b] }, policy: policy}, nil
	case "cp277", "ibm277", "277":
		return &Decoder{decodeByte: func(b byte) rune { return cp277[b] }, policy: policy}, nil
	case "cp1142", "ibm1142", "1142":
		return &Decoder{decodeByte: func(b byte) rune { return cp1142[b] }, policy: policy}, nil
	case "cp278", "ibm278", "278":
		return &Decoder{decodeByte: func(b byte) rune { return cp278[b] }, policy: policy}, nil
	case "cp1143", "ibm1143", "1143":
		return &Decoder{decodeByte: func(b byte) rune { return cp1143[b] }, policy: policy}, nil
	case "cp280", "ibm280", "280":
		return &Decoder{decodeByte: func(b byte) rune { return cp280[b] }, policy: policy}, nil
	case "cp1144", "ibm1144", "1144":
		return &Decoder{decodeByte: func(b byte) rune { return cp1144[b] }, policy: policy}, nil
	case "cp284", "ibm284", "284":
		return &Decoder{decodeByte: func(b byte) rune { return cp284[b] }, policy: policy}, nil
	case "cp1145", "ibm1145", "1145":
		return &Decoder{decodeByte: func(b byte) rune { return cp1145[b] }, policy: policy}, nil
	case "cp285", "ibm285", "285":
		return &Decoder{decodeByte: func(b byte) rune { return cp285[b] }, policy: policy}, nil
	case "cp1146", "ibm1146", "1146":
		return &Decoder{decodeByte: func(b byte) rune { return cp1146[b] }, policy: policy}, nil
	case "cp297", "ibm297", "297":
		return &Decoder{decodeByte: func(b byte) rune { return cp297[b] }, policy: policy}, nil
	case "cp1147", "ibm1147", "1147":
		return &Decoder{decodeByte: func(b byte) rune { return cp1147[b] }, policy: policy}, nil
	case "cp871", "ibm871", "871":
		return &Decoder{decodeByte: func(b byte) rune { return cp871[b] }, policy: policy}, nil
	case "cp1149", "ibm1149", "1149":
		return &Decoder{decodeByte: func(b byte) rune { return cp1149[b] }, policy: policy}, nil
	}
	if t, ok := customPages[strings.ToLower(strings.TrimSpace(codePage))]; ok {
		tbl := t
		return &Decoder{decodeByte: func(b byte) rune { return tbl[b] }, policy: policy}, nil
	}
	cm, err := charmapFor(codePage)
	if err != nil {
		return nil, err
	}
	return &Decoder{decodeByte: cm.DecodeByte, policy: policy}, nil
}

// eastAsianHostPages are the mixed SBCS/DBCS host CCSIDs the DBCS engine in
// dbcs.go supports. Their repertoires run to thousands of code points and are
// not compiled in: a table is generated from the ICU .ucm file by
// tools/ucm2go.py and registered via RegisterDBCS. Naming them here turns an
// opaque "unsupported code page" into a pointer at the generator.
var eastAsianHostPages = map[string]string{
	"cp930": "Japanese (Katakana)", "cp939": "Japanese (Latin)",
	"cp933": "Korean", "cp935": "Simplified Chinese", "cp937": "Traditional Chinese",
	"ibm930": "Japanese (Katakana)", "ibm939": "Japanese (Latin)",
	"ibm933": "Korean", "ibm935": "Simplified Chinese", "ibm937": "Traditional Chinese",
}

func charmapFor(cp string) (*charmap.Charmap, error) {
	name := strings.ToLower(strings.TrimSpace(cp))
	switch name {
	case "", "cp037", "ibm037", "037":
		return charmap.CodePage037, nil
	case "cp1047", "ibm1047", "1047":
		return charmap.CodePage1047, nil
	case "cp1140", "ibm1140", "1140":
		return charmap.CodePage1140, nil
	}
	if lang, ok := eastAsianHostPages[name]; ok {
		return nil, fmt.Errorf("encoding: %s is the mixed SBCS/DBCS host page for %s; its table is not compiled in — generate one with tools/ucm2go.py and register it with RegisterDBCS", cp, lang)
	}
	return nil, fmt.Errorf("encoding: unsupported code page %q (built-in: cp037, cp273, cp277, cp278, cp280, cp284, cp285, cp297, cp500, cp871, cp1047, cp1140–cp1149; others via Register)", cp)
}

const trimCut = " \x00"

// String decodes an EBCDIC byte slice to UTF-8, applying the trim policy.
func (d *Decoder) String(raw []byte) string {
	out := make([]rune, 0, len(raw))
	for _, b := range raw {
		out = append(out, d.decodeByte(b))
	}
	s := string(out)
	switch d.policy {
	case TrimBoth:
		return strings.Trim(s, trimCut)
	case TrimLeft:
		return strings.TrimLeft(s, trimCut)
	case TrimRight:
		return strings.TrimRight(s, trimCut)
	default:
		return s
	}
}
