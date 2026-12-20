package decode

import (
	"math/big"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- test only: seeded random data for reproducible tests
	"testing"
)

// referencePacked is the pre-optimisation algorithm, kept here verbatim so the
// fast path is checked against what it replaced rather than against itself.
func referencePacked(raw []byte, signed bool) (*big.Int, error) {
	v := new(big.Int)
	ten := big.NewInt(10)
	nibbles := len(raw) * 2
	for i := 0; i < nibbles-1; i++ {
		b := raw[i/2]
		var nib byte
		if i%2 == 0 {
			nib = (b >> 4) & 0x0F
		} else {
			nib = b & 0x0F
		}
		if nib > 9 {
			return nil, errBadNibble
		}
		v.Mul(v, ten)
		v.Add(v, big.NewInt(int64(nib)))
	}
	if signed {
		switch sign := raw[len(raw)-1] & 0x0F; sign {
		case 0xA, 0xC, 0xE, 0xF:
		case 0xB, 0xD:
			v.Neg(v)
		default:
			return nil, errBadSign
		}
	}
	return v, nil
}

var errBadNibble = &decErr{"nibble"}
var errBadSign = &decErr{"sign"}

type decErr struct{ s string }

func (e *decErr) Error() string { return e.s }

func TestPackedFastPathMatchesReference(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, width := range []int{1, 2, 3, 5, 8, 9, 10} { // 10 bytes = 19 digits: the fallback
		for i := 0; i < 20000; i++ {
			raw := make([]byte, width)
			for j := range raw {
				raw[j] = byte(r.Intn(256))
			}
			for _, signed := range []bool{true, false} {
				got, gotErr := DecodePacked(raw, signed)
				want, wantErr := referencePacked(raw, signed)
				if (gotErr != nil) != (wantErr != nil) {
					t.Fatalf("width=%d signed=%v raw=%x: error mismatch: got %v, reference %v",
						width, signed, raw, gotErr, wantErr)
				}
				if gotErr != nil {
					continue
				}
				if got.Cmp(want) != 0 {
					t.Fatalf("width=%d signed=%v raw=%x: got %s, reference %s",
						width, signed, raw, got, want)
				}
			}
		}
	}
}

func TestZonedFastPathMatchesReference(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for _, width := range []int{1, 4, 9, 18, 19, 25} {
		for i := 0; i < 20000; i++ {
			raw := make([]byte, width)
			for j := range raw {
				raw[j] = byte(0xF0 | r.Intn(16))
			}
			for _, signed := range []bool{true, false} {
				got, gotErr := DecodeZoned(raw, signed, false)
				// reference: the big.Int loop
				ref := new(big.Int)
				ten := big.NewInt(10)
				bad := false
				for _, b := range raw {
					if d := b & 0x0F; d > 9 {
						bad = true
						break
					}
					ref.Mul(ref, ten)
					ref.Add(ref, big.NewInt(int64(b&0x0F)))
				}
				if signed && !bad && isNegativeZone(signByte(raw, false)) {
					ref.Neg(ref)
				}
				if bad {
					if gotErr == nil {
						t.Fatalf("width=%d raw=%x: expected an error", width, raw)
					}
					continue
				}
				if gotErr != nil {
					t.Fatalf("width=%d raw=%x: unexpected error %v", width, raw, gotErr)
				}
				if got.Cmp(ref) != 0 {
					t.Fatalf("width=%d signed=%v raw=%x: got %s, reference %s",
						width, signed, raw, got, ref)
				}
			}
		}
	}
}

func BenchmarkDecodePacked9(b *testing.B) {
	raw := []byte{0x12, 0x34, 0x56, 0x78, 0x9C} // 9 digits, signed positive
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := DecodePacked(raw, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeZoned9(b *testing.B) {
	raw := []byte{0xF1, 0xF2, 0xF3, 0xF4, 0xF5, 0xF6, 0xF7, 0xF8, 0xF9}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := DecodeZoned(raw, false, false); err != nil {
			b.Fatal(err)
		}
	}
}
