package reader

import (
	"bytes"
	"io"
	"testing"
)

// FuzzFraming feeds arbitrary bytes through every framing mode. Record framing
// is driven entirely by data-derived lengths, so it must never panic and never
// allocate beyond the configured bound, whatever the descriptors claim. Run with:
//
//	go test ./reader -run x -fuzz FuzzFraming
func FuzzFraming(f *testing.F) {
	seeds := [][]byte{
		{},
		{0x00, 0x08, 0x00, 0x00, 'A', 'B', 'C', 'D'},                         // one RDW record
		{0x00, 0x08, 0x01, 0x00, 'A', 'B', 0x00, 0x08, 0x02, 0x00, 'C', 'D'}, // spanned
		{0x00, 0x0C, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 'A', 'B', 'C', 'D'}, // BDW + RDW
		{0xFF, 0xFF, 0xFF, 0xFF},                                             // huge declared length
		[]byte("line one\nline two\n"),
		[]byte("no newline at all"),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		formats := []Format{Fixed, VariableRDW, VariableBlockedBDW, ASCIIText}
		for _, format := range formats {
			for _, spanned := range []bool{true, false} {
				cfg := DefaultConfig(format, 8)
				cfg.MaxRecordLength = 4096
				cfg.IgnoreSpannedFlag = spanned
				rr := NewWithConfig(bytes.NewReader(data), cfg)
				for i := 0; i < 64; i++ { // bound the loop: garbage may frame many tiny records
					rec, err := rr.Next()
					if err == io.EOF || err != nil {
						break
					}
					if len(rec) > cfg.MaxRecordLength {
						t.Fatalf("format %v: returned %d bytes, above max_record_length %d",
							format, len(rec), cfg.MaxRecordLength)
					}
				}
			}
		}
	})
}
