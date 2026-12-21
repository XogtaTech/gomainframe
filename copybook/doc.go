// Package copybook parses COBOL copybooks and computes the byte layout of the
// records they describe.
//
// Parsing and layout are separate steps. Parse (or ParseAll, for a member that
// declares several record layouts) turns copybook text into a tree of Nodes;
// Layout then walks that tree and assigns each node its Offset, ElemLen and
// Span. Nothing decodes data here — that is the decode and canon packages —
// so a copybook can be inspected, diffed against another tool's layout, or used
// to generate a schema without touching a data file.
//
//	root, err := copybook.Parse(copybookText)
//	if err != nil { ... }
//	if err := copybook.Layout(root); err != nil { ... }
//	fmt.Println(root.RecordLength())
//
// # Source format
//
// Copybooks arrive in fixed reference format (a sequence area in columns 1-6, an
// indicator in column 7, code in 8-72, an identification area in 73-80) and in
// free format, often in the same shop. AutoFormat, the default, strips a column
// area only when the line really looks like a fixed-format card, so a
// free-format clause that happens to cross column 72 is not silently discarded.
// ParseWithFormat forces FixedFormat or FreeFormat when the caller knows better.
//
// # Untrusted input
//
// A copybook usually travels alongside the data it describes and is no more
// trustworthy, so PICTURE repeat counts are bounded (see MaxPictureRepeat),
// OCCURS counts are bounded (MaxOccurs), every size Layout computes is checked
// arithmetic bounded by MaxRecordBytes, and levels are validated. Malformed input yields an error, never a panic or an
// unbounded allocation; FuzzParse covers this.
//
// # Supported clauses
//
// PICTURE (X, A, 9, S, V, P, N/G national, report-editing symbols and stored
// decimal points), USAGE (DISPLAY, COMP/COMP-0/COMP-4/COMP-5/BINARY, COMP-1,
// COMP-2, COMP-3, COMP-3U, COMP-9, DECFLOAT), OCCURS including DEPENDING ON,
// REDEFINES, SIGN LEADING/TRAILING SEPARATE, SYNCHRONIZED, and group nesting.
// Level 66 RENAMES and 88 condition names are recognised and skipped, as are
// the SKIP1/SKIP2/SKIP3/EJECT/TITLE compiler-directing statements.
package copybook
