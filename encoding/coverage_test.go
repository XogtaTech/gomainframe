package encoding

import "testing"

func TestTrimPolicyLeftAndBoth(t *testing.T) {
	cell := []byte{0x40, 0xC1, 0xC2, 0x40}
	if got := mustDec(t, "cp037", TrimLeft).String(cell); got != "AB " {
		t.Errorf("TrimLeft: got %q", got)
	}
	if got := mustDec(t, "cp037", TrimBoth).String(cell); got != "AB" {
		t.Errorf("TrimBoth: got %q", got)
	}
}

func TestMixedDecoderTrimPolicies(t *testing.T) {
	// blanks, then a shift-out/shift-in framed 漢, then blanks
	raw := []byte{0x40, 0x40, shiftOut, 0x44, 0x8A, shiftIn, 0x40, 0x40}
	for policy, want := range map[TrimPolicy]string{
		TrimLeft: "漢  ",
		TrimBoth: "漢",
		TrimNone: "  漢  ",
	} {
		m, err := NewMixedDecoder("cptest", policy)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.DecodeMixed(raw); got != want {
			t.Errorf("policy %d: got %q, want %q", policy, got, want)
		}
	}
}

// 0x4040 is the ideographic space even when a generated table omits it.
func TestDBCSIdeographicSpaceFallback(t *testing.T) {
	RegisterDBCS("cp037", DBCSTable{0x448A: '漢'}, "cpnospace")
	m, err := NewMixedDecoder("cpnospace", TrimNone)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.DecodeDouble([]byte{0x40, 0x40}); got != "\u3000" {
		t.Errorf("got %q, want the ideographic space", got)
	}
	if got := m.DecodeDouble([]byte{0x99, 0x99}); got != "�" {
		t.Errorf("unmapped code: got %q", got)
	}
}

// A mixed page whose SBCS half does not resolve must fail, not panic.
func TestMixedDecoderBadSBCSHalf(t *testing.T) {
	RegisterDBCS("cp-does-not-exist", DBCSTable{0x4040: '\u3000'}, "cpbroken")
	if _, err := NewMixedDecoder("cpbroken", TrimNone); err == nil {
		t.Error("an unresolvable SBCS half must be an error")
	}
	if _, _, err := BuildDecoders("cpbroken", TrimNone); err == nil {
		t.Error("BuildDecoders must surface the same error")
	}
}
