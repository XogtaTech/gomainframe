package canon

import (
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/decode"
	"github.com/xogtatech/gomainframe/encoding"
)

// decodeRecordDyn decodes a record with a per-record dynamic layout, resolving
// OCCURS DEPENDING ON counts from counter fields read earlier in the record.
//
// It applies the same per-field options as the fixed-layout path in DecodeFile:
// dropped FILLERs, REDEFINES/segment selection, debug hex columns and
// non-terminal raw strings. Field-level bounds and error policy live in
// decodeBounded, which both paths share.
func decodeRecordDyn(root *copybook.Node, rec []byte, dec *encoding.Decoder, opt Options,
	segID string, targets, nonTerm map[string]bool) (map[string]any, error) {

	multiseg := opt.SegmentField != ""
	counters := map[string]int64{}
	row := make(map[string]any, len(root.Children))
	childStart := make(map[string]int, len(root.Children))
	cursor := 0

	for _, c := range root.Children {
		base := cursor
		if c.Redefines != "" {
			if st, ok := childStart[strings.ToUpper(c.Redefines)]; ok {
				base = st
			}
		}
		childStart[strings.ToUpper(c.Name)] = base

		// A redefine member that is not the live view for this segment is not
		// decoded at all — its bytes belong to the sibling that is live.
		if multiseg && isRedefineMember(c, targets) &&
			opt.RedefineSegmentIdMap[strings.ToUpper(c.Name)] != segID {
			if end := base + c.Span; end > cursor {
				cursor = end
			}
			if !c.Drop {
				row[sanitize(c.Name)] = nil
			}
			continue
		}

		v, consumed, err := decodeDyn(c, rec, base, counters, dec, opt)
		if err != nil {
			return nil, err
		}
		if c.Redefines == "" {
			cursor = base + consumed
		} else if end := base + consumed; end > cursor {
			cursor = end
		}
		if c.Drop {
			continue
		}
		row[sanitize(c.Name)] = v

		// debug hex + non-terminal raw string (top-level only, as on the fixed path)
		if opt.Debug && !c.IsGroup() && base+c.ElemLen <= len(rec) {
			row[sanitize(c.Name)+"_debug"] = hex.EncodeToString(rec[base : base+c.ElemLen])
		}
		if c.IsGroup() && nonTerm[strings.ToUpper(c.Name)] && base+consumed <= len(rec) {
			row[sanitize(c.Name)+"_raw"] = dec.String(rec[base : base+consumed])
		}
	}
	return row, nil
}

// decodeDyn decodes a node at an absolute base offset, returning the value and
// the number of bytes it consumed.
func decodeDyn(n *copybook.Node, rec []byte, base int, counters map[string]int64, dec *encoding.Decoder, opt Options) (any, int, error) {
	occurs := n.Occurs
	if n.DependingOn != "" {
		cv, ok := counters[strings.ToUpper(n.DependingOn)]
		if !ok {
			return nil, 0, fmt.Errorf("canon: ODO counter %q for %q not decoded yet", n.DependingOn, n.Name)
		}
		occurs = int(cv)
		if occurs < 0 {
			return nil, 0, fmt.Errorf("canon: negative ODO count %d for %q", occurs, n.Name)
		}
		if max := copybook.ODOBound(n); occurs > max {
			return nil, 0, fmt.Errorf("canon: ODO count %d for %q exceeds maximum %d", occurs, n.Name, max)
		}
	}

	if occurs != 1 || n.DependingOn != "" {
		// A data-driven count must fit the record before it sizes anything.
		// minElemLen is a lower bound (a nested table that may be empty counts
		// as zero), so a record that fits is never refused here. Under the
		// short-record policies the missing entries become nulls, as before,
		// but the slice is still sized by what the record holds, not by the
		// claim.
		remaining := len(rec) - base
		if remaining < 0 {
			remaining = 0
		}
		minLen := minElemLen(n)
		strict := opt.OnShort == "" && !opt.OnFieldErrorNull
		if n.DependingOn != "" && strict && minLen > 0 && occurs > remaining/minLen {
			return nil, 0, fmt.Errorf("canon: ODO count %d for %q needs at least %d bytes; the record has %d from offset %d",
				occurs, n.Name, int64(occurs)*int64(minLen), remaining, base)
		}
		capHint := occurs
		if minLen > 0 && capHint > remaining/minLen+1 {
			capHint = remaining/minLen + 1
		} else if minLen == 0 && capHint > 1024 {
			capHint = 1024
		}
		list := make([]any, 0, capHint)
		total := 0
		for k := 0; k < occurs; k++ {
			ev, ec, err := decodeElemDyn(n, rec, base+total, counters, dec, opt)
			if err != nil {
				return nil, 0, err
			}
			list = append(list, ev)
			total += ec
		}
		return list, total, nil
	}
	return decodeElemDyn(n, rec, base, counters, dec, opt)
}

func decodeElemDyn(n *copybook.Node, rec []byte, base int, counters map[string]int64, dec *encoding.Decoder, opt Options) (any, int, error) {
	if n.IsGroup() {
		m := make(map[string]any, len(n.Children))
		off, maxEnd := 0, 0
		childStart := make(map[string]int, len(n.Children))
		for _, c := range n.Children {
			cbase := base + off
			if c.Redefines != "" {
				if st, ok := childStart[strings.ToUpper(c.Redefines)]; ok {
					cbase = st
				}
			}
			cv, ce, err := decodeDyn(c, rec, cbase, counters, dec, opt)
			if err != nil {
				return nil, 0, err
			}
			childStart[strings.ToUpper(c.Name)] = cbase
			if !c.Drop {
				m[sanitize(c.Name)] = cv
			}
			if c.Redefines == "" {
				off += ce
			}
			if end := (cbase - base) + ce; end > maxEnd {
				maxEnd = end
			}
		}
		if maxEnd > off {
			off = maxEnd
		}
		return m, off, nil
	}

	// Stash the integer value so a later ODO clause can depend on this field.
	// The counter is read from the raw cell, before any on-short padding.
	if base >= 0 && base+n.ElemLen <= len(rec) {
		if iv, ok := rawInt(n, rec[base:base+n.ElemLen], zonedCharset(dec)); ok {
			counters[strings.ToUpper(n.Name)] = iv
		}
	}

	val, err := decodeBounded(n, rec, base, dec, opt)
	if err != nil {
		return nil, 0, err
	}
	// A field always advances the cursor by its declared width, even when the
	// record ran short and on_short/on_field_error_null nulled it.
	return val, n.ElemLen, nil
}

// rawInt returns the integer value of an elementary numeric field (scale 0),
// used only to resolve ODO counters.
func rawInt(n *copybook.Node, cell []byte, cs decode.Charset) (int64, bool) {
	if n.Pic == nil || n.Pic.Category != copybook.CatNumeric {
		return 0, false
	}
	signed := n.Pic.Signed
	var v *big.Int
	var err error
	switch n.Usage {
	case copybook.Display:
		if n.SignSeparate {
			v, err = decode.DecodeZonedSeparateCharset(cell, n.SignLeading, false, cs)
		} else {
			v, err = decode.DecodeZonedCharset(cell, signed, n.SignLeading, false, cs)
		}
	case copybook.Packed:
		if n.PackedUnsigned {
			v, err = decode.DecodePackedUnsigned(cell)
		} else {
			v, err = decode.DecodePacked(cell, signed)
		}
	case copybook.Binary:
		v, err = decode.DecodeBinaryEndian(cell, signed, !n.BinaryLittleEndian)
	default:
		return 0, false
	}
	if err != nil || !v.IsInt64() {
		return 0, false
	}
	return v.Int64(), true
}

// minElemLen is the fewest bytes one occurrence of n can occupy: its laid-out
// length, with every nested OCCURS DEPENDING ON table taken as empty and
// REDEFINES members (which overlay a sibling) contributing nothing.
func minElemLen(n *copybook.Node) int {
	if !n.IsGroup() {
		return n.ElemLen
	}
	total := 0
	for _, c := range n.Children {
		if c.Redefines != "" || c.DependingOn != "" {
			continue
		}
		occ := c.Occurs
		if occ < 1 {
			occ = 1
		}
		// Layout bounded every span by MaxRecordBytes, so this cannot wrap.
		total += minElemLen(c) * occ
	}
	return total
}
