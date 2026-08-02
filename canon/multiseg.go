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

func findChildC(root *copybook.Node, name string) *copybook.Node {
	if name == "" {
		return nil
	}
	for _, c := range root.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

// readSegID decodes the segment discriminator field of a record to its key.
func readSegID(root *copybook.Node, rec []byte, dec *encoding.Decoder, field string) string {
	n := findChildC(root, field)
	if n == nil {
		return ""
	}
	end := n.Offset + n.ElemLen
	if n.Offset < 0 || end > len(rec) {
		return ""
	}
	cell := rec[n.Offset:end]
	if n.Pic != nil && n.Pic.Category == copybook.CatAlnum {
		return strings.TrimRight(dec.String(cell), " \x00")
	}
	if iv, ok := rawInt(n, cell); ok {
		return strconv.FormatInt(iv, 10)
	}
	return ""
}
