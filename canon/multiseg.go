package canon

import (
	"strconv"
	"strings"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/encoding"
)

// redefineTargets returns the set of (upper-cased) names that are redefined by
// some sibling — i.e. the "base" members of redefine overlap groups.
func redefineTargets(root *copybook.Node) map[string]bool {
	set := map[string]bool{}
	for _, c := range root.Children {
		if c.Redefines != "" {
			set[strings.ToUpper(c.Redefines)] = true
		}
	}
	return set
}

// isRedefineMember reports whether a node participates in a redefine overlap
// group (either a redefiner or a redefined base).
func isRedefineMember(n *copybook.Node, targets map[string]bool) bool {
	return n.Redefines != "" || targets[strings.ToUpper(n.Name)]
}

// findFieldC locates the named field anywhere in the record, not merely among
// the 01's direct children. A discriminator is routinely one level down, in the
// group of fields common to every view:
//
//	01  SUMMARY-REC.
//	    02  COMMON-SUMMARY-REC.
//	        05  COM-RECORD-TYPE-CODE  PIC X(03).   <- the discriminator
//	    02  DHS-SUMMARY               PIC X(967).
//	    02  TAS-SUMMARY REDEFINES DHS-SUMMARY. ...
//
// Searching only the direct children found nothing there, readSegID returned
// "", no view ever matched its segment id, and every redefine was decoded over
// every record — which is how a text field ends up being read as a zoned number.
//
// The walk is breadth-first, so the shallowest match wins and the result does
// not depend on how deeply an unrelated group happens to nest. Two subtrees are
// never entered: a redefine member (which view is live is what the
// discriminator decides, so reading it out of an overlaid view would be
// circular) and an OCCURS table (a repeated field has one offset per element
// and cannot identify the record).
// It returns the field together with its offset from the start of the record.
// That second result is the whole reason this is not a one-liner: Node.Offset is
// relative to the parent item, so it equals the record offset only for a direct
// child of the 01. A nested field's own Offset points into its group, and using
// it against the record would read whatever happens to sit at that distance from
// byte zero — silently, and usually as a plausible-looking value.
func findFieldC(root *copybook.Node, name string) (*copybook.Node, int) {
	if name == "" {
		return nil, 0
	}
	type entry struct {
		node *copybook.Node
		base int // record offset of node itself
	}
	queue := []entry{{root, 0}}
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		for _, c := range e.node.Children {
			if strings.EqualFold(c.Name, name) {
				return c, e.base + c.Offset
			}
		}
		for _, c := range e.node.Children {
			if c.IsGroup() && !isSearchBarrier(c) {
				queue = append(queue, entry{c, e.base + c.Offset})
			}
		}
	}
	return nil, 0
}

// isSearchBarrier reports whether a group must not be searched for a
// discriminator: a redefine view, or a repeating table.
func isSearchBarrier(n *copybook.Node) bool {
	return n.Redefines != "" || n.Occurs > 1 || n.DependingOn != ""
}

// readSegID decodes the segment discriminator field of a record to its key.
func readSegID(root *copybook.Node, rec []byte, dec *encoding.Decoder, field string) string {
	n, at := findFieldC(root, field)
	if n == nil {
		return ""
	}
	end := at + n.ElemLen
	if at < 0 || end > len(rec) {
		return ""
	}
	cell := rec[at:end]
	if n.Pic != nil && n.Pic.Category == copybook.CatAlnum {
		return strings.TrimRight(dec.String(cell), " \x00")
	}
	if iv, ok := rawInt(n, cell, zonedCharset(dec)); ok {
		return strconv.FormatInt(iv, 10)
	}
	return ""
}
