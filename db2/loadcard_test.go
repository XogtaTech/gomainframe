package db2

import (
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
)

func parse(t *testing.T, card string) *copybook.Node {
	t.Helper()
	root, err := Parse(card)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return root
}

func child(root *copybook.Node, name string) *copybook.Node {
	for _, c := range root.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestParsePositionsAndWidths(t *testing.T) {
	card := `LOAD DATA INDDN SYSREC INTO TABLE CUST
  (ID       POSITION(1:4)   INTEGER,
   NAME     POSITION(5:24)  CHAR(20),
   BAL      POSITION(25:29) DECIMAL(9,2),
   SMALL    POSITION(30:31) SMALLINT,
   BIG      POSITION(32:39) BIGINT)`
	root := parse(t, card)
	if root.RecordLength() != 39 {
		t.Errorf("record length = %d, want 39", root.RecordLength())
	}
	cases := []struct {
		name          string
		offset, width int
		usage         copybook.Usage
	}{
		{"ID", 0, 4, copybook.Binary},
		{"NAME", 4, 20, copybook.Display},
		{"BAL", 24, 5, copybook.Packed},
		{"SMALL", 29, 2, copybook.Binary},
		{"BIG", 31, 8, copybook.Binary},
	}
	for _, c := range cases {
		n := child(root, c.name)
		if n == nil {
			t.Errorf("%s missing", c.name)
			continue
		}
		if n.Offset != c.offset || n.ElemLen != c.width || n.Usage != c.usage {
			t.Errorf("%s: offset=%d len=%d usage=%v; want %d/%d/%v",
				c.name, n.Offset, n.ElemLen, n.Usage, c.offset, c.width, c.usage)
		}
	}
	if bal := child(root, "BAL"); bal.Pic.Digits != 9 || bal.Pic.Scale != 2 {
		t.Errorf("BAL precision/scale = %d/%d, want 9/2", bal.Pic.Digits, bal.Pic.Scale)
	}
}

// EXTERNAL (and ZONED for DECIMAL) mean the value is stored as EBCDIC text, not
// in the internal packed/binary form. Decoding those as packed yields garbage.
func TestExternalAndZonedNumerics(t *testing.T) {
	card := `INTO TABLE T
  (A POSITION(1:9)   DECIMAL EXTERNAL(9,2),
   B POSITION(10:14) DECIMAL ZONED,
   C POSITION(15:24) INTEGER EXTERNAL,
   D POSITION(25:29) DECIMAL(9,2),
   E POSITION(30:33) SMALLINT EXTERNAL)`
	root := parse(t, card)
	for _, name := range []string{"A", "B", "C", "E"} {
		n := child(root, name)
		if n == nil {
			t.Fatalf("%s missing", name)
		}
		if n.Usage != copybook.Display {
			t.Errorf("%s: usage=%v, want Display (EXTERNAL/ZONED is character data)", name, n.Usage)
		}
		if n.Pic == nil || n.Pic.Category != copybook.CatNumeric {
			t.Errorf("%s: want a numeric PICTURE, got %+v", name, n.Pic)
		}
	}
	if a := child(root, "A"); a.Pic.Digits != 9 || a.Pic.Scale != 2 {
		t.Errorf("A: digits/scale = %d/%d, want 9/2", a.Pic.Digits, a.Pic.Scale)
	}
	// The plain DECIMAL is still packed.
	if d := child(root, "D"); d.Usage != copybook.Packed {
		t.Errorf("D: usage=%v, want Packed", d.Usage)
	}
}

func TestVarcharAndGraphic(t *testing.T) {
	card := `INTO TABLE T
  (V POSITION(1:12)  VARCHAR,
   G POSITION(13:20) GRAPHIC(4),
   W POSITION(21:32) VARGRAPHIC)`
	root := parse(t, card)
	if v := child(root, "V"); v.VarLen != 2 || v.Pic.Category != copybook.CatAlnum {
		t.Errorf("VARCHAR: varlen=%d cat=%v", v.VarLen, v.Pic.Category)
	}
	if g := child(root, "G"); g.Pic.Category != copybook.CatDBCS || g.Pic.Chars != 4 {
		t.Errorf("GRAPHIC(4): cat=%v chars=%d", g.Pic.Category, g.Pic.Chars)
	}
	if w := child(root, "W"); w.VarLen != 2 || w.Pic.Chars != 5 {
		t.Errorf("VARGRAPHIC: varlen=%d chars=%d, want 2/5", w.VarLen, w.Pic.Chars)
	}
}

func TestNullIndicator(t *testing.T) {
	card := `INTO TABLE T
  (A POSITION(2:5) INTEGER NULLIF(1)=X'FF')`
	root := parse(t, card)
	a := child(root, "A")
	if !a.HasNullInd || a.NullIndAt != 0 || a.NullIndVal != 0xFF {
		t.Errorf("null indicator: has=%v at=%d val=%#x", a.HasNullInd, a.NullIndAt, a.NullIndVal)
	}
	// The indicator byte sits before the field, so it must extend the record.
	if root.RecordLength() != 5 {
		t.Errorf("record length = %d, want 5", root.RecordLength())
	}
}

func TestDecfloatWidths(t *testing.T) {
	card := `INTO TABLE T
  (A POSITION(1:8)  DECFLOAT,
   B POSITION(9:24) DECFLOAT(34))`
	root := parse(t, card)
	for name, want := range map[string]int{"A": 8, "B": 16} {
		n := child(root, name)
		if n.Usage != copybook.DecFloat || n.ElemLen != want {
			t.Errorf("%s: usage=%v len=%d, want DecFloat/%d", name, n.Usage, n.ElemLen, want)
		}
	}
}

func TestFloatWidthSelectsPrecision(t *testing.T) {
	card := `INTO TABLE T
  (A POSITION(1:4)  FLOAT,
   B POSITION(5:12) FLOAT,
   C POSITION(13:16) REAL)`
	root := parse(t, card)
	if a := child(root, "A"); a.Usage != copybook.Comp1 {
		t.Errorf("4-byte FLOAT: usage=%v, want Comp1", a.Usage)
	}
	if b := child(root, "B"); b.Usage != copybook.Comp2 {
		t.Errorf("8-byte FLOAT: usage=%v, want Comp2", b.Usage)
	}
	if c := child(root, "C"); c.Usage != copybook.Comp1 {
		t.Errorf("REAL: usage=%v, want Comp1", c.Usage)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"no field list":     `LOAD DATA INDDN SYSREC`,
		"end before start":  `INTO TABLE T (A POSITION(9:4) INTEGER)`,
		"unsupported type":  `INTO TABLE T (A POSITION(1:4) XMLTYPE)`,
		"unparseable claus": `INTO TABLE T (A INTEGER)`,
	}
	for name, card := range cases {
		if _, err := Parse(card); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestSplitTopLevelIgnoresNestedCommas(t *testing.T) {
	card := `INTO TABLE T
  (A POSITION(1:5) DECIMAL(9,2),
   B POSITION(6:9) INTEGER)`
	root := parse(t, card)
	if len(root.Children) != 2 {
		t.Fatalf("got %d fields, want 2 (the comma in DECIMAL(9,2) must not split)", len(root.Children))
	}
}
