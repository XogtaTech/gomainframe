package decode

import (
	"encoding/hex"
	"testing"
)

func TestDecodeDecFloat(t *testing.T) {
	// (hex bytes, expected decimal string). Vectors generated from the verified
	// DPD encoder and cross-checked against the IEEE 754-2008 decimal encoding.
	cases := []struct {
		hexStr string
		want   string
	}{
		{"2238000000000001", "1"},                                // decimal64
		{"a238000000000001", "-1"},                               //
		{"22300000000049c5", "123.45"},                           //
		{"2230000000000000", "0.00"},                             //
		{"a23000000000247c", "-98.70"},                           //
		{"6e38ff3fcff3fcff", "9999999999999999"},                 // 16 nines
		{"2206c000000000000000a395bcf049c5", "1234567890.12345"}, // decimal128
		{"a2068000000000000000000000000001", "-0.000001"},        //
		{"220805f3fcff3fcff3fcff3fcff3fcff", "99999999999999999999999999999999"},
	}
	for _, c := range cases {
		raw, err := hex.DecodeString(c.hexStr)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeDecFloat(raw)
		if err != nil {
			t.Errorf("%s: %v", c.hexStr, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %q want %q", c.hexStr, got, c.want)
		}
	}

	// Non-finite: decimal64 Infinity (combination 11110...) and NaN (11111...).
	inf, _ := hex.DecodeString("7800000000000000")
	if got, _ := DecodeDecFloat(inf); got != "Infinity" {
		t.Errorf("infinity: got %q", got)
	}
	nan, _ := hex.DecodeString("7c00000000000000")
	if got, _ := DecodeDecFloat(nan); got != "NaN" {
		t.Errorf("nan: got %q", got)
	}
}

// Every 10-bit declet, including the 24 non-canonical encodings, decodes to
// three digits 0-9: the coefficient writer relies on it.
func TestDPDDigitsInRange(t *testing.T) {
	for d := 0; d < 1024; d++ {
		d2, d1, d0 := dpd2bcd(uint16(d))
		for _, v := range []int{d2, d1, d0} {
			if v < 0 || v > 9 {
				t.Fatalf("declet %#03x decodes to %d%d%d", d, d2, d1, d0)
			}
		}
	}
}
