package canon

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

// A Decoder must produce exactly what DecodeFile produces, record for record —
// DecodeFile is only a convenience wrapper over it.
func TestDecoderMatchesDecodeFile(t *testing.T) {
	cpy := "01 R.\n 05 A PIC 9(4).\n 05 B PIC X(4).\n"
	var data []byte
	for i := 0; i < 5; i++ {
		data = append(data, zoned(1000+i, 4)...)
		data = append(data, text("ABCD", 4)...)
	}

	want, err := DecodeFile(cpy, data, Default())
	if err != nil {
		t.Fatal(err)
	}

	d, err := NewDecoder(cpy, bytes.NewReader(data), Default())
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for {
		row, err := d.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, row)
	}
	if len(got) != len(want) {
		t.Fatalf("streamed %d records, DecodeFile gave %d", len(got), len(want))
	}
	for i := range want {
		if got[i]["a"] != want[i]["a"] || got[i]["b"] != want[i]["b"] {
			t.Errorf("record %d: streamed %v, DecodeFile %v", i, got[i], want[i])
		}
	}
	// Next stays at EOF once exhausted.
	if _, err := d.Next(); err != io.EOF {
		t.Errorf("Next after EOF returned %v", err)
	}
}

// The point of the Decoder is constant memory: it must never need the whole
// input at once. Decode more records than would comfortably fit as a slice of
// maps and confirm it streams through them one at a time.
func TestDecoderStreamsWithoutBuffering(t *testing.T) {
	cpy := "01 R.\n 05 A PIC 9(6).\n"
	const n = 200000
	var buf bytes.Buffer
	for i := 0; i < n; i++ {
		buf.Write(zoned(i%1000000, 6))
	}

	d, err := NewDecoder(cpy, &buf, Default())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for {
		row, err := d.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("record %d: %v", count, err)
		}
		if row["a"] != int64(count%1000000) {
			t.Fatalf("record %d: got %v", count, row["a"])
		}
		count++ // the row is dropped here; nothing accumulates
	}
	if count != n {
		t.Errorf("streamed %d records, want %d", count, n)
	}
}

// A decode error surfaces from Next rather than being deferred to the end.
func TestDecoderErrorSurfacesAtTheRecord(t *testing.T) {
	cpy := "01 R.\n 05 A PIC 9(2).\n"
	data := append(zoned(11, 2), 0x4B, 0x4B) // the second record is not zoned digits
	d, err := NewDecoder(cpy, bytes.NewReader(data), Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Next(); err != nil {
		t.Fatalf("first record: %v", err)
	}
	_, err = d.Next()
	if err == nil || err == io.EOF {
		t.Fatalf("second record should fail, got %v", err)
	}
	if !strings.Contains(err.Error(), "A") {
		t.Errorf("the error should name the field: %v", err)
	}
}

// generate_record_id must give every record a distinct id, including the
// children nested under a root — previously the counter was the number of
// *emitted* rows, so a root and its children all shared one id.
func TestRecordIDIsUniquePerRecord(t *testing.T) {
	cpy := "01 R.\n 05 SEG PIC X.\n 05 V PIC 9(2).\n"
	opt := Default()
	opt.SegmentField = "SEG"
	opt.SegmentIdLevel0 = "1"
	opt.NestChildren = true
	opt.GenerateRecordId = true
	opt.RecordLength = 3

	// root, child, child, root, child
	var data []byte
	for _, seg := range []string{"1", "2", "2", "1", "2"} {
		data = append(data, text(seg, 1)...)
		data = append(data, zoned(7, 2)...)
	}
	rows, err := DecodeFile(cpy, data, opt)
	if err != nil {
		t.Fatal(err)
	}

	seen := map[int64]bool{}
	var walk func(map[string]any)
	walk = func(r map[string]any) {
		id, ok := r["record_id"].(int64)
		if !ok {
			t.Fatalf("record without an id: %v", r)
		}
		if seen[id] {
			t.Errorf("record_id %d used more than once", id)
		}
		seen[id] = true
		// Only a root carries children.
		kids, _ := r["children"].([]any)
		for _, c := range kids {
			walk(c.(map[string]any))
		}
	}
	for _, r := range rows {
		walk(r)
	}
	if len(seen) != 5 {
		t.Errorf("saw %d distinct ids across 5 records: %v", len(seen), seen)
	}
}
