package canon

import (
	"runtime"
	"strings"
	"testing"
)

// An ODO count is data. Before it sizes anything it must be shown to fit the
// record: a 7-byte record whose counter says 1,048,576 used to preallocate a
// 16 MiB slice and only then fail on the first element past the end.
func TestODOCountIsCheckedAgainstTheRecordBeforeAllocating(t *testing.T) {
	const cpy = "01 R.\n 05 CNT PIC 9(7).\n 05 T PIC X(4) OCCURS 1 TO 1048576 DEPENDING ON CNT.\n"
	rec := zoned(1048576, 7)
	opt := Default()
	opt.RecordLength = len(rec)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := DecodeFile(cpy, rec, opt)
	runtime.ReadMemStats(&after)

	if err == nil {
		t.Fatal("a counter claiming a million entries in a 7-byte record was accepted")
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 { // code-page tables and setup take ~1 MiB
		t.Fatalf("decoding a 7-byte record allocated %d KiB", grew>>10)
	}
	if !strings.Contains(err.Error(), "ODO count") {
		t.Fatalf("want an ODO count error, got: %v", err)
	}
}

// The check is a lower bound: a nested table that may be empty counts as
// zero bytes, so a record that does fit is never refused.
func TestODOFitCheckCountsNestedTablesAsEmpty(t *testing.T) {
	const cpy = "01 R.\n 05 CNT PIC 9(1).\n 05 G OCCURS 1 TO 5 DEPENDING ON CNT.\n" +
		"  10 N PIC 9(1).\n  10 X PIC X(1) OCCURS 0 TO 9 DEPENDING ON N.\n"
	// Three groups, each with an empty inner table: 1 + 3*1 bytes.
	rec := cat(zoned(3, 1), zoned(0, 1), zoned(0, 1), zoned(0, 1))
	opt := Default()
	opt.RecordLength = len(rec)
	rows, err := DecodeFile(cpy, rec, opt)
	if err != nil {
		t.Fatalf("a record that fits was refused: %v", err)
	}
	if got := len(rows[0]["g"].([]any)); got != 3 {
		t.Fatalf("decoded %d groups, want 3", got)
	}
}
