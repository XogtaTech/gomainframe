package canon

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/encode"
	"github.com/xogtatech/gomainframe/encoding"
)

func mustCodec(t *testing.T, cb string, opt EncodeOptions) *Codec {
	t.Helper()
	c, err := NewCodec(cb, opt)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func hx(b []byte) string { return strings.ToUpper(hex.EncodeToString(b)) }

const allTypes = `
       01  REC.
           05  T-TEXT      PIC X(6).
           05  T-ALPHA     PIC A(3).
           05  T-ZU        PIC 9(3).
           05  T-ZS        PIC S9(3).
           05  T-ZL        PIC S9(3) SIGN LEADING.
           05  T-SSL       PIC S9(3) SIGN LEADING SEPARATE.
           05  T-SST       PIC S9(3) SIGN TRAILING SEPARATE.
           05  T-ZV        PIC S9(3)V99.
           05  T-PK        PIC S9(5)V99 COMP-3.
           05  T-PKU       PIC 9(4) COMP-3.
           05  T-P3U       PIC 9(4) COMP-3U.
           05  T-BH        PIC S9(4) COMP.
           05  T-BF        PIC 9(9) BINARY.
           05  T-BD        PIC S9(18) COMP-4.
           05  T-N5        PIC S9(4) COMP-5.
           05  T-C9        PIC S9(4) COMP-9.
           05  T-F1        COMP-1.
           05  T-F2        COMP-2.
           05  T-UP        PIC 9(2)PPP.
           05  T-DOWN      PIC PPP9(2).
           05  T-PT        PIC S9(3).99.
           05  FILLER      PIC X(2).
           05  T-GRP.
               10  T-G1    PIC X(2).
               10  T-G2    PIC 9(2) COMP-3 OCCURS 2.
`

// TestEncodeEveryType writes a row covering every supported field type and
// checks the exact bytes, then decodes them back to the same values.
func TestEncodeEveryType(t *testing.T) {
	row := map[string]any{
		"t_text": "Hi", "t_alpha": "ABC", "t_zu": 7, "t_zs": -12, "t_zl": -5, "t_ssl": -12, "t_sst": 34,
		"t_zv": "-1.5", "t_pk": "12345.67", "t_pku": 42, "t_p3u": "1234", "t_bh": -2, "t_bf": 999999999,
		"t_bd": "-999999999999999999", "t_n5": -32768, "t_c9": 258, "t_f1": 1.5, "t_f2": -0.25,
		"t_up": 42000, "t_down": "0.00042", "t_pt": "-305.03",
		"t_grp": map[string]any{"t_g1": "Z", "t_g2": []any{1, 99}},
	}
	opt := DefaultEncode()
	opt.TrimRight = true
	c := mustCodec(t, allTypes, opt)
	b, err := c.Encode(row)
	if err != nil {
		t.Fatal(err)
	}
	want := "C88940404040 C1C2C3 F0F0F7 F0F1D2 D0F0F5 60F0F1F2 F0F3F44E F0F0F1F5D0 1234567C 00042F 1234 FFFE 3B9AC9FF F21F494C589C0001 8000 0201 3FC00000 BFD0000000000000 F4F2 F4F2 F3F0F54BF0D3 4040 E940 001F 099F"
	want = strings.ReplaceAll(want, " ", "")
	if hx(b) != want {
		t.Fatalf("bytes\n got  %s\n want %s", hx(b), want)
	}
	back, err := c.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	exp := map[string]any{
		"t_text": "Hi", "t_alpha": "ABC", "t_zu": int64(7), "t_zs": int64(-12), "t_zl": int64(-5), "t_ssl": int64(-12),
		"t_sst": int64(34), "t_zv": "-1.50", "t_pk": "12345.67", "t_pku": int64(42), "t_p3u": int64(1234), "t_bh": int64(-2),
		"t_bf": int64(999999999), "t_bd": int64(-999999999999999999), "t_n5": int64(-32768), "t_c9": int64(258),
		"t_f1": 1.5, "t_f2": -0.25, "t_up": int64(42000), "t_down": "0.00042", "t_pt": "-305.03", "filler_1": "",
		"t_grp": map[string]any{"t_g1": "Z", "t_g2": []any{int64(1), int64(99)}},
	}
	if !reflect.DeepEqual(back, exp) {
		t.Fatalf("decoded\n got  %#v\n want %#v", back, exp)
	}
}

// TestEncodeTruncSemantics: COMP/COMP-4/BINARY follow TRUNC(STD) unless
// TruncBin; COMP-5 always has the full binary range.
func TestEncodeTruncSemantics(t *testing.T) {
	cb := "01 R.\n 05 A PIC S9(4) COMP.\n 05 B PIC S9(4) COMP-5.\n"
	c := mustCodec(t, cb, DefaultEncode())
	_, err := c.Encode(map[string]any{"a": 10000, "b": 1})
	var ee *EncodeError
	if !errors.As(err, &ee) || ee.Field != "A" || !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("COMP above PIC: %v", err)
	}
	if b, err := c.Encode(map[string]any{"a": 9999, "b": 32767}); err != nil || hx(b) != "270F7FFF" {
		t.Fatalf("%s %v", hx(b), err)
	}
	if _, err := c.Encode(map[string]any{"a": 1, "b": 32768}); !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("COMP-5 above halfword: %v", err)
	}
	opt := DefaultEncode()
	opt.TruncBin = true
	c = mustCodec(t, cb, opt)
	if b, err := c.Encode(map[string]any{"a": 32767, "b": 0}); err != nil || hx(b) != "7FFF0000" {
		t.Fatalf("TruncBin: %s %v", hx(b), err)
	}
}

func TestEncodeTextPolicies(t *testing.T) {
	cb := "01 R.\n 05 A PIC X(3).\n"
	c := mustCodec(t, cb, DefaultEncode())
	if _, err := c.Encode(map[string]any{"a": "ABCD"}); !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("overflow: %v", err)
	}
	if _, err := c.Encode(map[string]any{"a": "€"}); err == nil || !strings.Contains(err.Error(), "not in code page") {
		t.Fatalf("unmappable: %v", err)
	}
	if b, _ := c.Encode(map[string]any{"a": " a"}); hx(b) != "408140" {
		t.Fatalf("leading space kept: %s", hx(b))
	}
	if b, _ := c.Encode(map[string]any{"a": 12}); hx(b) != "F1F240" {
		t.Fatalf("number as text: %s", hx(b))
	}
	opt := DefaultEncode()
	opt.TextOverflow, opt.Unmappable = "truncate", "substitute"
	c = mustCodec(t, cb, opt)
	if b, err := c.Encode(map[string]any{"a": "ABCD"}); err != nil || hx(b) != "C1C2C3" {
		t.Fatalf("truncate: %s %v", hx(b), err)
	}
	if b, err := c.Encode(map[string]any{"a": "a€"}); err != nil || hx(b) != "813F40" {
		t.Fatalf("substitute: %s %v", hx(b), err)
	}
	for _, bad := range []EncodeOptions{{TextOverflow: "x"}, {Unmappable: "x"}, {OnMissing: "x"}, {Filler: "x"}} {
		bad.Options = Default()
		if _, err := NewCodec(cb, bad); err == nil {
			t.Fatalf("bad option accepted: %+v", bad)
		}
	}
}

// TestEncodeEveryCodePage writes text through every built-in page and reads
// it back: each page's printable repertoire round-trips.
func TestEncodeEveryCodePage(t *testing.T) {
	pages := []string{"cp037", "cp1047", "cp1140", "cp273", "cp1141", "cp277", "cp1142", "cp278", "cp1143",
		"cp280", "cp1144", "cp284", "cp1145", "cp285", "cp1146", "cp297", "cp1147", "cp500", "cp1148",
		"cp871", "cp1149", "ascii", "latin1", "windows-1252"}
	for _, page := range pages {
		d, _ := encoding.NewDecoder(page, false)
		var sb strings.Builder
		for b := 0x40; b < 0x100; b++ {
			if r := []rune(d.String([]byte{byte(b)}))[0]; r != 0xFFFD {
				sb.WriteRune(r)
			}
		}
		text := sb.String()
		n := len([]rune(text))
		cb := "01 R.\n 05 A PIC X(" + itoa(n+2) + ").\n"
		opt := DefaultEncode()
		opt.CodePage = page
		opt.TrimRight = false
		c := mustCodec(t, cb, opt)
		rec, err := c.Encode(map[string]any{"a": text})
		if err != nil {
			t.Fatalf("%s: %v", page, err)
		}
		back, _ := c.Decode(rec)
		sp := " "
		if got := back["a"].(string); got != text+sp+sp {
			t.Fatalf("%s: text did not round-trip", page)
		}
	}
}

func itoa(n int) string { return big.NewInt(int64(n)).String() }

func TestEncodeMissingAndFiller(t *testing.T) {
	cb := "01 R.\n 05 A PIC X(2).\n 05 FILLER PIC X(2).\n 05 N PIC 9(2).\n 05 P PIC S9(3) COMP-3.\n"
	c := mustCodec(t, cb, DefaultEncode())
	_, err := c.Encode(map[string]any{"a": "x"})
	if !errors.Is(err, ErrMissing) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := c.Encode(map[string]any{"a": "x", "n": "", "p": 1}); !errors.Is(err, ErrMissing) {
		t.Fatal("an empty numeric cell is missing")
	}
	cases := map[string]string{
		"default":    "A7404040 F0F0 000C",
		"spaces":     "A7404040 4040 4040",
		"low-values": "A7404040 0000 0000",
	}
	for policy, want := range cases {
		opt := DefaultEncode()
		opt.OnMissing = policy
		c := mustCodec(t, cb, opt)
		b, err := c.Encode(map[string]any{"a": "x"})
		if err != nil || hx(b) != strings.ReplaceAll(want, " ", "") {
			t.Errorf("%s: %s %v", policy, hx(b), err)
		}
	}
	opt := DefaultEncode()
	opt.Filler = "low-values"
	c = mustCodec(t, cb, opt)
	if b, _ := c.Encode(map[string]any{"a": "x", "n": 1, "p": 1}); hx(b) != "A7400000F0F1001C" {
		t.Fatalf("filler low-values: %s", hx(b))
	}
	// A FILLER that has a value in the row (decoded with fillers kept) is written.
	if b, _ := c.Encode(map[string]any{"a": "x", "filler_1": "..", "n": 1, "p": 1}); hx(b) != "A7404B4BF0F1001C" {
		t.Fatalf("filler value: %s", hx(b))
	}
}

func TestEncodeRedefines(t *testing.T) {
	cb := `01 R.
  05 K PIC X.
  05 SMALL PIC X(2).
  05 BIG REDEFINES SMALL PIC X(4).
  05 NUM REDEFINES SMALL PIC 9(4).
  05 T PIC X.`
	c := mustCodec(t, cb, DefaultEncode())
	// Longest member with a value wins.
	b, err := c.Encode(map[string]any{"k": "A", "small": "ab", "big": "wxyz", "t": "Z"})
	if err != nil || hx(b) != "C1A6A7A8A9E9" {
		t.Fatalf("longest: %s %v", hx(b), err)
	}
	// Only one member supplied: that one, the rest of the area filled.
	b, _ = c.Encode(map[string]any{"k": "A", "small": "ab", "t": "Z"})
	if hx(b) != "C181824040E9" {
		t.Fatalf("only member: %s", hx(b))
	}
	// Nil members (a multisegment decode) do not count as present.
	b, _ = c.Encode(map[string]any{"k": "A", "small": nil, "big": nil, "num": 12, "t": "Z"})
	if hx(b) != "C1F0F0F1F2E9" {
		t.Fatalf("non-nil member: %s", hx(b))
	}
	// An explicit choice beats the rule.
	opt := DefaultEncode()
	opt.RedefineChoice = map[string]string{"SMALL": "NUM"}
	c = mustCodec(t, cb, opt)
	b, _ = c.Encode(map[string]any{"k": "A", "small": "ab", "big": "wxyz", "num": 7, "t": "Z"})
	if hx(b) != "C1F0F0F0F7E9" {
		t.Fatalf("choice: %s", hx(b))
	}
	// The segment map picks the view.
	opt = DefaultEncode()
	opt.SegmentField = "K"
	opt.RedefineSegmentIdMap = map[string]string{"SMALL": "S", "BIG": "B", "NUM": "N"}
	c = mustCodec(t, cb, opt)
	b, _ = c.Encode(map[string]any{"k": "N", "small": "ab", "big": "wxyz", "num": 7, "t": "Z"})
	if hx(b) != "D5F0F0F0F7E9" {
		t.Fatalf("segment: %s", hx(b))
	}
}

const odoCB = `01 R.
  05 CNT PIC 9(2).
  05 ITEMS OCCURS 0 TO 4 TIMES DEPENDING ON CNT.
     10 CODE PIC X(2).
     10 QTY PIC S9(3) COMP-3.
  05 TAIL PIC X.`

func TestEncodeODO(t *testing.T) {
	opt := DefaultEncode()
	opt.RecordFormat = "rdw"
	c := mustCodec(t, odoCB, opt)
	items := []any{map[string]any{"code": "AA", "qty": 1}, map[string]any{"code": "BB", "qty": -2}}
	// The counter is set from the table.
	b, err := c.Encode(map[string]any{"items": items, "tail": "Z"})
	if err != nil || hx(b) != "F0F2C1C1001CC2C2002DE9" {
		t.Fatalf("odo: %s %v", hx(b), err)
	}
	back, _ := c.Decode(b)
	if back["cnt"] != int64(2) || len(back["items"].([]any)) != 2 || back["tail"] != "Z" {
		t.Fatalf("decoded %v", back)
	}
	// A counter that disagrees with the table is refused; one that agrees is fine.
	if _, err := c.Encode(map[string]any{"cnt": 3, "items": items, "tail": "Z"}); err == nil {
		t.Fatal("conflicting counter accepted")
	}
	if _, err := c.Encode(map[string]any{"cnt": 2, "items": items, "tail": "Z"}); err != nil {
		t.Fatal(err)
	}
	// Empty table, and too many elements.
	if b, err := c.Encode(map[string]any{"items": []any{}, "tail": "Z"}); err != nil || hx(b) != "F0F0E9" {
		t.Fatalf("empty: %s %v", hx(b), err)
	}
	five := []any{items[0], items[0], items[0], items[0], items[0]}
	if _, err := c.Encode(map[string]any{"items": five, "tail": "Z"}); !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("over max: %v", err)
	}
	// Through the framing, as a file.
	var buf bytes.Buffer
	e, _ := NewEncoder(odoCB, &buf, opt)
	_ = e.Write(map[string]any{"items": items, "tail": "Z"})
	_ = e.Write(map[string]any{"items": items[:1], "tail": "Y"})
	_ = e.Close()
	rows, err := DecodeFile(odoCB, buf.Bytes(), opt.Options)
	if err != nil || len(rows) != 2 || rows[1]["cnt"] != int64(1) || rows[1]["tail"] != "Y" {
		t.Fatalf("file: %v %v", rows, err)
	}
}

func TestEncodeNestedODOInOccurs(t *testing.T) {
	cb := `01 R.
  05 N PIC 9.
  05 G OCCURS 1 TO 3 DEPENDING ON N.
     10 M PIC 9.
     10 V PIC X OCCURS 0 TO 3 DEPENDING ON M.`
	opt := DefaultEncode()
	opt.RecordFormat = "rdw"
	c := mustCodec(t, cb, opt)
	row := map[string]any{"g": []any{map[string]any{"v": []any{"a", "b"}}, map[string]any{"v": []any{"c"}}}}
	b, err := c.Encode(row)
	if err != nil || hx(b) != "F2F28182F183" {
		t.Fatalf("%s %v", hx(b), err)
	}
	back, err := c.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back["g"], []any{map[string]any{"m": int64(2), "v": []any{"a", "b"}}, map[string]any{"m": int64(1), "v": []any{"c"}}}) {
		t.Fatalf("%v", back)
	}
}

func TestEncodeOccursAndGroups(t *testing.T) {
	cb := "01 R.\n 05 G OCCURS 2.\n  10 A PIC X.\n  10 B PIC 9.\n"
	c := mustCodec(t, cb, DefaultEncode())
	b, err := c.Encode(map[string]any{"g": []any{map[string]any{"a": "x", "b": 1}, map[string]any{"a": "y", "b": 2}}})
	if err != nil || hx(b) != "A7F1A8F2" {
		t.Fatalf("%s %v", hx(b), err)
	}
	// CSV carries a group or table as JSON text in a cell.
	b, err = c.Encode(map[string]any{"g": `[{"a":"x","b":1},{"a":"y","b":2}]`})
	if err != nil || hx(b) != "A7F1A8F2" {
		t.Fatalf("json cell: %s %v", hx(b), err)
	}
	if _, err := c.Encode(map[string]any{"g": []any{map[string]any{"a": "x", "b": 1}}}); !errors.Is(err, ErrMissing) {
		t.Fatalf("short table: %v", err)
	}
	if _, err := c.Encode(map[string]any{"g": "nope"}); err == nil {
		t.Fatal("non-list accepted")
	}
	var ee *EncodeError
	_, err = c.Encode(map[string]any{"g": []any{map[string]any{"a": "x", "b": 1}, map[string]any{"a": "y", "b": 12}}})
	if !errors.As(err, &ee) || ee.Field != "G(2).B" {
		t.Fatalf("field path: %v", err)
	}
}

func TestEncodeNamesAndUnknown(t *testing.T) {
	cb := "01 R.\n 05 CUST-ID PIC 9(3).\n"
	c := mustCodec(t, cb, DefaultEncode())
	for _, k := range []string{"cust_id", "CUST-ID", "Cust_Id"} {
		if b, err := c.Encode(map[string]any{k: 5, "other": 1, "record_id": 9}); err != nil || hx(b) != "F0F0F5" {
			t.Fatalf("%s: %s %v", k, hx(b), err)
		}
	}
	opt := DefaultEncode()
	opt.RejectUnknown = true
	c = mustCodec(t, cb, opt)
	if _, err := c.Encode(map[string]any{"cust_id": 5, "other": 1}); err == nil {
		t.Fatal("unknown column accepted")
	}
	if _, err := c.Encode(map[string]any{"cust_id": 5, "record_id": 1, "cust_id_debug": "x"}); err != nil {
		t.Fatalf("generated columns: %v", err)
	}
	// SchemaKeepOriginal wraps the row under the record name.
	if b, err := c.Encode(map[string]any{"r": map[string]any{"cust_id": 7}}); err != nil || hx(b) != "F0F0F7" {
		t.Fatalf("keep original: %s %v", hx(b), err)
	}
}

func TestEncodeValueTypes(t *testing.T) {
	cb := "01 R.\n 05 A PIC S9(5)V99 COMP-3.\n"
	c := mustCodec(t, cb, DefaultEncode())
	for _, v := range []any{"123.4", 123.4, float32(123.4), json.Number("123.40"), big.NewRat(1234, 10), "1.234E2"} {
		b, err := c.Encode(map[string]any{"a": v})
		if err != nil || hx(b) != "0012340C" {
			t.Errorf("%T %v: %s %v", v, v, hx(b), err)
		}
	}
	for _, v := range []any{true, "12x", big.NewRat(1, 3), []int{1}} {
		if _, err := c.Encode(map[string]any{"a": v}); err == nil {
			t.Errorf("%T accepted", v)
		}
	}
	if _, err := c.Encode(map[string]any{"a": "1.234"}); !errors.Is(err, encode.ErrNotRepresentable) {
		t.Fatalf("extra decimals: %v", err)
	}
	opt := DefaultEncode()
	opt.Rounding = encode.RoundHalfUp
	c = mustCodec(t, cb, opt)
	if b, _ := c.Encode(map[string]any{"a": "1.235"}); hx(b) != "0000124C" {
		t.Fatalf("rounded: %s", hx(b))
	}
}

// TestDecoderNormalisations pins down, byte for byte, the inputs the decoder
// reads as one value and the encoder therefore cannot tell apart: they come
// back in the encoder's preferred form. These are the documented exceptions
// to a byte-identical round trip.
func TestDecoderNormalisations(t *testing.T) {
	cases := []struct {
		name, cb, in, out string
		opt               func(*Options)
	}{
		{"zoned positive F sign becomes C", "01 R.\n 05 A PIC S9(3).\n", "F1F2F3", "F1F2C3", nil},
		{"zoned B sign becomes D", "01 R.\n 05 A PIC S9(3).\n", "F1F2B3", "F1F2D3", nil},
		{"zoned negative zero becomes positive", "01 R.\n 05 A PIC S9(3).\n", "F0F0D0", "F0F0C0", nil},
		{"zoned non-F zone on a digit becomes F", "01 R.\n 05 A PIC 9(3).\n", "C1F2F3", "F1F2F3", nil},
		{"packed F sign on a signed field becomes C", "01 R.\n 05 A PIC S9(3) COMP-3.\n", "123F", "123C", nil},
		{"packed A/E signs become C, B becomes D", "01 R.\n 05 A PIC S9(3) COMP-3.\n", "123B", "123D", nil},
		{"packed C sign on an unsigned field becomes F", "01 R.\n 05 A PIC 9(3) COMP-3.\n", "123C", "123F", nil},
		{"text trailing NUL becomes space when trimmed", "01 R.\n 05 A PIC X(3).\n", "C100", "C14040", nil},
		{"unnormalised HFP is normalised", "01 R.\n 05 A COMP-2.\n", "4200100000000000", "4010000000000000",
			func(o *Options) { o.FloatIBM = true }},
	}
	for _, c := range cases {
		opt := DefaultEncode()
		if c.opt != nil {
			c.opt(&opt.Options)
		}
		cd := mustCodec(t, c.cb, opt)
		in, _ := hex.DecodeString(c.in)
		if strings.Contains(c.name, "NUL") {
			in = append(in, 0x00)
		}
		row, err := cd.Decode(in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		out, err := cd.Encode(row)
		if err != nil || hx(out) != c.out {
			t.Errorf("%s: got %s want %s (%v)", c.name, hx(out), c.out, err)
		}
	}
}

// TestEncodeRefusesOutOfPicture: a packed field whose pad nibble is not zero
// decodes to a value wider than its PICTURE, which the encoder refuses rather
// than silently dropping the digit.
func TestEncodeRefusesOutOfPicture(t *testing.T) {
	c := mustCodec(t, "01 R.\n 05 A PIC 9(2) COMP-3.\n", DefaultEncode())
	row, err := c.Decode([]byte{0x91, 0x2F})
	if err != nil || row["a"] != int64(912) {
		t.Fatalf("%v %v", row, err)
	}
	if _, err := c.Encode(row); !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("want overflow, got %v", err)
	}
}

func TestEncoderFramingAndErrors(t *testing.T) {
	cb := "01 R.\n 05 A PIC 9(2).\n 05 B PIC X(2).\n"
	for _, format := range []string{"fixed", "rdw", "bdw"} {
		opt := DefaultEncode()
		opt.RecordFormat = format
		opt.BlockSize = 20 // two 8-byte RDW records per block
		var buf bytes.Buffer
		e, err := NewEncoder(cb, &buf, opt)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 5; i++ {
			r := map[string]any{"a": i, "b": "x"}
			if err := e.Write(r); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		if e.Records() != 5 {
			t.Fatal(e.Records())
		}
		got, err := DecodeFile(cb, buf.Bytes(), opt.Options)
		if err != nil || len(got) != 5 || got[4]["a"] != int64(4) {
			t.Fatalf("%s: %v %v", format, got, err)
		}
		if format == "bdw" && !strings.HasPrefix(hx(buf.Bytes()), "001400000008000") {
			t.Fatalf("bdw layout: %s", hx(buf.Bytes()))
		}
	}
	var buf bytes.Buffer
	e, _ := NewEncoder(cb, &buf, DefaultEncode())
	_ = e.Write(map[string]any{"a": 1, "b": "x"})
	err := e.Write(map[string]any{"a": 100, "b": "x"})
	var ee *EncodeError
	if !errors.As(err, &ee) || ee.Record != 2 || ee.Field != "A" || !strings.Contains(err.Error(), "record 2, field A") {
		t.Fatalf("error detail: %v", err)
	}
	_, err = e.WriteChecked(map[string]any{"a": 3, "b": "y"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestEncodeMultiLayout(t *testing.T) {
	cb := `01 HDR.
  05 H-TYPE PIC X.
  05 H-DATE PIC 9(8).
01 DTL.
  05 D-TYPE PIC X.
  05 D-AMT PIC S9(5)V99 COMP-3.`
	opt := DefaultEncode()
	opt.RecordSelector = &RecordSelector{Offset: 0, Length: 1, Map: map[string]string{"H": "HDR", "D": "DTL"}}
	c := mustCodec(t, cb, opt)
	if _, err := c.Encode(map[string]any{"h_type": "H"}); err == nil {
		t.Fatal("ambiguous layout accepted")
	}
	h, err := c.EncodeAs("HDR", map[string]any{"h_type": "H", "h_date": 20261214})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := c.EncodeAs("dtl", map[string]any{"d_type": "D", "d_amt": "1.00"})
	opt.RecordLength = 9
	var buf bytes.Buffer
	e, _ := NewEncoderFor(mustCodec(t, cb, opt), &buf)
	_ = e.WriteRaw(h)
	_ = e.WriteRaw(d)
	_ = e.Close()
	rows, err := DecodeFile(cb, buf.Bytes(), opt.Options)
	if err != nil || rows[0]["h_date"] != int64(20261214) || rows[1]["d_amt"] != "1.00" {
		t.Fatalf("%v %v", rows, err)
	}
	opt.RecordSelector = &RecordSelector{Field: "H-TYPE", Map: map[string]string{"H": "HDR"}, Default: "DTL"}
	c = mustCodec(t, cb, opt)
	if b, err := c.Encode(map[string]any{"h_type": "H", "h_date": 1}); err != nil || len(b) != 9 {
		t.Fatalf("selector field: %v", err)
	}
}

func TestEncodeNestChildren(t *testing.T) {
	cb := "01 R.\n 05 T PIC X.\n 05 V PIC X(2).\n"
	opt := DefaultEncode()
	opt.SegmentField = "T"
	opt.SegmentIdLevel0 = "R"
	opt.NestChildren = true
	rows := []map[string]any{{"t": "R", "v": "aa", "children": []any{map[string]any{"t": "C", "v": "bb"}}}}
	out, err := EncodeFile(cb, rows, opt)
	if err != nil || hx(out) != "D98181C38282" {
		t.Fatalf("%s %v", hx(out), err)
	}
}

func TestEncodeRecordLengthField(t *testing.T) {
	cb := "01 R.\n 05 L PIC 9(2).\n 05 C PIC X(3).\n"
	opt := DefaultEncode()
	opt.RecordLengthField = "L"
	out, err := EncodeFile(cb, []map[string]any{{"c": "ab"}, {"l": 3, "c": "z"}}, opt)
	if err != nil || hx(out) != "F0F58182 40F0F3A9" {
		if hx(out) != "F0F5818240F0F3A9" {
			t.Fatalf("%s %v", hx(out), err)
		}
	}
	if _, err := EncodeFile(cb, []map[string]any{{"l": 3, "c": "abc"}}, opt); err == nil {
		t.Fatal("data past the record length accepted")
	}
}

// FuzzDecodeEncodeDecode decodes arbitrary bytes against a copybook of every
// numeric type; whenever that succeeds, encoding the row and decoding again
// must give the same row.
func FuzzDecodeEncodeDecode(f *testing.F) {
	cb := `01 R.
  05 A PIC S9(4).
  05 B PIC S9(5)V99 COMP-3.
  05 C PIC S9(4) COMP.
  05 D PIC X(3).
  05 E PIC 9(3) SIGN LEADING SEPARATE.
  05 F PIC 9(4) COMP-3U.
  05 G COMP-2.
  05 H PIC S9(9) COMP-5.`
	f.Add(bytes.Repeat([]byte{0xF0}, 31))
	f.Add([]byte("\xF0\xF0\xF1\xC2\x00\x01\x23\x4D\xFF\xFE\xC1\xC2\xC3\x60\xF0\xF1\xF2\x12\x34\x41\x10\x00\x00\x00\x00\x00\x00\x80\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, rec []byte) {
		for _, fibm := range []bool{false, true} {
			opt := DefaultEncode()
			opt.FloatIBM = fibm
			opt.TrimRight = false
			opt.TruncBin = true
			c, err := NewCodec(cb, opt)
			if err != nil {
				t.Fatal(err)
			}
			if len(rec) != c.RecordLength() {
				return
			}
			row, err := c.Decode(rec)
			if err != nil {
				continue
			}
			if g, ok := row["g"].(float64); ok && (g != g || g > 1e300 || g < -1e300) {
				continue // NaN / Inf, or out of the HFP range on the IEEE side
			}
			out, err := c.Encode(row)
			if err != nil {
				if errors.Is(err, encode.ErrNotRepresentable) || errors.Is(err, encode.ErrOverflow) {
					continue // floats outside the other format's range
				}
				t.Fatalf("% X: %v -> %v", rec, row, err)
			}
			again, err := c.Decode(out)
			if err != nil || !reflect.DeepEqual(again, row) {
				t.Fatalf("% X\n row   %v\n again %v (%v)", rec, row, again, err)
			}
		}
	})
}

// A DB2 VARCHAR carries its length in 2 bytes, so a field wider than 65535
// bytes of text cannot be encoded: the prefix would wrap and name the wrong
// length. The encoder refuses it rather than write a corrupt record.
func TestEncodeVarcharLengthOverPrefix(t *testing.T) {
	const elem = 70000
	root := &copybook.Node{Name: "R", Occurs: 1, ElemLen: elem, Span: elem, Children: []*copybook.Node{
		{
			Name: "V", Occurs: 1, Usage: copybook.Display, ElemLen: elem, Span: elem, VarLen: 2,
			Pic: &copybook.PicInfo{Category: copybook.CatAlnum, Chars: elem},
		},
	}}
	c, err := NewCodecFromRoot(root, DefaultEncode())
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Encode(map[string]any{"v": strings.Repeat("A", 66000)})
	if !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("66000-byte VARCHAR: got %d bytes, err %v; want encode.ErrOverflow", len(b), err)
	}
	// At the limit the prefix is exact.
	b, err = c.Encode(map[string]any{"v": strings.Repeat("A", 65535)})
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != 0xFF || b[1] != 0xFF {
		t.Fatalf("65535-byte VARCHAR prefix % X, want FF FF", b[:2])
	}
}
