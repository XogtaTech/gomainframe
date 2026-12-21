package db2

import "testing"

// A LOAD card's positions size the record the same way a copybook's PICTUREs
// do, so they are bounded the same way.
func TestPositionsAreBounded(t *testing.T) {
	for _, card := range []string{
		"LOAD DATA INTO TABLE T ( A POSITION(0:4) CHAR(4) )",
		"LOAD DATA INTO TABLE T ( A POSITION(1:2000000000) CHAR(2000000000) )",
		"LOAD DATA INTO TABLE T ( A POSITION(99999999999999999999:99999999999999999999) CHAR(1) )",
		"LOAD DATA INTO TABLE T ( A POSITION(1:4) CHAR(4) NULLIF(0)=X'FF' )",
		"LOAD DATA INTO TABLE T ( A POSITION(1:4) CHAR(4) NULLIF(2000000000)=X'FF' )",
	} {
		if root, err := Parse(card); err == nil {
			t.Errorf("accepted (record length %d): %s", root.Span, card)
		}
	}
	if _, err := Parse("LOAD DATA INTO TABLE T ( A POSITION(1:4) CHAR(4) NULLIF(5)=X'FF' )"); err != nil {
		t.Fatalf("an ordinary card was refused: %v", err)
	}
}
