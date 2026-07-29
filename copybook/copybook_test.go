package copybook

import "testing"

const sample = `
      01  CUSTOMER-RECORD.
          05  CUST-ID           PIC 9(5).
          05  CUST-NAME         PIC X(20).
          05  BALANCE           PIC S9(7)V99 COMP-3.
          05  TXN-COUNT         PIC 9(4) COMP.
          05  FLAGS             PIC X(2) OCCURS 3 TIMES.
          05  RATE              PIC S9(3)V9(4) COMP-3.
`

func TestParsePicture(t *testing.T) {
	p, err := parsePicture("S9(7)V99")
	if err != nil {
		t.Fatal(err)
	}
	if p.Category != CatNumeric || p.Digits != 9 || p.Scale != 2 || !p.Signed {
		t.Fatalf("unexpected pic: %+v", p)
	}
	x, _ := parsePicture("X(20)")
	if x.Category != CatAlnum || x.Chars != 20 {
		t.Fatalf("unexpected alnum pic: %+v", x)
	}
}

func TestLayout(t *testing.T) {
	root, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if err := Layout(root); err != nil {
		t.Fatal(err)
	}

	// 5 + 20 + 5(packed 9d) + 2(binary 4d) + 6(2*3 occurs) + 4(packed 7d) = 42
	if got := root.RecordLength(); got != 42 {
		t.Fatalf("record length: got %d, want 42", got)
	}

	want := []struct {
		name   string
		offset int
		elem   int
		span   int
	}{
		{"CUST-ID", 0, 5, 5},
		{"CUST-NAME", 5, 20, 20},
		{"BALANCE", 25, 5, 5},
		{"TXN-COUNT", 30, 2, 2},
		{"FLAGS", 32, 2, 6},
		{"RATE", 38, 4, 4},
	}
	if len(root.Children) != len(want) {
		t.Fatalf("child count: got %d, want %d", len(root.Children), len(want))
	}
	for i, w := range want {
		c := root.Children[i]
		if c.Name != w.name || c.Offset != w.offset || c.ElemLen != w.elem || c.Span != w.span {
			t.Errorf("%s: got offset=%d elem=%d span=%d; want offset=%d elem=%d span=%d",
				c.Name, c.Offset, c.ElemLen, c.Span, w.offset, w.elem, w.span)
		}
	}
}

func TestUsageDetection(t *testing.T) {
	root, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*Node{}
	for _, c := range root.Children {
		byName[c.Name] = c
	}
	if byName["BALANCE"].Usage != Packed {
		t.Errorf("BALANCE should be Packed")
	}
	if byName["TXN-COUNT"].Usage != Binary {
		t.Errorf("TXN-COUNT should be Binary")
	}
	if byName["CUST-NAME"].Usage != Display {
		t.Errorf("CUST-NAME should be Display")
	}
	if byName["FLAGS"].Occurs != 3 {
		t.Errorf("FLAGS should occur 3 times")
	}
}

func TestComp9AndComp3U(t *testing.T) {
	cb := `
      01  X-REC.
          05  X-LE    PIC S9(4) COMP-9.
          05  X-U     PIC 9(5) COMP-3U.
`
	root, err := Parse(cb)
	if err != nil {
		t.Fatal(err)
	}
	if err := Layout(root); err != nil {
		t.Fatal(err)
	}
	byName := map[string]*Node{}
	for _, c := range root.Children {
		byName[c.Name] = c
	}
	le := byName["X-LE"]
	if le.Usage != Binary || !le.BinaryLittleEndian {
		t.Errorf("X-LE should be little-endian binary: usage=%v le=%v", le.Usage, le.BinaryLittleEndian)
	}
	u := byName["X-U"]
	if u.Usage != Packed || !u.PackedUnsigned {
		t.Errorf("X-U should be unsigned packed: usage=%v unsigned=%v", u.Usage, u.PackedUnsigned)
	}
}

func TestODOBound(t *testing.T) {
	// An explicit OCCURS ... TO max is the bound.
	if got := ODOBound(&Node{Occurs: 100, DependingOn: "CNT"}); got != 100 {
		t.Errorf("declared max: got %d want 100", got)
	}
	// No explicit max (Occurs<=1) falls back to the hard safety cap.
	if got := ODOBound(&Node{Occurs: 1, DependingOn: "CNT"}); got != MaxODOCount {
		t.Errorf("fallback: got %d want %d", got, MaxODOCount)
	}
}

func TestSyncAlignment(t *testing.T) {
	cb := `
      01  SYNC-REC.
          05  A  PIC X.
          05  B  PIC S9(4) COMP SYNC.
          05  C  PIC X.
          05  D  PIC S9(9) COMP SYNC.
          05  E  PIC X.
          05  F  PIC S9(9) COMP.
`
	root, err := Parse(cb)
	if err != nil {
		t.Fatal(err)
	}
	if err := Layout(root); err != nil {
		t.Fatal(err)
	}
	byName := map[string]*Node{}
	for _, c := range root.Children {
		byName[c.Name] = c
	}
	// B halfword-aligned (1->2), D fullword-aligned (5->8); F is COMP but NOT
	// SYNC, so it is not aligned and sits immediately after E at 13.
	want := map[string]int{"A": 0, "B": 2, "C": 4, "D": 8, "E": 12, "F": 13}
	for name, off := range want {
		if byName[name] == nil {
			t.Fatalf("missing field %s", name)
		}
		if got := byName[name].Offset; got != off {
			t.Errorf("%s offset: got %d want %d", name, got, off)
		}
	}
	if got := root.RecordLength(); got != 17 {
		t.Errorf("record length: got %d want 17", got)
	}
}

func TestSyncGroupPropagation(t *testing.T) {
	// SYNCHRONIZED on a group applies to its subordinate elementary items.
	cb := `
      01  G-REC.
          05  X    PIC X.
          05  GRP  SYNC.
              10  Y  PIC S9(4) COMP.
`
	root, err := Parse(cb)
	if err != nil {
		t.Fatal(err)
	}
	if err := Layout(root); err != nil {
		t.Fatal(err)
	}
	var grp, y *Node
	for _, c := range root.Children {
		if c.Name == "GRP" {
			grp = c
			for _, cc := range c.Children {
				if cc.Name == "Y" {
					y = cc
				}
			}
		}
	}
	if grp == nil || y == nil {
		t.Fatal("GRP/Y not found")
	}
	// GRP starts at 1 (after X); Y needs halfword alignment, so a slack byte is
	// inserted inside GRP: Y sits at group-relative offset 1 -> absolute 2.
	if grp.Offset != 1 {
		t.Errorf("GRP offset: got %d want 1", grp.Offset)
	}
	if y.Offset != 1 {
		t.Errorf("Y offset (in group): got %d want 1", y.Offset)
	}
	if abs := grp.Offset + y.Offset; abs%2 != 0 {
		t.Errorf("Y absolute offset %d not halfword-aligned", abs)
	}
}

func TestEditedPicture(t *testing.T) {
	cases := []struct {
		pic    string
		width  int
		scale  int
		signed bool
	}{
		{"ZZ,ZZ9.99", 9, 2, false},
		{"$$$,$$9.99", 10, 2, false},
		{"99999-", 6, 0, true},
		{"+9(5)", 6, 0, true},
		{"ZZZ9CR", 6, 0, true},
		{"----.99", 7, 2, true},
	}
	for _, c := range cases {
		p, err := parsePicture(c.pic)
		if err != nil {
			t.Errorf("%s: %v", c.pic, err)
			continue
		}
		if p.Category != CatEdited {
			t.Errorf("%s: category %v, want CatEdited", c.pic, p.Category)
			continue
		}
		if p.Chars != c.width || p.Scale != c.scale || p.Signed != c.signed {
			t.Errorf("%s: got width=%d scale=%d signed=%v, want %d/%d/%v",
				c.pic, p.Chars, p.Scale, p.Signed, c.width, c.scale, c.signed)
		}
	}
	// A plain numeric/alnum must NOT be classified as edited.
	if p, _ := parsePicture("S9(7)V99"); p.Category != CatNumeric {
		t.Errorf("S9(7)V99 misclassified as %v", p.Category)
	}
	// A PICTURE whose only non-numeric symbol is a literal '.' is a zoned
	// numeric that stores the point, not a report-edited string: its digits
	// still carry an overpunched sign, so it must decode through the zoned path.
	for _, c := range []struct {
		pic                   string
		digits, scale, stored int
		signed                bool
	}{
		{"9(3).9(2)", 5, 2, 6, false},
		{"S9(3).99", 5, 2, 6, true},
		{"S9(4).9(4)", 8, 4, 9, true},
	} {
		p, err := parsePicture(c.pic)
		if err != nil {
			t.Errorf("%s: %v", c.pic, err)
			continue
		}
		if p.Category != CatNumeric || !p.ExplicitPoint {
			t.Errorf("%s: category=%v explicitPoint=%v, want CatNumeric with an explicit point",
				c.pic, p.Category, p.ExplicitPoint)
			continue
		}
		if p.Digits != c.digits || p.Scale != c.scale || p.Signed != c.signed {
			t.Errorf("%s: digits=%d scale=%d signed=%v, want %d/%d/%v",
				c.pic, p.Digits, p.Scale, p.Signed, c.digits, c.scale, c.signed)
		}
		n := &Node{Name: "F", Occurs: 1, Pic: p, Usage: Display}
		if got, _ := elemBytes(n); got != c.stored {
			t.Errorf("%s: stored width %d, want %d (digits + the literal point)", c.pic, got, c.stored)
		}
	}
	if p, _ := parsePicture("X(20)"); p.Category != CatAlnum {
		t.Errorf("X(20) misclassified as %v", p.Category)
	}
}
