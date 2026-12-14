package canon

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/encoding"
	"github.com/xogtatech/gomainframe/reader"
)

// DecodeOneRecord is what record-at-a-time callers use (mainframeconv's Avro,
// CSV and JSON writers among them). It walked fixed offsets even when the
// layout had OCCURS DEPENDING ON, so a table shorter than its maximum put
// every later field past the end of the record: "field out of bounds". These
// tests hold it to DecodeFile, which always resolved ODO per record.

// odoOneCopybook has a table whose size moves the group after it.
const odoOneCopybook = `
       01  R.
           05  CNT     PIC 9(2).
           05  ITEM    OCCURS 0 TO 3 TIMES DEPENDING ON CNT.
               10  CODE  PIC X(2).
               10  QTY   PIC 9(3) COMP-3.
           05  TRAILER.
               10  TAG   PIC X(3).
               10  AMT   PIC S9(3)V99 COMP-3.
`

func odoRoot(t *testing.T, cpy string) *copybook.Node {
	t.Helper()
	root, err := copybook.Parse(cpy)
	if err != nil {
		t.Fatal(err)
	}
	if err := copybook.Layout(root); err != nil {
		t.Fatal(err)
	}
	return root
}

// odoOneRecord builds a record with n table entries and the trailer after them.
func odoOneRecord(n int) []byte {
	rec := []byte{0xF0, 0xF0 + byte(n)}
	for k := 0; k < n; k++ {
		rec = append(rec, 0xC1+byte(k), 0xC1+byte(k), 0x00, byte(k+1)<<4|0x0F)
	}
	// TAG "END", AMT -123.45
	return append(rec, 0xC5, 0xD5, 0xC4, 0x12, 0x34, 0x5D)
}

func TestDecodeOneRecordODOAgreesWithDecodeFile(t *testing.T) {
	root := odoRoot(t, odoOneCopybook)
	dec, _ := encoding.NewDecoder("cp037", true)
	for _, n := range []int{0, 1, 3} { // empty, partial, the maximum
		rec := odoOneRecord(n)
		got, err := DecodeOneRecord(root, rec, dec, Default())
		if err != nil {
			t.Fatalf("count %d: %v", n, err)
		}
		// One fixed-length record of exactly this record's size.
		fopt := Default()
		fopt.RecordLength = len(rec)
		want := decodeOne(t, odoOneCopybook, rec, fopt)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("count %d:\n DecodeOneRecord %v\n DecodeFile      %v", n, got, want)
		}
		items, _ := got["item"].([]any)
		if len(items) != n {
			t.Errorf("count %d: %d items decoded", n, len(items))
		}
		tr, _ := got["trailer"].(map[string]any)
		if tr["tag"] != "END" || tr["amt"] != "-123.45" {
			t.Errorf("count %d: the group after the table was read at the wrong offset: %v", n, tr)
		}
	}
}

func TestDecodeOneRecordODOCountOverMaximum(t *testing.T) {
	root := odoRoot(t, odoOneCopybook)
	dec, _ := encoding.NewDecoder("cp037", true)
	rec := odoOneRecord(3)
	rec[1] = 0xF4 // CNT = 4, maximum 3
	_, err := DecodeOneRecord(root, rec, dec, Default())
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum 3") || !strings.Contains(err.Error(), `"ITEM"`) {
		t.Fatalf("want an error naming ITEM and its maximum, got %v", err)
	}
}

// ODOUseMaxSize keeps the fixed maximum-size layout: every table is its
// maximum, as before.
func TestDecodeOneRecordODOUseMaxSize(t *testing.T) {
	root := odoRoot(t, odoOneCopybook)
	dec, _ := encoding.NewDecoder("cp037", true)
	rec := odoOneRecord(3)
	rec[1] = 0xF1 // the counter says 1; the bytes are laid out at the maximum
	opt := Default()
	opt.ODOUseMaxSize = true
	got, err := DecodeOneRecord(root, rec, dec, opt)
	if err != nil {
		t.Fatal(err)
	}
	if items, _ := got["item"].([]any); len(items) != 3 {
		t.Errorf("ODOUseMaxSize: %d items, want the maximum 3", len(items))
	}
}

// The repository's odo fixture, framed record by record, decodes to exactly
// what DecodeFile produces for the whole file.
func TestDecodeOneRecordODOFixture(t *testing.T) {
	cpy, err := os.ReadFile("../testdata/odo.cpy")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../testdata/odo.dat")
	if err != nil {
		t.Fatal(err)
	}
	opt := Default()
	opt.RecordFormat = "rdw"
	want, err := DecodeFile(string(cpy), data, opt)
	if err != nil {
		t.Fatal(err)
	}
	root := odoRoot(t, string(cpy))
	dec, _ := encoding.NewDecoder("cp037", true)
	rr := reader.New(bytes.NewReader(data), reader.VariableRDW, 0)
	var got []map[string]any
	for {
		rec, err := rr.Next()
		if err != nil {
			break
		}
		row, err := DecodeOneRecord(root, rec, dec, opt)
		if err != nil {
			t.Fatalf("record %d: %v", len(got)+1, err)
		}
		got = append(got, row)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DecodeOneRecord %v\nDecodeFile      %v", got, want)
	}
}
