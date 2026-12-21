// Package db2 parses a DB2 for z/OS UNLOAD control card into a record layout.
//
// A DB2 UNLOAD carries no copybook. Its schema is the LOAD control card DB2
// writes alongside the data (the SYSPUNCH output), which names each column, its
// absolute position, its type and any null indicator. Parse turns that into the
// same copybook.Node tree the rest of the library uses, so an UNLOAD extract
// decodes through canon exactly as a copybook-described file does.
//
// Because a LOAD card gives absolute positions, the returned root is already
// laid out — Offset, ElemLen and Span are set. Do not call copybook.Layout on
// it.
package db2

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/xogtatech/gomainframe/copybook"
)

var (
	reList     = regexp.MustCompile(`(?is)INTO\s+TABLE\s+\S+\s*\((.*)\)`)
	reClause   = regexp.MustCompile(`(?is)^\s*([A-Za-z0-9_$#@-]+)\s+POSITION\s*\(\s*(\d+)\s*:\s*(\d+)\s*\)\s*(.*?)\s*$`)
	reNullif   = regexp.MustCompile(`(?is)NULLIF\s*\(\s*(\d+)\s*\)\s*=\s*X'([0-9A-Fa-f]{2})'`)
	reCharN    = regexp.MustCompile(`(?is)^CHAR\s*\(\s*(\d+)\s*\)`)
	reGraphicN = regexp.MustCompile(`(?is)^GRAPHIC\s*\(\s*(\d+)\s*\)`)
	reDecimal  = regexp.MustCompile(`(?is)^(?:DECIMAL|DEC|NUMERIC)\s*\(\s*(\d+)\s*(?:,\s*(\d+)\s*)?\)`)
)

// Parse parses a LOAD control card and returns a laid-out record root.
func Parse(text string) (*copybook.Node, error) {
	m := reList.FindStringSubmatch(text)
	if m == nil {
		return nil, fmt.Errorf("db2: no INTO TABLE ( ... ) field list found")
	}
	clauses := splitTopLevel(m[1])
	root := &copybook.Node{Level: 1, Name: "RECORD", Occurs: 1}
	maxEnd := 0
	for _, raw := range clauses {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		n, end, err := parseClause(raw)
		if err != nil {
			return nil, err
		}
		root.Children = append(root.Children, n)
		if end > maxEnd {
			maxEnd = end
		}
		if n.HasNullInd && n.NullIndAt+1 > maxEnd {
			maxEnd = n.NullIndAt + 1
		}
	}
	if len(root.Children) == 0 {
		return nil, fmt.Errorf("db2: field list is empty")
	}
	root.ElemLen = maxEnd
	root.Span = maxEnd
	return root, nil
}

// parseClause parses one "NAME POSITION(s:e) TYPE [NULLIF(p)=X'hh']" clause and
// returns the node plus its end position (1-based inclusive).
func parseClause(raw string) (*copybook.Node, int, error) {
	m := reClause.FindStringSubmatch(raw)
	if m == nil {
		return nil, 0, fmt.Errorf("db2: cannot parse clause %q", raw)
	}
	name := m[1]
	start, err := position(m[2], name)
	if err != nil {
		return nil, 0, err
	}
	end, err := position(m[3], name)
	if err != nil {
		return nil, 0, err
	}
	rest := m[4]
	if end < start {
		return nil, 0, fmt.Errorf("db2: %s POSITION(%d:%d) end before start", name, start, end)
	}
	width := end - start + 1

	n := &copybook.Node{Level: 5, Name: name, Occurs: 1, Offset: start - 1, ElemLen: width, Span: width}

	// Null indicator (strip it out of the type text first).
	typeText := rest
	if nm := reNullif.FindStringSubmatch(rest); nm != nil {
		pos, err := position(nm[1], name)
		if err != nil {
			return nil, 0, err
		}
		b, _ := strconv.ParseUint(nm[2], 16, 8)
		n.HasNullInd = true
		n.NullIndAt = pos - 1
		n.NullIndVal = byte(b)
		typeText = strings.TrimSpace(strings.Replace(rest, nm[0], "", 1))
	}
	if err := applyType(n, strings.ToUpper(strings.TrimSpace(typeText)), width); err != nil {
		return nil, 0, fmt.Errorf("db2: %s: %w", name, err)
	}
	return n, end, nil
}

// position reads a 1-based byte position. Positions size the record, as a
// copybook's PICTUREs do, so they are held to the same bound: 1 to
// copybook.MaxRecordBytes. strconv.Atoi clamps an overlong number to
// MaxInt64 and the caller used to ignore the error.
func position(text, name string) (int, error) {
	v, err := strconv.Atoi(text)
	if err != nil || v < 1 || v > copybook.MaxRecordBytes {
		return 0, fmt.Errorf("db2: %s: position %s is not between 1 and %d", name, text, copybook.MaxRecordBytes)
	}
	return v, nil
}

// applyType maps a DB2 column type to Usage / PicInfo on n.
//
// A numeric type may carry an encoding modifier: EXTERNAL (and its synonym ZONED
// for DECIMAL) means the value is stored as EBCDIC characters rather than in the
// internal binary/packed form. Without this, "DECIMAL EXTERNAL" would be decoded
// as packed and produce garbage.
func applyType(n *copybook.Node, t string, width int) error {
	external := false
	for _, mod := range []string{"EXTERNAL", "ZONED"} {
		if strings.Contains(t, mod) {
			external = true
			t = strings.TrimSpace(strings.Replace(t, mod, "", 1))
		}
	}
	t = strings.TrimSpace(strings.Replace(t, "PACKED", "", 1))

	if external {
		switch {
		case reDecimal.MatchString(t):
			dm := reDecimal.FindStringSubmatch(t)
			p, _ := strconv.Atoi(dm[1])
			s := 0
			if dm[2] != "" {
				s, _ = strconv.Atoi(dm[2])
			}
			// The stored width may include a sign and/or a decimal point; the
			// digit count comes from the declared precision.
			n.Usage = copybook.Display
			n.Pic = &copybook.PicInfo{Category: copybook.CatNumeric, Digits: p, Scale: s, Signed: true}
			return nil
		case strings.HasPrefix(t, "DECIMAL"), strings.HasPrefix(t, "DEC"), strings.HasPrefix(t, "NUMERIC"),
			strings.HasPrefix(t, "SMALLINT"), strings.HasPrefix(t, "INTEGER"), t == "INT",
			strings.HasPrefix(t, "BIGINT"):
			n.Usage = copybook.Display
			n.Pic = &copybook.PicInfo{Category: copybook.CatNumeric, Digits: width, Signed: true}
			return nil
		case strings.HasPrefix(t, "FLOAT"), strings.HasPrefix(t, "DOUBLE"), strings.HasPrefix(t, "REAL"):
			// Text-form floating point: keep the characters; the caller parses.
			n.Usage = copybook.Display
			n.Pic = &copybook.PicInfo{Category: copybook.CatAlnum, Chars: width}
			return nil
		}
	}

	switch {
	case reCharN.MatchString(t) || strings.HasPrefix(t, "CHAR"):
		n.Usage = copybook.Display
		n.Pic = &copybook.PicInfo{Category: copybook.CatAlnum, Chars: width}
	case strings.HasPrefix(t, "VARCHAR"):
		n.Usage = copybook.Display
		n.Pic = &copybook.PicInfo{Category: copybook.CatAlnum, Chars: width}
		n.VarLen = 2
	case strings.HasPrefix(t, "VARGRAPHIC"):
		n.Usage = copybook.Display
		n.Pic = &copybook.PicInfo{Category: copybook.CatDBCS, Chars: (width - 2) / 2}
		n.VarLen = 2
	case reGraphicN.MatchString(t) || strings.HasPrefix(t, "GRAPHIC"):
		n.Usage = copybook.Display
		n.Pic = &copybook.PicInfo{Category: copybook.CatDBCS, Chars: width / 2}
	case strings.HasPrefix(t, "DECFLOAT"):
		// IEEE 754 decimal float (DPD); width (8 or 16) from POSITION. No Pic —
		// routed by Usage, decoded to a decimal string.
		n.Usage = copybook.DecFloat
	case strings.HasPrefix(t, "SMALLINT"):
		n.Usage = copybook.Binary
		n.Pic = &copybook.PicInfo{Category: copybook.CatNumeric, Digits: 4, Signed: true}
		n.NativeBinary = true // a DB2 integer uses its whole storage range
	case strings.HasPrefix(t, "INTEGER") || t == "INT":
		n.Usage = copybook.Binary
		n.Pic = &copybook.PicInfo{Category: copybook.CatNumeric, Digits: 9, Signed: true}
		n.NativeBinary = true // a DB2 integer uses its whole storage range
	case strings.HasPrefix(t, "BIGINT"):
		n.Usage = copybook.Binary
		n.Pic = &copybook.PicInfo{Category: copybook.CatNumeric, Digits: 18, Signed: true}
		n.NativeBinary = true // a DB2 integer uses its whole storage range
	case reDecimal.MatchString(t):
		dm := reDecimal.FindStringSubmatch(t)
		p, _ := strconv.Atoi(dm[1])
		s := 0
		if dm[2] != "" {
			s, _ = strconv.Atoi(dm[2])
		}
		n.Usage = copybook.Packed
		n.Pic = &copybook.PicInfo{Category: copybook.CatNumeric, Digits: p, Scale: s, Signed: true}
	case strings.HasPrefix(t, "DOUBLE"), strings.HasPrefix(t, "FLOAT"):
		// COMP-1/COMP-2 convention: no PICTURE (decoded as float via Usage).
		if width == 4 {
			n.Usage = copybook.Comp1
		} else {
			n.Usage = copybook.Comp2
		}
	case strings.HasPrefix(t, "REAL"):
		n.Usage = copybook.Comp1
	case strings.HasPrefix(t, "DATE"), strings.HasPrefix(t, "TIMESTAMP"), strings.HasPrefix(t, "TIME"):
		// DATE/TIME/TIMESTAMP EXTERNAL: fixed EBCDIC text.
		n.Usage = copybook.Display
		n.Pic = &copybook.PicInfo{Category: copybook.CatAlnum, Chars: width}
	default:
		return fmt.Errorf("unsupported DB2 type %q", t)
	}
	return nil
}

// splitTopLevel splits a field list on commas that are not inside parentheses.
func splitTopLevel(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}
