package conformance

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/xogtatech/gomainframe/canon"
	"github.com/xogtatech/gomainframe/db2"
	"github.com/xogtatech/gomainframe/encode"
)

// region is a run of bytes the round trip legitimately does not reproduce,
// and what the encoder writes there instead.
type region struct {
	off, n int
	b      byte
}

// roundTripException documents why a fixture does not come back byte for
// byte from decode -> encode, and exactly which bytes differ. Every fixture
// not listed here must round-trip byte-identically, with the decoder's
// default trimming and without it.
type roundTripException struct {
	why     string
	adjust  func(*canon.EncodeOptions)
	refuse  error    // what the default encode options return, if they refuse
	differs []region // bytes of the original replaced in the output
	// valueChanges is set when the bytes written in place of the lost ones
	// decode to a value where the original decoded to null.
	valueChanges bool
}

var roundTripExceptions = map[string]roundTripException{
	// The decoder nulls a field it cannot decode under on_field_error_null:
	// the bytes (0xABCD, not packed decimal) are gone from the row, so they
	// cannot be written back. OnMissing=low-values fills the field instead.
	"corruptf": {
		why:          "on_field_error_null replaced an undecodable field with null",
		adjust:       func(o *canon.EncodeOptions) { o.OnMissing = "low-values" },
		refuse:       canon.ErrMissing,
		differs:      []region{{2, 2, 0x00}},
		valueChanges: true, // 0x0000 is a valid unsigned packed zero
	},
	"fielderr": {
		why:          "on_field_error_null replaced an undecodable field with null",
		adjust:       func(o *canon.EncodeOptions) { o.OnMissing = "low-values" },
		refuse:       canon.ErrMissing,
		differs:      []region{{2, 2, 0x00}},
		valueChanges: true, // 0x0000 is a valid unsigned packed zero
	},
	// drop_value_fillers leaves FILLER out of the row, so it is written as
	// Filler (spaces), not the 0x4B ('.') the fixture holds.
	"filler": {
		why:     "drop_value_fillers removed the FILLER contents from the row",
		differs: []region{{2, 3, 0x40}, {9, 3, 0x40}},
	},
	// improved_null_detection reads all-spaces and all-low-values alike as
	// null; one OnMissing value cannot restore both. Record 2's NL-AMT was
	// low-values and comes back as spaces.
	"nulls": {
		why:     "null detection maps all-spaces and all-low-values both to null",
		adjust:  func(o *canon.EncodeOptions) { o.OnMissing = "spaces" },
		refuse:  canon.ErrMissing,
		differs: []region{{15, 4, 0x40}},
	},
	// The record start/end offsets are bytes the reader drops unread; the
	// writer fills them with Filler.
	"rec_offsets": {
		why:     "record_start_offset/record_end_offset bytes are not decoded",
		differs: []region{{0, 2, 0x40}, {12, 3, 0x40}, {25, 1, 0x40}},
	},
	// A record longer than its layout (the length field says 8, the copybook
	// describes 5 or 4 bytes): the bytes past the layout are not decoded.
	"rlfield": {
		why:     "record_length_field gives a record longer than the copybook",
		differs: []region{{10, 3, 0x40}},
	},
	"rlmap": {
		why:     "record_length_map gives records longer than the copybook",
		differs: []region{{4, 1, 0x40}, {9, 4, 0x40}},
	},
	// F-BIN-H is PIC S9(4) COMP holding -32768: five digits. The decoder
	// reads the halfword; writing it back needs TRUNC(BIN) semantics, and the
	// default TRUNC(STD) rightly refuses it.
	"types": {
		why:    "a PIC S9(4) COMP field holds a value wider than its PICTURE",
		adjust: func(o *canon.EncodeOptions) { o.TruncBin = true },
		refuse: encode.ErrOverflow,
	},
}

// TestRoundTripFixtures decodes every conformance fixture and encodes the
// rows back with the same options, requiring the original bytes except where
// roundTripExceptions says otherwise. It also requires that the written file
// decodes to the same rows (decode . encode . decode = decode).
func TestRoundTripFixtures(t *testing.T) {
	td := filepath.Join("..", "..", "testdata")
	matches, err := filepath.Glob(filepath.Join(td, "*.expected.json"))
	if err != nil || len(matches) == 0 {
		t.Fatal("no fixtures")
	}
	identical := 0
	for _, path := range matches {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var fx fixture
		if err := json.Unmarshal(raw, &fx); err != nil {
			t.Fatal(err)
		}
		cb, err := os.ReadFile(filepath.Join(td, fx.Copybook))
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(td, fx.Data))
		if err != nil {
			t.Fatal(err)
		}
		exc, isExc := roundTripExceptions[fx.Case]
		for _, trim := range []bool{true, false} {
			opt := fixtureOptions(fx)
			opt.TrimRight = trim
			rows, err := canon.DecodeFile(string(cb), data, opt)
			if err != nil {
				t.Fatalf("%s: decode: %v", fx.Case, err)
			}
			eo := canon.EncodeOptions{Options: opt}
			if isExc && exc.refuse != nil {
				_, err := canon.EncodeFile(string(cb), rows, eo)
				if !errors.Is(err, exc.refuse) {
					t.Errorf("%s: default options should refuse with %v, got %v", fx.Case, exc.refuse, err)
				}
			}
			if isExc && exc.adjust != nil {
				exc.adjust(&eo)
			}
			out, err := canon.EncodeFile(string(cb), rows, eo)
			if err != nil {
				t.Errorf("%s (trim=%v): encode: %v", fx.Case, trim, err)
				continue
			}
			want := append([]byte(nil), data...)
			for _, r := range exc.differs {
				for i := r.off; i < r.off+r.n; i++ {
					want[i] = r.b
				}
			}
			if !bytes.Equal(out, want) {
				t.Errorf("%s (trim=%v): round trip\n got  % X\n want % X\n orig % X", fx.Case, trim, out, want, data)
				continue
			}
			if !isExc || len(exc.differs) == 0 && exc.adjust == nil {
				identical++
			}
			if exc.valueChanges {
				continue
			}
			again, err := canon.DecodeFile(string(cb), out, opt)
			if err != nil {
				t.Errorf("%s: decoding the written file: %v", fx.Case, err)
				continue
			}
			if !reflect.DeepEqual(normalize(t, again), normalize(t, rows)) {
				t.Errorf("%s (trim=%v): written file decodes differently\n got  %v\n want %v", fx.Case, trim, again, rows)
			}
		}
	}
	t.Logf("%d fixtures x 2 trim settings, %d of those runs byte-identical with no option change", len(matches), identical)
}

// TestRoundTripFillerKept is the filler fixture decoded with its FILLER kept:
// then the FILLER bytes are in the row and come back exactly.
func TestRoundTripFillerKept(t *testing.T) {
	cb, _ := os.ReadFile("../../testdata/filler.cpy")
	data, _ := os.ReadFile("../../testdata/filler.dat")
	opt := canon.Default()
	opt.TrimRight = false
	rows, err := canon.DecodeFile(string(cb), data, opt)
	if err != nil {
		t.Fatal(err)
	}
	out, err := canon.EncodeFile(string(cb), rows, canon.EncodeOptions{Options: opt})
	if err != nil || !bytes.Equal(out, data) {
		t.Fatalf("got % X (%v), want % X", out, err, data)
	}
}

// TestRoundTripDB2Unload writes the DB2 UNLOAD fixture back from its decoded
// rows: INTEGER, SMALLINT, CHAR, DECIMAL, FLOAT (HFP), DECFLOAT(16/34), DATE
// and TIMESTAMP EXTERNAL, null indicators and a VARCHAR.
func TestRoundTripDB2Unload(t *testing.T) {
	card, err := os.ReadFile("../../testdata/db2/customer.ctl")
	if err != nil {
		t.Skip("db2 fixtures not generated")
	}
	data, err := os.ReadFile("../../testdata/db2/customer.dat")
	if err != nil {
		t.Fatal(err)
	}
	root, err := db2.Parse(string(card))
	if err != nil {
		t.Fatal(err)
	}
	opt := canon.Default()
	opt.FloatIBM = true
	opt.TrimRight = false
	c, err := canon.NewCodecFromRoot(root, canon.EncodeOptions{Options: opt})
	if err != nil {
		t.Fatal(err)
	}
	n := root.RecordLength()
	for i := 0; (i+1)*n <= len(data); i++ {
		rec := data[i*n : (i+1)*n]
		row, err := c.Decode(rec)
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Encode(row)
		if err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
		if !bytes.Equal(out, rec) {
			t.Errorf("row %d:\n got  % X\n want % X", i, out, rec)
		}
	}
}

// TestRoundTripExample covers examples/customer.dat, the README's file.
func TestRoundTripExample(t *testing.T) {
	cb, _ := os.ReadFile("../../examples/customer.cpy")
	data, _ := os.ReadFile("../../examples/customer.dat")
	for _, trim := range []bool{true, false} {
		opt := canon.Default()
		opt.TrimRight = trim
		rows, err := canon.DecodeFile(string(cb), data, opt)
		if err != nil {
			t.Fatal(err)
		}
		out, err := canon.EncodeFile(string(cb), rows, canon.EncodeOptions{Options: opt})
		if err != nil || !bytes.Equal(out, data) {
			t.Fatalf("trim=%v: %v\n got  % X\n want % X", trim, err, out, data)
		}
	}
}
