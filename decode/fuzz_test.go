package decode

import "testing"

// The decoders are the part of the library that consumes untrusted bytes
// directly: a corrupt tape, a mis-declared PICTURE or a wrong record length all
// end up here. None of them may panic, and none may return a value together
// with a non-nil error. Run with:
//
//	go test ./decode -run x -fuzz FuzzDecoders

func FuzzDecoders(f *testing.F) {
	seeds := [][]byte{
		{},
		{0x00},
		{0xF1, 0xF2, 0xF3},       // zoned 123
		{0xF1, 0xF2, 0xD3},       // zoned -123
		{0x12, 0x34, 0x5C},       // packed +12345
		{0x12, 0x34, 0x5D},       // packed -12345
		{0x40, 0x40, 0x40},       // EBCDIC spaces
		{0x4E, 0xF1, 0xF2},       // sign separate, leading '+'
		{0x00, 0x00, 0x00, 0x00}, // 4-byte float / binary
		{0x41, 0x10, 0x00, 0x00}, // HFP 1.0
		{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF},
		{0x22, 0x30, 0x00, 0x00, 0x00, 0x00, 0x05, 0x50}, // DECFLOAT 12.50
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, signed := range []bool{true, false} {
			for _, leading := range []bool{true, false} {
				for _, strict := range []bool{true, false} {
					if v, err := DecodeZonedStrict(raw, signed, leading, strict); err != nil && v != nil {
						t.Fatalf("DecodeZonedStrict returned both a value and an error")
					}
				}
			}
			if v, err := DecodeZonedSeparate(raw, signed); err != nil && v != nil {
				t.Fatalf("DecodeZonedSeparate returned both a value and an error")
			}
			if v, err := DecodePacked(raw, signed); err != nil && v != nil {
				t.Fatalf("DecodePacked returned both a value and an error")
			}
			for _, be := range []bool{true, false} {
				if v, err := DecodeBinaryEndian(raw, signed, be); err != nil && v != nil {
					t.Fatalf("DecodeBinaryEndian returned both a value and an error")
				}
			}
		}
		if v, err := DecodePackedUnsigned(raw); err != nil && v != nil {
			t.Fatalf("DecodePackedUnsigned returned both a value and an error")
		}
		// A COMP-3U value is unsigned by construction.
		if v, err := DecodePackedUnsigned(raw); err == nil && v.Sign() < 0 {
			t.Fatalf("DecodePackedUnsigned produced a negative value %s", v)
		}
		_, _ = DecodeFloat(raw)
		_, _ = DecodeFloatHFP(raw)
		_, _ = DecodeDecFloat(raw)
		_ = IsNull(raw)
	})
}

func FuzzParseEdited(f *testing.F) {
	for _, s := range []string{"", "   ", "$**1,234.56", "1,234.56CR", "(1,234)", "-0.00", "...", "12/31/99"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_ = ParseEdited(s)
	})
}
