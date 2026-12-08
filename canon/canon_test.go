package canon

import (
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

// ---- EBCDIC (cp037) test encoders -----------------------------------------

func zoned(v, digits int) []byte {
	b := make([]byte, digits)
	n := v
	if n < 0 {
		n = -n
	}
	for i := digits - 1; i >= 0; i-- {
		b[i] = 0xF0 | byte(n%10)
		n /= 10
	}
	if v < 0 {
		b[digits-1] = 0xD0 | (b[digits-1] & 0x0F)
	}
	return b
}

// packedU encodes COMP-3U: 2 digits per byte, no sign nibble.
func packedU(v, digits int) []byte {
	s := make([]byte, 0, digits+1)
	n := v
	for i := 0; i < digits; i++ {
		s = append([]byte{byte(n % 10)}, s...)
		n /= 10
	}
	if len(s)%2 == 1 {
		s = append([]byte{0}, s...)
	}
	out := make([]byte, len(s)/2)
	for i := range out {
		out[i] = s[2*i]<<4 | s[2*i+1]
	}
	return out
}

var ebcdicByte = func() map[byte]byte {
	m := map[byte]byte{' ': 0x40, '-': 0x60, '.': 0x4B}
	for i := byte(0); i < 9; i++ {
		m['A'+i], m['J'+i] = 0xC1+i, 0xD1+i
	}
	for i := byte(0); i < 8; i++ {
		m['S'+i] = 0xE2 + i
	}
	for i := byte(0); i < 10; i++ {
		m['0'+i] = 0xF0 + i
	}
	return m
}()

func text(s string, w int) []byte {
	out := make([]byte, w)
	for i := range out {
		out[i] = 0x40
	}
	for i := 0; i < len(s) && i < w; i++ {
		out[i] = ebcdicByte[s[i]]
	}
	return out
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func decodeOne(t *testing.T, cpy string, data []byte, opt Options) map[string]any {
	t.Helper()
	rows, err := DecodeFile(cpy, data, opt)
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d records, want 1", len(rows))
	}
	return rows[0]
}

// ---- COMP-3U ---------------------------------------------------------------

// COMP-3U has no sign nibble: PIC 9(4) COMP-3U occupies 2 bytes and all four
// nibbles are digits. Sizing it like a signed COMP-3 would consume 3 bytes and
// shift every following field.
func TestComp3UnsignedLayoutAndValue(t *testing.T) {
	cpy := "01 R.\n 05 A PIC 9(4) COMP-3U.\n 05 B PIC X(2).\n"
	rec := cat(packedU(6789, 4), text("ZZ", 2))
	if len(rec) != 4 {
		t.Fatalf("fixture is %d bytes, want 4", len(rec))
	}
	row := decodeOne(t, cpy, rec, Default())
	if row["a"] != int64(6789) {
		t.Errorf("a = %v (%T), want int64(6789)", row["a"], row["a"])
	}
	if row["b"] != "ZZ" {
		t.Errorf("b = %v, want ZZ — COMP-3U width is wrong, following fields shifted", row["b"])
	}
}

func TestComp3UnsignedOddDigits(t *testing.T) {
	cpy := "01 R.\n 05 A PIC 9(5) COMP-3U.\n"
	row := decodeOne(t, cpy, packedU(12345, 5), Default())
	if row["a"] != int64(12345) {
		t.Errorf("a = %v, want 12345", row["a"])
	}
}

// ---- OCCURS DEPENDING ON: parity with the fixed-layout path ----------------

const odoCpy = "01 R.\n 05 CNT PIC 9(2).\n 05 FILLER PIC X(3).\n" +
	" 05 T OCCURS 1 TO 4 DEPENDING ON CNT PIC 9(2).\n"

func odoRec(cnt int, vals ...int) []byte {
	rec := cat(zoned(cnt, 2), text("XY", 3))
	for _, v := range vals {
		rec = append(rec, zoned(v, 2)...)
	}
	return rec
}

func TestODODropsFillers(t *testing.T) {
	opt := Default()
	opt.DropValueFillers, opt.DropGroupFillers = true, true
	opt.RecordLength = 13
	row := decodeOne(t, odoCpy, odoRec(2, 11, 22, 0, 0), opt)
	if _, ok := row["filler"]; ok {
		t.Error("drop_*_fillers must apply on the ODO path too")
	}
	if got, want := row["t"], []any{int64(11), int64(22)}; !reflect.DeepEqual(got, want) {
		t.Errorf("t = %v, want %v", got, want)
	}
}

func TestODOOnShortNull(t *testing.T) {
	opt := Default()
	opt.OnShort = "null"
	opt.RecordLength = 9
	// CNT claims 4 entries; only 2 are present.
	row := decodeOne(t, odoCpy, odoRec(4, 11, 22), opt)
	want := []any{int64(11), int64(22), nil, nil}
	if !reflect.DeepEqual(row["t"], want) {
		t.Errorf("t = %v, want %v", row["t"], want)
	}
}

func TestODOOnFieldErrorNullAndCorruptFields(t *testing.T) {
	opt := Default()
	opt.OnFieldErrorNull, opt.CorruptFields = true, true
	opt.RecordLength = 9
	row := decodeOne(t, odoCpy, odoRec(4, 11, 22), opt)
	if row["t"].([]any)[2] != nil {
		t.Errorf("missing entry should be nil, got %v", row["t"])
	}
	corrupt, _ := row["_corrupt_fields"].([]string)
	if len(corrupt) == 0 {
		t.Error("_corrupt_fields must list the nulled field on the ODO path")
	}
}

func TestODODebugColumns(t *testing.T) {
	opt := Default()
	opt.Debug, opt.GenerateRecordId, opt.GenerateRecordBytes = true, true, true
	opt.RecordLength = 13
	row := decodeOne(t, odoCpy, odoRec(2, 11, 22, 0, 0), opt)
	for _, k := range []string{"cnt_debug", "record_id", "record_bytes"} {
		if _, ok := row[k]; !ok {
			t.Errorf("%s missing on the ODO path", k)
		}
	}
	if row["cnt_debug"] != "f0f2" {
		t.Errorf("cnt_debug = %v, want f0f2", row["cnt_debug"])
	}
}

func TestODOCounterExceedsBound(t *testing.T) {
	opt := Default()
	opt.RecordLength = 7
	if _, err := DecodeFile(odoCpy, odoRec(99, 11), opt); err == nil {
		t.Error("an ODO counter above the declared OCCURS maximum must be rejected")
	}
}

func TestODOUseMaxSize(t *testing.T) {
	opt := Default()
	opt.ODOUseMaxSize = true
	opt.RecordLength = 13
	row := decodeOne(t, odoCpy, odoRec(2, 11, 22, 33, 44), opt)
	want := []any{int64(11), int64(22), int64(33), int64(44)}
	if !reflect.DeepEqual(row["t"], want) {
		t.Errorf("t = %v, want %v", row["t"], want)
	}
}

// ---- options with no fixture coverage --------------------------------------

func TestOnShortPad(t *testing.T) {
	opt := Default()
	opt.OnShort = "pad"
	opt.RecordLength = 5
	cpy := "01 R.\n 05 A PIC X(5).\n 05 B PIC X(4).\n"
	row := decodeOne(t, cpy, text("HELLO", 5), opt)
	if row["a"] != "HELLO" || row["b"] != "" {
		t.Errorf("on_short=pad: a=%v b=%v", row["a"], row["b"])
	}
}

func TestFieldCodePages(t *testing.T) {
	opt := Default()
	opt.FieldCodePages = map[string]string{"b": "cp285"}
	cpy := "01 R.\n 05 A PIC X(3).\n 05 B PIC X(3).\n"
	// 0x4A is the cent sign in cp037 and a dollar sign in cp285.
	row := decodeOne(t, cpy, []byte{0xC1, 0xC2, 0xC3, 0x4A, 0x4A, 0x4A}, opt)
	if row["a"] != "ABC" {
		t.Errorf("a = %q, want ABC", row["a"])
	}
	if row["b"] != "$$$" {
		t.Errorf("b = %q, want $$$ (cp285 override)", row["b"])
	}
	opt.FieldCodePages = map[string]string{"b": "cp999"}
	if _, err := DecodeFile(cpy, make([]byte, 6), opt); err == nil {
		t.Error("an unknown per-field code page must be rejected")
	}
}

func TestStrictOverpunch(t *testing.T) {
	cpy := "01 R.\n 05 A PIC 9(3).\n"
	opt := Default()
	// 0xC1 0xF2 0xF3: a sign overpunch on the leading byte of an unsigned field.
	if _, err := DecodeFile(cpy, []byte{0xF1, 0xF2, 0xC3}, opt); err != nil {
		t.Fatalf("lenient decode should accept an overpunch: %v", err)
	}
	opt.StrictOverpunch = true
	if _, err := DecodeFile(cpy, []byte{0xF1, 0xF2, 0xC3}, opt); err == nil {
		t.Error("strict_sign_overpunch must reject an overpunch on an unsigned field")
	}
	// Strict also rejects EBCDIC text whose low nibbles happen to be digits.
	if _, err := DecodeFile(cpy, []byte{0xC1, 0xC2, 0xC3}, opt); err == nil {
		t.Error("strict must reject non-0xF zone nibbles (EBCDIC \"ABC\")")
	}
}

func TestSegmentIdLevel1(t *testing.T) {
	cpy := "01 R.\n 05 SEG PIC X.\n 05 V PIC 9(2).\n"
	opt := Default()
	opt.SegmentField = "SEG"
	opt.SegmentIdLevel0, opt.SegmentIdLevel1 = "1", "2"
	opt.RecordLength = 3
	data := cat(
		text("1", 1), zoned(11, 2),
		text("2", 1), zoned(22, 2),
		text("9", 1), zoned(33, 2), // neither level 0 nor level 1
	)
	rows, err := DecodeFile(cpy, data, opt)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0]["seg_id0"] != int64(1) || rows[0]["seg_id1"] != nil {
		t.Errorf("root: %v / %v", rows[0]["seg_id0"], rows[0]["seg_id1"])
	}
	if rows[1]["seg_id0"] != int64(1) || rows[1]["seg_id1"] != int64(1) {
		t.Errorf("level-1 child: %v / %v", rows[1]["seg_id0"], rows[1]["seg_id1"])
	}
	if rows[2]["seg_id1"] != nil {
		t.Errorf("an id matching neither level must not be numbered as a child, got %v", rows[2]["seg_id1"])
	}
}

func TestCopybookFormat(t *testing.T) {
	// The COMP-3 clause starts past column 72.
	long := "       05  CUSTOMER-ACCOUNT-BALANCE-AMOUNT-GRAND-TOTAL   PIC S9(3) COMP-3.\n"
	if len(long) <= 74 {
		t.Fatalf("fixture line is only %d chars", len(long))
	}
	cpy := "01 R.\n" + long
	rec := []byte{0x12, 0x3C} // packed +123

	opt := Default()
	row := decodeOne(t, cpy, rec, opt) // auto: keeps the clause
	if row["customer_account_balance_amount_grand_total"] != int64(123) {
		t.Errorf("auto format: got %v, want 123", row["customer_account_balance_amount_grand_total"])
	}

	opt.CopybookFormat = "free"
	row = decodeOne(t, cpy, rec, opt)
	if row["customer_account_balance_amount_grand_total"] != int64(123) {
		t.Errorf("free format: got %v", row["customer_account_balance_amount_grand_total"])
	}

	// Forcing fixed format truncates at column 72 and loses the COMP-3, so the
	// item becomes a 3-byte DISPLAY field and no longer fits the 2-byte record.
	opt.CopybookFormat = "fixed"
	if _, err := DecodeFile(cpy, rec, opt); err == nil {
		t.Error("fixed format should truncate the clause and mis-size the field")
	}

	opt.CopybookFormat = "nonsense"
	if _, err := DecodeFile(cpy, rec, opt); err == nil {
		t.Error("an unknown copybook format must be rejected")
	}
}

func TestDecFloatFromCopybook(t *testing.T) {
	cpy := "01 R.\n 05 D USAGE DECFLOAT.\n"
	// decimal64 encoding of 12.50 (produced by the fixture generator's encoder).
	raw := []byte{0x22, 0x30, 0x00, 0x00, 0x00, 0x00, 0x05, 0x50}
	row := decodeOne(t, cpy, raw, Default())
	if row["d"] != "12.50" {
		t.Errorf("USAGE DECFLOAT decoded to %v, want 12.50", row["d"])
	}
}

func TestSpannedRecordReassembly(t *testing.T) {
	cpy := "01 R.\n 05 A PIC X(8).\n"
	seg := func(payload string, flag byte) []byte {
		h := make([]byte, 4)
		binary.BigEndian.PutUint16(h[0:2], uint16(len(payload)+4))
		h[2] = flag
		return append(h, text(payload, len(payload))...)
	}
	data := cat(seg("ABCD", 0x01), seg("EFGH", 0x02))

	opt := Default()
	opt.RecordFormat = "rdw"
	row := decodeOne(t, cpy, data, opt)
	if row["a"] != "ABCDEFGH" {
		t.Errorf("spanned record = %q, want ABCDEFGH", row["a"])
	}

	// With reassembly off, each 4-byte segment is its own (short) record.
	opt.IgnoreSpannedFlag = true
	opt.OnShort = "pad"
	rows, err := DecodeFile(cpy, data, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Errorf("ignore_spanned_flag: got %d records, want 2", len(rows))
	}
}

func TestNullDetectionASCII(t *testing.T) {
	cpy := "01 R.\n 05 A PIC X(3).\n 05 B PIC X(3).\n"
	opt := Default()
	opt.CodePage = "ascii"
	opt.NullDetection = true
	row := decodeOne(t, cpy, []byte("AB \x20\x20\x20"), opt)
	if row["b"] != nil {
		t.Errorf("all-ASCII-space field should be null with improved_null_detection, got %v", row["b"])
	}
}

func TestUnknownFormatsRejected(t *testing.T) {
	cpy := "01 R.\n 05 A PIC X.\n"
	opt := Default()
	opt.RecordFormat = "nope"
	if _, err := DecodeFile(cpy, []byte{0xC1}, opt); err == nil {
		t.Error("unknown record format must be rejected")
	}
	opt = Default()
	opt.CodePage = "cp999"
	if _, err := DecodeFile(cpy, []byte{0xC1}, opt); err == nil {
		t.Error("unknown code page must be rejected")
	}
}

func TestFormatDecimalAndDisplayString(t *testing.T) {
	cpy := "01 R.\n 05 A PIC S9(3)V99.\n"
	row := decodeOne(t, cpy, zoned(-12345, 5), Default())
	if row["a"] != "-123.45" {
		t.Errorf("scaled decimal = %v, want -123.45", row["a"])
	}

	opt := Default()
	opt.DisplayAlwaysString = true
	row = decodeOne(t, cpy, zoned(-12345, 5), opt)
	if row["a"] != "-12345" {
		t.Errorf("display_pic_always_string = %v, want -12345", row["a"])
	}
}

// ---- patterns found in third-party EBCDIC corpora -------------------------

// A copybook holding header/detail/trailer layouts needs a record selected.
func TestRecordNameSelection(t *testing.T) {
	cpy := "01 CLI-HEADER.\n   03 H PIC X(4).\n" +
		"01 CLI-DETAIL.\n   03 D PIC 9(4).\n"
	opt := Default()
	if _, err := DecodeFile(cpy, zoned(1234, 4), opt); err == nil {
		t.Error("a multi-record copybook must require a record name")
	}
	opt.RecordName = "CLI-DETAIL"
	row := decodeOne(t, cpy, zoned(1234, 4), opt)
	if row["d"] != int64(1234) {
		t.Errorf("d = %v, want 1234", row["d"])
	}
	opt.RecordName = "NOPE"
	if _, err := DecodeFile(cpy, zoned(1234, 4), opt); err == nil {
		t.Error("an unknown record name must be rejected")
	}
}

// An explicit decimal-point field decodes end to end, in both the fully
// populated (overpunched sign) and blank-padded shapes.
func TestExplicitDecimalPointEndToEnd(t *testing.T) {
	cpy := "01 R.\n 05 A PIC S9(3).99.\n 05 B PIC X(2).\n"
	rec := append([]byte{0xF3, 0xF0, 0xF5, 0x4B, 0xF0, 0xD3}, text("ZZ", 2)...)
	row := decodeOne(t, cpy, rec, Default())
	if row["a"] != "-305.03" {
		t.Errorf("a = %v, want -305.03 (overpunched sign on the last digit)", row["a"])
	}
	if row["b"] != "ZZ" {
		t.Errorf("b = %v, want ZZ — the literal point must occupy exactly one byte", row["b"])
	}

	cpy = "01 R.\n 05 A PIC 9(8).9(2).\n"
	rec = append([]byte{0xF7, 0xF8, 0xF9, 0x4B, 0xF0, 0xF9}, 0x40, 0x40, 0x40, 0x40, 0x40)
	row = decodeOne(t, cpy, rec, Default())
	if row["a"] != "789.09" {
		t.Errorf("a = %v, want 789.09 (left-justified, blank padded)", row["a"])
	}
}

// A binary item wider than 8 bytes must decode at full precision.
func TestWideBinaryEndToEnd(t *testing.T) {
	cpy := "01 R.\n 05 A PIC 9(37) BINARY.\n"
	rec := make([]byte, 16)
	rec[15] = 0x2A // 42, right-aligned in 16 bytes
	row := decodeOne(t, cpy, rec, Default())
	if row["a"] != int64(42) {
		t.Errorf("a = %v (%T), want 42", row["a"], row["a"])
	}
}

// A decode failure has to name the field; "invalid zoned digit nibble" from
// somewhere inside a 200-field record is otherwise untraceable.
func TestDecodeErrorNamesField(t *testing.T) {
	cpy := "01 R.\n 05 GOOD PIC X(2).\n 05 AMOUNT-DUE PIC 9(3).\n"
	rec := []byte{0xC1, 0xC2, 0xF1, 0x4B, 0xF3} // 0x4B is not a zoned digit
	_, err := DecodeFile(cpy, rec, Default())
	if err == nil {
		t.Fatal("expected a decode error")
	}
	if !strings.Contains(err.Error(), "AMOUNT-DUE") {
		t.Errorf("error must name the field, got: %v", err)
	}
}

// A mainframe dataset routinely interleaves record types — header, detail,
// trailer — each with its own 01-level layout in the same copybook member and
// told apart by a type field. RecordSelector decodes them in a single pass.
const multiRecCpy = `01 CLI-HEADER.
   03 HDR-RECTYPE  PIC 9(2).
   03 FILE-TYPE    PIC X(6).
   03 FILLER       PIC X(4).
01 CLI-DETAIL.
   03 DTL-RECTYPE  PIC 9(2).
   03 ACCT-NO      PIC 9(6).
   03 BALANCE      PIC S9(2)V99.
01 CLI-TRAILER.
   03 TRL-RECTYPE  PIC 9(2).
   03 TOTAL-RECS   PIC 9(4).
   03 FILLER       PIC X(6).
`

func multiRecData() []byte {
	return cat(
		cat(zoned(1, 2), text("CLIENT", 6), text("", 4)),   // header
		cat(zoned(2, 2), zoned(123456, 6), zoned(4250, 4)), // detail
		cat(zoned(2, 2), zoned(999999, 6), zoned(-75, 4)),  // detail, negative
		cat(zoned(99, 2), zoned(2, 4), text("", 6)),        // trailer
	)
}

func TestRecordSelectorDispatch(t *testing.T) {
	opt := Default()
	opt.RecordSelector = &RecordSelector{
		Offset: 0, Length: 2,
		Map: map[string]string{"01": "CLI-HEADER", "02": "CLI-DETAIL", "99": "CLI-TRAILER"},
	}
	rows, err := DecodeFile(multiRecCpy, multiRecData(), opt)
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("got %d records, want 4", len(rows))
	}
	if rows[0]["file_type"] != "CLIENT" {
		t.Errorf("header: file_type = %v", rows[0]["file_type"])
	}
	if rows[1]["acct_no"] != int64(123456) || rows[1]["balance"] != "42.50" {
		t.Errorf("detail 1: acct=%v balance=%v", rows[1]["acct_no"], rows[1]["balance"])
	}
	if rows[2]["balance"] != "-0.75" {
		t.Errorf("detail 2: balance = %v, want -0.75", rows[2]["balance"])
	}
	if rows[3]["total_recs"] != int64(2) {
		t.Errorf("trailer: total_recs = %v", rows[3]["total_recs"])
	}
	// Each record carries only its own layout's fields.
	if _, ok := rows[0]["acct_no"]; ok {
		t.Error("the header record must not carry detail fields")
	}
	if _, ok := rows[1]["total_recs"]; ok {
		t.Error("a detail record must not carry trailer fields")
	}
}

// "01" and "1" name the same discriminator value.
func TestRecordSelectorIntegerKeys(t *testing.T) {
	opt := Default()
	opt.RecordSelector = &RecordSelector{
		Offset: 0, Length: 2,
		Map: map[string]string{"1": "CLI-HEADER", "2": "CLI-DETAIL", "99": "CLI-TRAILER"},
	}
	rows, err := DecodeFile(multiRecCpy, multiRecData(), opt)
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if rows[0]["file_type"] != "CLIENT" {
		t.Errorf("integer-form key did not match: %v", rows[0])
	}
}

func TestRecordSelectorDefaultAndErrors(t *testing.T) {
	base := func() *RecordSelector {
		return &RecordSelector{Offset: 0, Length: 2,
			Map: map[string]string{"01": "CLI-HEADER", "02": "CLI-DETAIL"}}
	}
	// An unmapped value (99) is an error when no default is given...
	opt := Default()
	opt.RecordSelector = base()
	if _, err := DecodeFile(multiRecCpy, multiRecData(), opt); err == nil {
		t.Error("an unmapped discriminator must be an error")
	} else if !strings.Contains(err.Error(), "99") {
		t.Errorf("the error should name the value, got: %v", err)
	}
	// ...and routed to Default when one is.
	sel := base()
	sel.Default = "CLI-TRAILER"
	opt.RecordSelector = sel
	rows, err := DecodeFile(multiRecCpy, multiRecData(), opt)
	if err != nil {
		t.Fatalf("with a default: %v", err)
	}
	if rows[3]["total_recs"] != int64(2) {
		t.Errorf("default layout not applied: %v", rows[3])
	}

	// A map naming a layout the copybook does not declare fails up front.
	sel = base()
	sel.Map["99"] = "NO-SUCH-RECORD"
	opt.RecordSelector = sel
	if _, err := DecodeFile(multiRecCpy, multiRecData(), opt); err == nil {
		t.Error("an unknown layout name must be rejected")
	}
	// So does an empty map, or a zero-length discriminator.
	opt.RecordSelector = &RecordSelector{Offset: 0, Length: 2}
	if _, err := DecodeFile(multiRecCpy, multiRecData(), opt); err == nil {
		t.Error("an empty map must be rejected")
	}
	opt.RecordSelector = &RecordSelector{Map: map[string]string{"01": "CLI-HEADER"}}
	if _, err := DecodeFile(multiRecCpy, multiRecData(), opt); err == nil {
		t.Error("a zero-length discriminator must be rejected")
	}
}

// When every layout names the discriminator identically it can be given by name.
func TestRecordSelectorByFieldName(t *testing.T) {
	cpy := "01 A-REC.\n 03 RECTYPE PIC 9(2).\n 03 AV PIC 9(3).\n" +
		"01 B-REC.\n 03 RECTYPE PIC 9(2).\n 03 BV PIC X(3).\n"
	opt := Default()
	opt.RecordSelector = &RecordSelector{
		Field: "RECTYPE",
		Map:   map[string]string{"01": "A-REC", "02": "B-REC"},
	}
	data := cat(cat(zoned(1, 2), zoned(777, 3)), cat(zoned(2, 2), text("XYZ", 3)))
	rows, err := DecodeFile(cpy, data, opt)
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	if rows[0]["av"] != int64(777) {
		t.Errorf("A-REC: av = %v", rows[0]["av"])
	}
	if rows[1]["bv"] != "XYZ" {
		t.Errorf("B-REC: bv = %v", rows[1]["bv"])
	}
}

// Refusing to guess is deliberate — decoding every record with the first of
// several layouts would produce plausible, wrong output. The error has to say
// what the copybook offers and which option resolves it, at the layer the
// caller is actually using.
func TestMultipleLayoutsFailLoudly(t *testing.T) {
	_, err := DecodeFile(multiRecCpy, multiRecData(), Default())
	if err == nil {
		t.Fatal("a multi-layout copybook must not be decoded by guessing")
	}
	msg := err.Error()
	for _, want := range []string{
		"3 record layouts",                        // how many
		"CLI-HEADER", "CLI-DETAIL", "CLI-TRAILER", // which ones
		"RecordName",     // how to pin one
		"RecordSelector", // how to dispatch per record
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error should mention %q; got: %v", want, err)
		}
	}

	// Naming a layout that does not exist lists the real ones.
	opt := Default()
	opt.RecordName = "NOT-A-RECORD"
	_, err = DecodeFile(multiRecCpy, multiRecData(), opt)
	if err == nil {
		t.Fatal("an unknown record name must be rejected")
	}
	if !strings.Contains(err.Error(), "CLI-DETAIL") {
		t.Errorf("error should list the available records; got: %v", err)
	}

	// A single-layout copybook still needs no selection at all.
	if _, err := DecodeFile("01 R.\n 05 A PIC X(2).\n", text("HI", 2), Default()); err != nil {
		t.Errorf("a single-layout copybook must decode without a record name: %v", err)
	}
}

// strict_sign_overpunch on an ASCII file checks ASCII digits ('0'-'9', zone
// 0x3), not EBCDIC ones, and never changes a value the lenient decode gives.
func TestStrictOverpunchASCII(t *testing.T) {
	for _, cp := range []string{"ascii", "latin1", "windows-1252"} {
		cpy := "01 R.\n 05 U PIC 9(3).\n 05 S PIC S9(3).\n 05 L PIC S9(3) SIGN IS LEADING.\n"
		opt := Default()
		opt.CodePage = cp
		opt.StrictOverpunch = true
		accept := map[string][3]int64{
			"123456789": {123, 456, 789},
			"00712AI00": {7, 121, 900},
			"999999999": {999, 999, 999},
		}
		for data, want := range accept {
			got, err := DecodeFile(cpy, []byte(data), opt)
			if err != nil {
				t.Fatalf("%s strict %q: %v", cp, data, err)
			}
			for i, f := range []string{"u", "s", "l"} {
				if got[0][f] != want[i] {
					t.Errorf("%s strict %q: %s = %v, want %d", cp, data, f, got[0][f], want[i])
				}
			}
			lenient := opt
			lenient.StrictOverpunch = false
			lv, err := DecodeFile(cpy, []byte(data), lenient)
			if err != nil || !reflect.DeepEqual(lv, got) {
				t.Errorf("%s %q: strict %v, lenient %v, %v", cp, data, got, lv, err)
			}
		}
		// The whole ASCII overpunch table, strict and lenient alike.
		for data, want := range map[string][3]int64{
			"12345}789": {123, -450, 789},
			"12345R789": {123, -459, 789},
			"12345p789": {123, -450, 789},
			"12345y789": {123, -459, 789},
			"12345{789": {123, 450, 789},
			"123456J89": {123, 456, -189},
			"123456}89": {123, 456, -89},
			"123456p89": {123, 456, -89},
		} {
			for _, strict := range []bool{false, true} {
				o := opt
				o.StrictOverpunch = strict
				got, err := DecodeFile(cpy, []byte(data), o)
				if err != nil {
					t.Fatalf("%s strict=%v %q: %v", cp, strict, data, err)
				}
				for i, f := range []string{"u", "s", "l"} {
					if got[0][f] != want[i] {
						t.Errorf("%s strict=%v %q: %s = %v, want %d", cp, strict, data, f, got[0][f], want[i])
					}
				}
			}
		}
		for _, data := range []string{
			"12A456789", // overpunch on an unsigned field
			"1 3456789", // space in a digit position
			"12345S789", // past 'R': not a sign
			"1234A6789", // overpunch off the sign position
		} {
			if _, err := DecodeFile(cpy, []byte(data), opt); err == nil {
				t.Errorf("%s strict accepted %q", cp, data)
			}
		}
	}
	// The same ASCII bytes under an EBCDIC page are still rejected by strict:
	// the zone is 0x3, not 0xF.
	opt := Default()
	opt.StrictOverpunch = true
	if _, err := DecodeFile("01 R.\n 05 U PIC 9(3).\n", []byte("123"), opt); err == nil {
		t.Error("cp037 strict accepted ASCII digits")
	}
}

// SIGN SEPARATE in an EBCDIC file and an ASCII one: each charset's own '+'
// and '-', the same value with and without strict_sign_overpunch for good data.
// The other charset's sign bytes, and a blank, are rejected by both.
func TestStrictOverpunchSignSeparate(t *testing.T) {
	cpy := "01 R.\n 05 A PIC S9(2) SIGN IS LEADING SEPARATE.\n 05 B PIC S9(2) SIGN IS TRAILING SEPARATE.\n"
	for _, c := range []struct {
		cp   string
		data []byte
		ok   bool
	}{
		{"cp037", []byte{0x60, 0xF1, 0xF2, 0xF3, 0xF4, 0x4E}, true},
		{"cp037", []byte{0x4E, 0xF1, 0xF2, 0xF3, 0xF4, 0x60}, true},
		{"ascii", []byte("-1234+"), true},
		{"ascii", []byte("+1234-"), true},
		{"latin1", []byte("-1234+"), true},
		{"ascii", []byte{0x60, '1', '2', '3', '4', 0x4E}, false},
		{"ascii", []byte(" 1234+"), false},
		{"cp037", []byte("-1234+"), false},
		{"cp037", []byte{0x40, 0xF1, 0xF2, 0xF3, 0xF4, 0x4E}, false},
	} {
		var res [2][]map[string]any
		var errs [2]error
		for i, strict := range []bool{false, true} {
			opt := Default()
			opt.CodePage = c.cp
			opt.StrictOverpunch = strict
			res[i], errs[i] = DecodeFile(cpy, c.data, opt)
		}
		if (errs[0] == nil) != c.ok || (errs[1] == nil) != c.ok {
			t.Errorf("%s % X: lenient err %v, strict err %v, want ok=%v", c.cp, c.data, errs[0], errs[1], c.ok)
			continue
		}
		if c.ok && !reflect.DeepEqual(res[0], res[1]) {
			t.Errorf("%s % X: lenient %v, strict %v", c.cp, c.data, res[0], res[1])
		}
	}
}

// The values SIGN SEPARATE decodes to, in both charsets.
func TestSignSeparateValues(t *testing.T) {
	cpy := "01 R.\n 05 A PIC S9(2) SIGN IS LEADING SEPARATE.\n 05 B PIC S9(2) SIGN IS TRAILING SEPARATE.\n"
	for _, c := range []struct {
		cp   string
		data []byte
		a, b int64
	}{
		{"cp037", []byte{0x60, 0xF1, 0xF2, 0xF3, 0xF4, 0x4E}, -12, 34},
		{"cp037", []byte{0x4E, 0xF1, 0xF2, 0xF3, 0xF4, 0x60}, 12, -34},
		{"ascii", []byte("-1234+"), -12, 34},
		{"ascii", []byte("+1234-"), 12, -34},
	} {
		got, err := DecodeFile(cpy, c.data, func() Options { o := Default(); o.CodePage = c.cp; return o }())
		if err != nil || got[0]["a"] != c.a || got[0]["b"] != c.b {
			t.Errorf("%s % X: %v, %v, want a=%d b=%d", c.cp, c.data, got, err, c.a, c.b)
		}
	}
}

// strict_sign_overpunch checks the digit bytes of a SIGN SEPARATE field too:
// EBCDIC letters whose low nibbles are digits, and the other charset's digits,
// are rejected under strict and read from the low nibble without it.
func TestStrictOverpunchSignSeparateDigits(t *testing.T) {
	cpy := "01 R.\n 05 A PIC S9(2) SIGN IS LEADING SEPARATE.\n 05 B PIC S9(2) SIGN IS TRAILING SEPARATE.\n"
	for _, c := range []struct {
		cp   string
		data []byte
	}{
		{"cp037", []byte{0x60, 0xC1, 0xC2, 0xF3, 0xF4, 0x4E}}, // "AB" as A's digits
		{"cp037", []byte{0x60, 0xF1, 0xF2, 0xF3, 0xD4, 0x4E}}, // an overpunch in B's digits
		{"cp037", []byte{0x60, 0x31, 0x32, 0xF3, 0xF4, 0x4E}}, // ASCII digits
		{"ascii", []byte("-1A34+")},                           // a letter
		{"ascii", []byte{'-', '1', '2', '3', 0xF4, '+'}},      // an EBCDIC digit
	} {
		opt := Default()
		opt.CodePage = c.cp
		if _, err := DecodeFile(cpy, c.data, opt); err != nil {
			t.Errorf("%s % X lenient: %v", c.cp, c.data, err)
		}
		opt.StrictOverpunch = true
		if got, err := DecodeFile(cpy, c.data, opt); err == nil {
			t.Errorf("%s % X strict accepted: %v", c.cp, c.data, got)
		}
	}
}
