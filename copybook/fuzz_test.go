package copybook

import "testing"

// FuzzParse feeds arbitrary input to Parse (and Layout on anything that parses)
// to shake out panics on malformed copybooks. A parse error is an acceptable
// outcome; a panic is not. Run with: go test ./copybook -run x -fuzz FuzzParse
func FuzzParse(f *testing.F) {
	seeds := []string{
		"01 REC.\n 05 A PIC X(3).",
		"01 R.\n 05 N PIC S9(4) COMP.",
		"01 R.\n 05 E PIC ZZ,ZZ9.99.",
		"01 R.\n 05 G OCCURS 1 TO 5 DEPENDING ON C.\n   10 X PIC 9.",
		"01 R.\n 05 B PIC S9(9) COMP SYNC.",
		"01 R.\n 05 A PIC X.\n 05 A2 REDEFINES A PIC 9.",
		"",
		"01",
		"88 CONDITION VALUE 1.",
		"01 R REDEFINES OTHER. 88 FLAG VALUE 'Y'.",
		"66 JUNK RENAMES A THRU B. 77 SOLO PIC 99.",
		"01 BROKEN. 05 X PIC (unclosed",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		root, err := Parse(s)
		if err != nil {
			return // parse errors are expected; must not panic
		}
		if root == nil {
			return
		}
		_ = Layout(root) // layout must also not panic on parseable input
	})
}
