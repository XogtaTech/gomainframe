package encoding

import "testing"

// A tiny synthetic mixed page: SBCS half = cp037, DBCS half maps two host codes
// to CJK ideographs plus the ideographic space. Registered under "cptest".
func init() {
	RegisterDBCS("cp037", DBCSTable{
		0x4040: '\u3000', // ideographic space
		0x448A: '\u6F22', // 漢
		0x457C: '\u5B57', // 字
	}, "cptest")
}

func TestDBCSRegistration(t *testing.T) {
	if !IsDBCS("cptest") {
		t.Fatal("cptest should be registered as DBCS")
	}
	if IsDBCS("cp037") {
		t.Error("cp037 is single-byte, not DBCS")
	}
	if _, err := NewMixedDecoder("nope", TrimNone); err == nil {
		t.Error("expected error for unregistered mixed page")
	}
}

func TestDecodeDoublePIC_N(t *testing.T) {
	d, err := NewMixedDecoder("cptest", TrimRight)
	if err != nil {
		t.Fatal(err)
	}
	// 漢字 followed by an ideographic-space pad; TrimRight should drop the pad.
	raw := []byte{0x44, 0x8A, 0x45, 0x7C, 0x40, 0x40}
	if got := d.DecodeDouble(raw); got != "漢字" {
		t.Errorf("DecodeDouble: got %q want 漢字", got)
	}
	// A dangling half-character must not panic and yields the substitution rune.
	if got := d.DecodeDouble([]byte{0x44, 0x8A, 0x45}); got != "漢\uFFFD" {
		t.Errorf("odd length: got %q", got)
	}
}

func TestDecodeMixedSISO(t *testing.T) {
	d, err := NewMixedDecoder("cptest", TrimNone)
	if err != nil {
		t.Fatal(err)
	}
	// "A" <SO> 漢 <SI> "B"  (cp037: A=0xC1, B=0xC2)
	raw := []byte{0xC1, shiftOut, 0x44, 0x8A, shiftIn, 0xC2}
	if got := d.DecodeMixed(raw); got != "A漢B" {
		t.Errorf("DecodeMixed: got %q want A漢B", got)
	}
	// Unmapped double-byte code -> U+FFFD, and unknown before SI stays double.
	raw2 := []byte{shiftOut, 0x99, 0x99, shiftIn}
	if got := d.DecodeMixed(raw2); got != "\uFFFD" {
		t.Errorf("unmapped DBCS: got %q want \uFFFD", got)
	}
}
