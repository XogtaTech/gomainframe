package copybook

import (
	"fmt"
	"math"
	"strings"
)

// Layout walks the tree and assigns Offset (relative to the parent), ElemLen
// (bytes of a single occurrence) and Span (ElemLen * Occurs) to every node.
// It must be called once, on the root, before conversion.
func Layout(root *Node) error {
	_, _, err := computeSpan(root, 0, false)
	return err
}

// computeSpan assigns Offset (relative to parent), ElemLen and Span to n and its
// descendants. base is n's absolute offset from the record start — needed for
// SYNCHRONIZED alignment, which COBOL measures from the record start, not from
// the enclosing group. syncCtx is true when an ancestor carried SYNCHRONIZED,
// which applies to every subordinate elementary item. It returns n's Span and
// n's alignment requirement (1 unless it contains synchronized COMP/COMP-1/
// COMP-2 items).
//
// With no SYNCHRONIZED anywhere, syncCtx stays false, elemAlign always returns 1,
// no slack is inserted and ElemLen is unchanged — byte-identical to a layout
// that ignores SYNC.
func computeSpan(n *Node, base int, syncCtx bool) (int, int, error) {
	sctx := syncCtx || n.Sync
	if n.IsGroup() {
		offset := 0
		groupAlign := 1
		for _, c := range n.Children {
			if c.Redefines != "" {
				var rel int
				if sib := findSibling(n, c.Redefines); sib != nil {
					rel = sib.Offset
				} else {
					rel = offset
				}
				cs, ca, err := computeSpan(c, base+rel, sctx)
				if err != nil {
					return 0, 0, err
				}
				c.Offset = rel
				end, err := addSize(rel, cs, c.Name)
				if err != nil {
					return 0, 0, err
				}
				if end > offset {
					offset = end
				}
				if ca > groupAlign {
					groupAlign = ca
				}
				continue
			}
			// Intra-record slack: pad up to the boundary before a synchronized
			// elementary COMP/COMP-1/COMP-2 item so its absolute offset aligns.
			if a := elemAlign(c, sctx); a > 1 {
				abs := base + offset
				if pad := (a - abs%a) % a; pad > 0 {
					var err error
					if offset, err = addSize(offset, pad, c.Name); err != nil {
						return 0, 0, err
					}
				}
			}
			cs, ca, err := computeSpan(c, base+offset, sctx)
			if err != nil {
				return 0, 0, err
			}
			c.Offset = offset
			if offset, err = addSize(offset, cs, c.Name); err != nil {
				return 0, 0, err
			}
			if ca > groupAlign {
				groupAlign = ca
			}
		}
		n.ElemLen = offset
		// Inter-occurrence slack: pad each occurrence of a table so a
		// synchronized item stays aligned in every occurrence.
		if n.Occurs > 1 && groupAlign > 1 {
			n.ElemLen = roundUp(offset, groupAlign)
			if n.ElemLen > MaxRecordBytes {
				return 0, 0, sizeError(n.Name)
			}
		}
		span, err := mulSize(n.ElemLen, n.Occurs, n.Name)
		if err != nil {
			return 0, 0, err
		}
		n.Span = span
		return n.Span, groupAlign, nil
	}

	eb, err := elemBytes(n)
	if err != nil {
		return 0, 0, err
	}
	n.ElemLen = eb
	if n.Span, err = mulSize(eb, n.Occurs, n.Name); err != nil {
		return 0, 0, err
	}
	return n.Span, elemAlign(n, syncCtx), nil
}

// Every size Layout computes goes through addSize or mulSize: the operands
// come from the copybook, so a sum or product is checked against
// MaxRecordBytes before it is formed, and can neither wrap nor exceed it.

func sizeError(name string) error {
	return fmt.Errorf("copybook: %q is larger than the maximum record size of %d bytes", name, MaxRecordBytes)
}

func addSize(a, b int, name string) (int, error) {
	if a < 0 || b < 0 || b > MaxRecordBytes-a {
		return 0, sizeError(name)
	}
	return a + b, nil
}

func mulSize(a, b int, name string) (int, error) {
	if a < 0 || b < 0 || (a != 0 && b > MaxRecordBytes/a) {
		return 0, sizeError(name)
	}
	return a * b, nil
}

// elemAlign returns the storage-boundary alignment (bytes) of an elementary item
// when it is synchronized (directly or via an ancestor): binary items align on
// their own size (2/4/8), COMP-1 on 4, COMP-2 on 8. Groups, unsynchronized
// items, and DISPLAY/PACKED items (where SYNC has no effect) have alignment 1.
func elemAlign(n *Node, synced bool) int {
	if n.IsGroup() || !(synced || n.Sync) {
		return 1
	}
	switch n.Usage {
	case Comp1:
		return 4
	case Comp2:
		return 8
	case Binary:
		if n.Pic == nil {
			return 1
		}
		if w := BinaryWidth(n.Pic.Digits); w <= 8 {
			return w
		}
		return 8 // wider-than-native items align on the largest natural boundary
	default:
		return 1
	}
}

// BinaryWidth returns the storage size of a COMP/COMP-4/COMP-5/BINARY item with
// the given total digit count.
//
// Up to 18 digits this is IBM's table: 2 bytes through 4 digits, 4 through 9,
// 8 through 18. Standard COBOL stops there, but real copybooks declare wider
// binary items, so beyond 18 the width is the number of bytes needed to hold
// that many decimal digits plus a sign bit — the same rule other mainframe
// readers use. Capping at 8 silently truncated the value and shifted every
// following field.
func BinaryWidth(digits int) int {
	switch {
	case digits <= 4:
		return 2
	case digits <= 9:
		return 4
	case digits <= 18:
		return 8
	default:
		return int(math.Ceil((math.Log2(10)*float64(digits) + 1) / 8))
	}
}

// roundUp rounds x up to the next multiple of a (a >= 1).
func roundUp(x, a int) int {
	if a <= 1 {
		return x
	}
	if r := x % a; r != 0 {
		return x + (a - r)
	}
	return x
}

func findSibling(parent *Node, name string) *Node {
	for _, c := range parent.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

// elemBytes returns the storage size in bytes of a single occurrence.
func elemBytes(n *Node) (int, error) {
	if n.Pic == nil {
		// Elementary COMP-1/COMP-2/DECFLOAT items may carry no PICTURE.
		switch n.Usage {
		case Comp1:
			return 4, nil
		case Comp2:
			return 8, nil
		case DecFloat:
			if n.DecFloatBytes == 16 {
				return 16, nil
			}
			return 8, nil
		default:
			return 0, fmt.Errorf("copybook: elementary item %q has no PICTURE", n.Name)
		}
	}
	p := n.Pic
	if p.Category == CatAlnum {
		return p.Chars, nil
	}
	if p.Category == CatEdited {
		return p.Chars, nil // report-edited: one stored byte per character position
	}
	if p.Category == CatDBCS {
		return p.Chars * 2, nil // PIC N/G: double-byte per character
	}

	extra := 0
	if n.SignSeparate {
		extra++ // an explicit +/- character byte
	}
	if p.ExplicitPoint {
		extra++ // the literal '.' occupies a byte but is not a digit
	}
	switch n.Usage {
	case Display:
		return p.Digits + extra, nil
	case Packed:
		if n.PackedUnsigned {
			// COMP-3U carries no sign nibble: 2 digits per byte throughout, with
			// a leading pad nibble when the digit count is odd.
			return (p.Digits + 1) / 2, nil
		}
		return p.Digits/2 + 1, nil
	case Binary:
		return BinaryWidth(p.Digits), nil
	case Comp1:
		return 4, nil
	case Comp2:
		return 8, nil
	default:
		return 0, fmt.Errorf("copybook: unknown usage for %q", n.Name)
	}
}
