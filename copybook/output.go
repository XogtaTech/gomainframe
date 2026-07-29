package copybook

import (
	"fmt"
	"strings"
)

// ResolveFillers walks the tree and handles FILLER items so output is sane:
//   - elementary FILLERs are dropped when dropValue is set;
//   - group FILLERs are dropped when dropGroup is set;
//   - remaining FILLERs are renamed FILLER_1, FILLER_2, … (sequential) so
//     multiple FILLERs don't collide as columns.
//
// Layout must already have run; this only affects output naming/inclusion, not
// byte offsets. Safe to call once after Layout.
func ResolveFillers(root *Node, dropGroup, dropValue bool) {
	n := 0
	var walk func(*Node)
	walk = func(node *Node) {
		for _, c := range node.Children {
			if strings.EqualFold(c.Name, "FILLER") {
				if (c.IsGroup() && dropGroup) || (!c.IsGroup() && dropValue) {
					c.Drop = true
				} else {
					n++
					c.Name = fmt.Sprintf("FILLER_%d", n)
				}
			}
			walk(c)
		}
	}
	walk(root)
}
