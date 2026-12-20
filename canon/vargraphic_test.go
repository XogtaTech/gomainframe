package canon

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/db2"
	"github.com/xogtatech/gomainframe/encode"
)

// A DB2 VARGRAPHIC column is a 2-byte big-endian length that counts
// double-byte characters, not bytes (a VARCHAR's counts bytes), followed by
// that many characters. The record below is laid out that way by hand: a
// 12-byte area (POSITION(1:12)) holding 2 characters, 漢字, followed by bytes
// past the length that are not part of the value.
var vargraphicCard = `INTO TABLE T
  (W POSITION(1:12) VARGRAPHIC,
   X POSITION(13:14) CHAR(2))`

var vargraphicRecord = []byte{
	0x00, 0x02, // length: 2 double-byte characters (4 bytes)
	0x44, 0x8A, 0x45, 0x7C, // 漢字
	0x44, 0x8A, 0x44, 0x8A, 0x44, 0x8A, // stale bytes past the length
	0xC1, 0xC2, // X = "AB"
}

func vargraphicCodec(t *testing.T, codePage string) *Codec {
	t.Helper()
	root, err := db2.Parse(vargraphicCard)
	if err != nil {
		t.Fatal(err)
	}
	opt := DefaultEncode()
	opt.CodePage = codePage
	c, err := NewCodecFromRoot(root, opt)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestVargraphicDecodeCountsCharacters(t *testing.T) {
	row, err := vargraphicCodec(t, "cpcanon").Decode(vargraphicRecord)
	if err != nil {
		t.Fatal(err)
	}
	if row["w"] != "漢字" || row["x"] != "AB" {
		t.Errorf("w=%q x=%q, want 漢字 / AB", row["w"], row["x"])
	}
	// Without a double-byte page the value is the hex of exactly the
	// characters the prefix names: no prefix bytes, nothing past the length.
	row, err = vargraphicCodec(t, "cp037").Decode(vargraphicRecord)
	if err != nil {
		t.Fatal(err)
	}
	if row["w"] != "448a457c" {
		t.Errorf("hex w=%q, want 448a457c", row["w"])
	}
}

func TestVargraphicEncodeRoundTrip(t *testing.T) {
	for _, cp := range []string{"cpcanon", "cp037"} {
		c := vargraphicCodec(t, cp)
		row, err := c.Decode(vargraphicRecord)
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.Encode(row)
		if err != nil {
			t.Fatalf("%s: %v", cp, err)
		}
		// Prefix in characters, the characters, then double-byte spaces.
		want := []byte{0x00, 0x02, 0x44, 0x8A, 0x45, 0x7C, 0x40, 0x40, 0x40, 0x40, 0x40, 0x40, 0xC1, 0xC2}
		if !bytes.Equal(out, want) {
			t.Fatalf("%s: encoded % X\nwant          % X", cp, out, want)
		}
		again, err := c.Decode(out)
		if err != nil || again["w"] != row["w"] || again["x"] != row["x"] {
			t.Fatalf("%s: round trip %v -> %v (%v)", cp, row, again, err)
		}
	}
	// The area after the prefix holds 5 characters; a sixth does not fit.
	c := vargraphicCodec(t, "cpcanon")
	if _, err := c.Encode(map[string]any{"w": strings.Repeat("漢", 5), "x": "AB"}); err != nil {
		t.Fatalf("5 characters fill the area: %v", err)
	}
	if _, err := c.Encode(map[string]any{"w": strings.Repeat("漢", 6), "x": "AB"}); !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("6 characters in a 5-character area: err %v, want encode.ErrOverflow", err)
	}
}

// The 2-byte prefix names at most 65535 characters (131070 bytes), so the
// limit applies in characters, not at 65535 bytes as for a VARCHAR.
func TestVargraphicLengthLimitIsInCharacters(t *testing.T) {
	const elem = 2 + 2*65536
	root := &copybook.Node{Name: "R", Occurs: 1, ElemLen: elem, Span: elem, Children: []*copybook.Node{
		{
			Name: "W", Occurs: 1, Usage: copybook.Display, ElemLen: elem, Span: elem, VarLen: 2,
			Pic: &copybook.PicInfo{Category: copybook.CatDBCS, Chars: 65536},
		},
	}}
	opt := DefaultEncode()
	opt.CodePage = "cpcanon"
	c, err := NewCodecFromRoot(root, opt)
	if err != nil {
		t.Fatal(err)
	}
	// 40000 characters is 80000 bytes: over 65535 bytes, well within the prefix.
	b, err := c.Encode(map[string]any{"w": strings.Repeat("漢", 40000)})
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != 0x9C || b[1] != 0x40 { // 40000 = 0x9C40
		t.Fatalf("40000-character prefix % X, want 9C 40", b[:2])
	}
	row, err := c.Decode(b)
	if err != nil || row["w"] != strings.Repeat("漢", 40000) {
		t.Fatalf("40000-character round trip failed (%v)", err)
	}
	b, err = c.Encode(map[string]any{"w": strings.Repeat("漢", 65535)})
	if err != nil {
		t.Fatal(err)
	}
	if b[0] != 0xFF || b[1] != 0xFF {
		t.Fatalf("65535-character prefix % X, want FF FF", b[:2])
	}
	if _, err := c.Encode(map[string]any{"w": strings.Repeat("漢", 65536)}); !errors.Is(err, encode.ErrOverflow) {
		t.Fatalf("65536 characters: err %v, want encode.ErrOverflow", err)
	}
}
