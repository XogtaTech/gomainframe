package db2

import (
	"testing"

	"github.com/xogtatech/gomainframe/copybook"
)

func TestEmptyClausesAndFieldList(t *testing.T) {
	// A trailing comma leaves an empty clause, which is skipped.
	root := parse(t, "INTO TABLE T (A POSITION(1:4) INTEGER, )")
	if len(root.Children) != 1 {
		t.Errorf("got %d fields, want 1", len(root.Children))
	}
	// A field list with nothing in it is an error.
	if _, err := Parse("INTO TABLE T ( )"); err == nil {
		t.Error("an empty field list must be rejected")
	}
}

// A null indicator that sits after the last field still extends the record.
func TestNullIndicatorExtendsRecord(t *testing.T) {
	root := parse(t, "INTO TABLE T (A POSITION(1:4) INTEGER NULLIF(9)=X'FF')")
	if root.RecordLength() != 9 {
		t.Errorf("record length %d, want 9 (the indicator is the last byte)", root.RecordLength())
	}
}

func TestExternalFloatIsText(t *testing.T) {
	root := parse(t, "INTO TABLE T (A POSITION(1:12) FLOAT EXTERNAL)")
	a := child(root, "A")
	if a.Usage != copybook.Display || a.Pic.Category != copybook.CatAlnum || a.Pic.Chars != 12 {
		t.Errorf("FLOAT EXTERNAL: usage=%v pic=%+v", a.Usage, a.Pic)
	}
}
