package copybook

// Usage is the COBOL USAGE of an elementary item.
type Usage int

// The USAGE values an elementary item can carry. Display is the zero value,
// matching COBOL: an item with no USAGE clause is USAGE DISPLAY.
const (
	Display  Usage = iota // USAGE DISPLAY (zoned decimal / text)
	Binary                // COMP / COMP-4 / COMP-5 / BINARY
	Packed                // COMP-3 / PACKED-DECIMAL
	Comp1                 // single-precision float
	Comp2                 // double-precision float
	DecFloat              // DECFLOAT: IEEE 754 decimal float (DPD), 8 or 16 bytes
)

// Category distinguishes alphanumeric from numeric PICTURE clauses.
type Category int

// The PICTURE categories. They decide how a field's bytes are interpreted:
// text, a number, double-byte characters, or an already-formatted string.
const (
	CatAlnum   Category = iota // X / A
	CatNumeric                 // 9
	CatDBCS                    // N / G (national / graphic, double-byte)
	CatEdited                  // report-editing PICTURE (Z 0 , . / B * $ + - CR DB)
)

// PicInfo is the parsed PICTURE clause.
type PicInfo struct {
	Category Category
	Digits   int  // numeric: total digit positions (integer + fraction)
	Scale    int  // numeric: fractional digit positions (after V or from leading P)
	ScaleUp  int  // numeric: trailing-P positions (value multiplied by 10^ScaleUp)
	Signed   bool // numeric: leading S present
	Chars    int  // alnum: number of character positions

	// ExplicitPoint marks a numeric PICTURE that stores a literal decimal point
	// (e.g. "S9(3).99"): the point occupies a byte but is not a digit.
	ExplicitPoint bool
}

// Node is a single copybook data-description entry (a level item).
type Node struct {
	Level              int
	Name               string
	Redefines          string
	Occurs             int    // 1 when not an array
	DependingOn        string // set when OCCURS ... DEPENDING ON (variable arrays)
	Pic                *PicInfo
	Usage              Usage
	SignLeading        bool
	SignSeparate       bool
	Sync               bool // SYNCHRONIZED: align COMP/COMP-1/COMP-2 items on their natural boundary
	BinaryLittleEndian bool // COMP-9 (little-endian binary)
	// NativeBinary marks COMP-5 / COMPUTATIONAL-5: binary whose value range is
	// the full storage width rather than the PICTURE's digits. Decoding is the
	// same either way; the encoder uses it to decide which overflow is an error.
	NativeBinary   bool
	PackedUnsigned bool // COMP-3U (unsigned packed: no sign nibble)
	DecFloatBytes  int  // USAGE DECFLOAT storage width: 8 (decimal64) or 16 (decimal128)
	Drop           bool // excluded from output (dropped FILLER)
	Children       []*Node

	// DB2 (LOAD-card schema source) — zero-valued for copybooks:
	HasNullInd bool // field carries a separate null-indicator byte
	NullIndAt  int  // 0-based offset of the null-indicator byte
	NullIndVal byte // indicator value meaning NULL (e.g. 0xFF)
	VarLen     int  // length-prefix bytes for VARCHAR (2); 0 = fixed-length

	// Populated by Layout:
	Offset  int // byte offset relative to the start of the parent item
	ElemLen int // byte length of a single occurrence
	Span    int // ElemLen * Occurs
}

// MaxOccurs bounds an OCCURS count, and MaxRecordBytes the size Layout will
// compute for any item, the record included. Both are IBM Enterprise COBOL's
// own maxima (a table of at most 999,999,999 entries, a group of at most
// 999,999,999 bytes), so they refuse nothing a real compiler accepts; what
// they refuse is a copybook whose sizes overflow when multiplied out — X(8)
// OCCURS 2^61 used to wrap to a length of 0 and lay every later field on top
// of the table.
const (
	MaxOccurs      = 999_999_999
	MaxRecordBytes = 999_999_999
)

// MaxODOCount bounds OCCURS DEPENDING ON expansion when a copybook declares no
// explicit "TO max". A corrupt counter field in a malformed record could
// otherwise drive an unbounded loop or slice growth during decode/write.
const MaxODOCount = 1 << 20

// ODOBound returns the maximum occurrences permitted for an ODO node: the
// declared OCCURS ... TO maximum (n.Occurs) when present, otherwise MaxODOCount.
// Callers must reject a data-derived counter that exceeds this bound.
func ODOBound(n *Node) int {
	if n.Occurs > 1 {
		return n.Occurs
	}
	return MaxODOCount
}

// IsGroup reports whether the node is a group item (has sub-items). Elementary
// items — including COMP-1/COMP-2 fields that carry no PICTURE — have no
// children.
func (n *Node) IsGroup() bool { return len(n.Children) > 0 }

// RecordLength returns the fixed record length implied by the copybook, valid
// only after Layout has been called on the root.
func (n *Node) RecordLength() int { return n.Span }

// HasODO reports whether the subtree contains any OCCURS DEPENDING ON.
func HasODO(n *Node) bool {
	if n.DependingOn != "" {
		return true
	}
	for _, c := range n.Children {
		if HasODO(c) {
			return true
		}
	}
	return false
}
