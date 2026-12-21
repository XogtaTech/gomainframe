package copybook

import (
	"fmt"
	"strconv"
	"strings"
)

var clauseKeyword = map[string]bool{
	"PIC": true, "PICTURE": true, "REDEFINES": true, "OCCURS": true,
	"USAGE": true, "VALUE": true, "SIGN": true, "SYNC": true, "SYNCHRONIZED": true,
	"JUST": true, "JUSTIFIED": true, "BLANK": true, "DISPLAY": true,
	"COMP": true, "COMP-1": true, "COMP-2": true, "COMP-3": true,
	"COMP-4": true, "COMP-5": true, "COMPUTATIONAL": true,
	"COMP-9": true, "COMPUTATIONAL-9": true, "COMP-3U": true, "COMP-0": true,
	"COMPUTATIONAL-1": true, "COMPUTATIONAL-2": true, "COMPUTATIONAL-3": true,
	"COMPUTATIONAL-4": true, "COMPUTATIONAL-5": true,
	"BINARY": true, "PACKED-DECIMAL": true, "DECFLOAT": true,
}

// SourceFormat selects how copybook lines are divided into the code area and the
// sequence/identification area.
type SourceFormat int

const (
	// AutoFormat strips columns 73-80 only when a line plausibly uses them as a
	// sequence area: the line is no longer than 80 characters and column 72 is
	// blank, so nothing in the code area is cut. Any other over-length line is
	// kept whole. This is the default, and it is what stops a free-format
	// copybook from silently losing a clause that happens to cross column 72.
	AutoFormat SourceFormat = iota
	// FixedFormat always treats columns 1-6 as the sequence area, column 7 as the
	// indicator, and columns 73-80 as the identification area.
	FixedFormat
	// FreeFormat treats every line as code, with no column significance.
	FreeFormat
)

// Parse parses copybook text and returns the root 01-level record node.
// The copybook must describe a single record (one 01 level). Line format is
// detected per AutoFormat; use ParseWithFormat to force a format.
func Parse(text string) (*Node, error) {
	return ParseWithFormat(text, AutoFormat)
}

// ParseWithFormat is Parse with an explicit source format.
func ParseWithFormat(text string, format SourceFormat) (*Node, error) {
	roots, err := ParseAllWithFormat(text, format)
	if err != nil {
		return nil, err
	}
	if len(roots) > 1 {
		return nil, fmt.Errorf("copybook: this copybook declares %d record layouts (%s); use ParseAll and Select to choose one",
			len(roots), strings.Join(RecordNames(roots), ", "))
	}
	return roots[0], nil
}

// ParseAll parses a copybook that may describe several record layouts — the
// header/detail/trailer members of one file are routinely shipped in a single
// copybook — and returns every 01-level record in declaration order.
func ParseAll(text string) ([]*Node, error) {
	return ParseAllWithFormat(text, AutoFormat)
}

// ParseAllWithFormat is ParseAll with an explicit source format.
func ParseAllWithFormat(text string, format SourceFormat) ([]*Node, error) {
	entries := tokenize(text, format)

	var roots []*Node
	var stack []*Node
	for _, toks := range entries {
		n, skip, err := parseEntry(toks)
		if err != nil {
			return nil, err
		}
		if skip {
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1].Level >= n.Level {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			roots = append(roots, n)
		} else {
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, n)
		}
		stack = append(stack, n)
	}

	if len(roots) == 0 {
		return nil, fmt.Errorf("copybook: no 01-level record found")
	}
	// A record must be declared at 01 (or 77 for a standalone elementary item).
	// A copybook that starts at 05 is a fragment meant to be COPYed inside an 01
	// in the program; standing alone it has no record boundary. Returning its
	// top-level entries as separate records made each field look like a record of
	// its own, so a caller taking roots[0] silently decoded the first field and
	// dropped the rest.
	for _, r := range roots {
		if r.Level != 1 && r.Level != 77 {
			return nil, fmt.Errorf(
				"copybook: no 01-level record found: this copybook begins at level %02d (%q) and declares %d top-level %s. "+
					"It looks like a fragment intended to be COPYed inside an 01 — wrap it in an 01 record before parsing",
				r.Level, r.Name, len(roots), plural(len(roots), "entry", "entries"))
		}
	}
	return roots, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Select returns the named record from a multi-record copybook. Matching is
// case-insensitive and treats '-' and '_' alike.
func Select(roots []*Node, name string) (*Node, error) {
	if name == "" {
		if len(roots) == 1 {
			return roots[0], nil
		}
		return nil, fmt.Errorf("copybook: this copybook declares %d record layouts (%s); a record name is required",
			len(roots), strings.Join(RecordNames(roots), ", "))
	}
	norm := func(s string) string {
		return strings.ToUpper(strings.ReplaceAll(s, "_", "-"))
	}
	for _, r := range roots {
		if norm(r.Name) == norm(name) {
			return r, nil
		}
	}
	return nil, fmt.Errorf("copybook: record %q not found (have: %s)", name, strings.Join(RecordNames(roots), ", "))
}

// RecordNames lists the 01-level record names of a parsed copybook, in
// declaration order. Callers use it to report what a copybook offers when a
// selection is required.
func RecordNames(roots []*Node) []string {
	names := make([]string, len(roots))
	for i, r := range roots {
		names[i] = r.Name
	}
	return names
}

// tokenize strips comments and the sequence/identification areas, then splits
// the token stream into entries terminated by a period.
func tokenize(text string, format SourceFormat) [][]string {
	// A copybook transferred through a DOS/Windows toolchain often ends with a
	// Ctrl-Z end-of-file marker. It is padding, not program text.
	if i := strings.IndexByte(text, 0x1A); i >= 0 {
		text = text[:i]
	}

	var sb strings.Builder
	for _, line := range strings.Split(text, "\n") {
		// Trailing blanks are never significant, and a card padded out past
		// column 80 would otherwise defeat the identification-area check below.
		line = strings.TrimRight(line, " \t\r")
		// Fixed-format indicator column (column 7, zero-based index 6).
		if format != FreeFormat && len(line) >= 7 && (line[6] == '*' || line[6] == '/') {
			continue
		}
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "*") {
			continue
		}
		lo, hi := codeArea(line, format)
		sb.WriteString(line[lo:hi])
		sb.WriteByte(' ')
	}

	return splitEntries(sb.String())
}

// codeArea returns the [start, end) span of line that is program text, excluding
// the fixed-format sequence area (columns 1-6), the indicator column (7) and the
// identification area (columns 73-80).
//
// Under AutoFormat each area is only stripped when the line really looks like a
// fixed-format card, because a free-format copybook uses those columns for code:
//
//   - columns 1-6 are dropped only when they hold non-blank text, column 7 is
//     blank or an indicator, and what remains still begins with a level number.
//     Real copybooks put change tags there ("RESERV    03 FILLER PIC X(14).").
//   - columns 73-80 are dropped only when the line is at most 80 columns and
//     column 72 is blank, so the code area ends at a token boundary. Truncating
//     unconditionally turned "PIC S9(13)V99 COMP-3." into a DISPLAY item and
//     shifted every field after it.
func codeArea(line string, format SourceFormat) (int, int) {
	switch format {
	case FreeFormat:
		return 0, len(line)
	case FixedFormat:
		lo, hi := 0, len(line)
		if hi > 72 {
			hi = 72
		}
		if lo+7 <= hi {
			lo = 7 // sequence area + indicator column
		}
		return lo, hi
	default: // AutoFormat
		lo, hi := 0, len(line)
		if hi > 72 && hi <= 80 && line[71] == ' ' {
			hi = 72
		}
		if hi >= 8 && strings.TrimSpace(line[:6]) != "" && (line[6] == ' ' || line[6] == '-') &&
			startsWithLevel(line[7:hi]) {
			lo = 7
		}
		return lo, hi
	}
}

// startsWithLevel reports whether s begins with a COBOL level number, which is
// what distinguishes a stripped sequence area from free-format code that merely
// happens to have a blank in column 7.
func startsWithLevel(s string) bool {
	s = strings.TrimLeft(s, " \t")
	i := 0
	for i < len(s) && i < 2 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || (i < len(s) && s[i] != ' ' && s[i] != '\t') {
		return false
	}
	n, err := strconv.Atoi(s[:i])
	return err == nil && validLevel(n)
}

// validLevel reports whether n is a COBOL data-description level number:
// 01-49 for the record hierarchy, 66 RENAMES, 77 independent item, 88 condition.
func validLevel(n int) bool {
	return (n >= 1 && n <= 49) || n == 66 || n == 77 || n == 88
}

// directives are compiler-directing statements that carry no storage and may
// appear without a terminating period, e.g. a bare "SKIP1" between two entries.
var directives = map[string]bool{
	"SKIP1": true, "SKIP2": true, "SKIP3": true, "EJECT": true, "TITLE": true,
}

func splitEntries(text string) [][]string {
	fields := strings.Fields(text)
	var entries [][]string
	var cur []string
	for _, t := range fields {
		// A compiler-directing statement in level position is not part of the
		// following entry. SKIP1/EJECT often appear with no terminating period,
		// so they would otherwise be read as that entry's level number.
		if len(cur) == 0 && directives[strings.ToUpper(strings.TrimSuffix(t, "."))] {
			continue
		}
		switch {
		case t == ".":
			if len(cur) > 0 {
				entries = append(entries, cur)
				cur = nil
			}
		case strings.HasSuffix(t, "."):
			cur = append(cur, strings.TrimSuffix(t, "."))
			entries = append(entries, cur)
			cur = nil
		default:
			cur = append(cur, t)
		}
	}
	if len(cur) > 0 {
		entries = append(entries, cur)
	}
	return entries
}

// parseEntry parses one data-description entry. skip is true for entries that
// occupy no storage (level 66 RENAMES, level 88 condition names).
func parseEntry(toks []string) (n *Node, skip bool, err error) {
	if len(toks) == 0 {
		// Unreachable: splitEntries only emits non-empty entries. Kept so a
		// future caller cannot index toks[0] on an empty slice.
		return nil, true, nil
	}
	level, err := strconv.Atoi(toks[0])
	if err != nil {
		// COPY and EXEC SQL INCLUDE pull in text this parser never sees. Skipping
		// them would leave the included fields out of the layout and shift every
		// following offset, so they are refused rather than ignored.
		switch strings.ToUpper(toks[0]) {
		case "COPY":
			return nil, false, fmt.Errorf(
				"copybook: nested COPY statement %v is not resolved: gomainframe parses one copybook text and cannot read the copy library. "+
					"Expand the COPY first (the compiler listing or your library manager will do it) and parse the expanded text", toks)
		case "EXEC":
			if len(toks) > 1 && strings.ToUpper(toks[1]) == "SQL" {
				return nil, false, fmt.Errorf(
					"copybook: EXEC SQL INCLUDE %v is not resolved: gomainframe parses one copybook text and cannot read the DB2 DCLGEN library. "+
						"Expand the INCLUDE first and parse the expanded text", toks)
			}
		}
		return nil, false, fmt.Errorf("copybook: expected level number, got %q", toks[0])
	}
	if !validLevel(level) {
		return nil, false, fmt.Errorf("copybook: %d is not a COBOL level number (01-49, 66, 77 or 88) in %v", level, toks)
	}
	if level == 66 || level == 88 {
		return nil, true, nil
	}

	n = &Node{Level: level, Occurs: 1}
	i := 1
	if i < len(toks) && !clauseKeyword[strings.ToUpper(toks[i])] {
		n.Name = toks[i]
		i++
	} else {
		n.Name = "FILLER"
	}

	for i < len(toks) {
		kw := strings.ToUpper(toks[i])
		switch kw {
		case "PIC", "PICTURE":
			if i+1 >= len(toks) {
				return nil, false, fmt.Errorf("copybook: PICTURE without value in %v", toks)
			}
			p, perr := parsePicture(toks[i+1])
			if perr != nil {
				return nil, false, perr
			}
			n.Pic = p
			i += 2
		case "REDEFINES":
			if i+1 < len(toks) {
				n.Redefines = toks[i+1]
			}
			i += 2
		case "OCCURS":
			var oerr error
			if i, oerr = parseOccurs(n, toks, i+1); oerr != nil {
				return nil, false, oerr
			}
		case "USAGE":
			i++
			if i < len(toks) && strings.ToUpper(toks[i]) == "IS" {
				i++
			}
			// The usage word itself is resolved by usageFromTokens.
		case "SIGN":
			i = parseSign(n, toks, i+1)
		case "SYNCHRONIZED", "SYNC":
			n.Sync = true
			i++
			// optional LEFT | RIGHT qualifier (does not change where the
			// aligned item's bytes sit for our decode purposes)
			if i < len(toks) {
				if u := strings.ToUpper(toks[i]); u == "LEFT" || u == "RIGHT" {
					i++
				}
			}
		case "VALUE":
			i = len(toks) // literals may span tokens; nothing storage-relevant.
		default:
			// A leftover token that opens with '(' is a repeat count that got
			// separated from its PICTURE symbol, i.e. "PIC X (05)". A COBOL
			// PICTURE character-string may not contain spaces, so the compiler
			// rejects this. Skipping the token instead sized the item from the
			// bare symbol — "PIC X (05)" became one byte, not five — and every
			// following field in the record silently shifted. Nothing else in a
			// data-description entry begins with '(', so this cannot fire on a
			// clause we simply do not model.
			if strings.HasPrefix(toks[i], "(") {
				return nil, false, fmt.Errorf(
					"copybook: unexpected %q in %v: a PICTURE character-string may not contain spaces (write %q, not %q)",
					toks[i], toks, "PIC X(5)", "PIC X (5)")
			}
			i++
		}
	}

	n.Usage = usageFromTokens(toks)
	for _, t := range toks {
		u := strings.ToUpper(t)
		switch {
		case u == "SIGN":
			// A SIGN clause makes the item signed even when the PICTURE omits S.
			// Real copybooks write "PIC 99V99 SIGN IS LEADING SEPARATE", and the
			// separate sign still occupies a byte, so missing this shifts the
			// whole record.
			if n.Pic != nil && n.Pic.Category == CatNumeric {
				n.Pic.Signed = true
			}
		case u == "COMP-9" || u == "COMPUTATIONAL-9":
			n.BinaryLittleEndian = true
		case u == "COMP-3U":
			n.PackedUnsigned = true
		case u == "COMP-5" || u == "COMPUTATIONAL-5":
			n.NativeBinary = true
		case strings.HasPrefix(u, "DECFLOAT"):
			// USAGE DECFLOAT | DECFLOAT(16) | DECFLOAT(34)
			n.DecFloatBytes = 8
			if strings.Contains(u, "34") || strings.Contains(u, "128") {
				n.DecFloatBytes = 16
			}
		}
	}
	return n, false, nil
}

// parseOccurs handles: OCCURS n [TO m] [TIMES] [DEPENDING [ON] f].
func parseOccurs(n *Node, toks []string, i int) (int, error) {
	maxCount := 0
	count := func() (bool, error) {
		if i >= len(toks) || !looksNumeric(toks[i]) {
			return false, nil
		}
		v, err := strconv.Atoi(toks[i])
		if err != nil || v < 0 || v > MaxOccurs {
			return false, fmt.Errorf("copybook: OCCURS count %s for %q is not between 0 and %d", toks[i], n.Name, MaxOccurs)
		}
		maxCount = v
		i++
		return true, nil
	}
	if _, err := count(); err != nil {
		return i, err
	}
	if i < len(toks) && strings.ToUpper(toks[i]) == "TO" {
		i++
		if _, err := count(); err != nil {
			return i, err
		}
	}
	if i < len(toks) && strings.ToUpper(toks[i]) == "TIMES" {
		i++
	}
	if i < len(toks) && strings.ToUpper(toks[i]) == "DEPENDING" {
		i++
		if i < len(toks) && strings.ToUpper(toks[i]) == "ON" {
			i++
		}
		if i < len(toks) {
			n.DependingOn = toks[i]
			i++
		}
	}
	if maxCount > 0 {
		n.Occurs = maxCount
	}
	return i, nil
}

// looksNumeric reports whether a token is meant as a number: an optional sign
// and digits. One that does not parse is then an error, not a token to skip.
func looksNumeric(tok string) bool {
	tok = strings.TrimPrefix(strings.TrimPrefix(tok, "-"), "+")
	if tok == "" {
		return false
	}
	for _, c := range tok {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// parseSign handles: SIGN [IS] {LEADING|TRAILING} [SEPARATE [CHARACTER]].
func parseSign(n *Node, toks []string, i int) int {
	if i < len(toks) && strings.ToUpper(toks[i]) == "IS" {
		i++
	}
	for i < len(toks) {
		switch strings.ToUpper(toks[i]) {
		case "LEADING":
			n.SignLeading = true
			i++
		case "TRAILING":
			n.SignLeading = false
			i++
		case "SEPARATE":
			n.SignSeparate = true
			i++
		case "CHARACTER":
			i++
		default:
			return i
		}
	}
	return i
}

func usageFromTokens(toks []string) Usage {
	for _, t := range toks {
		u := strings.ToUpper(t)
		if strings.HasPrefix(u, "DECFLOAT") {
			return DecFloat
		}
		switch u {
		case "COMP-3", "COMPUTATIONAL-3", "PACKED-DECIMAL", "COMP-3U":
			return Packed
		case "COMP", "COMP-0", "COMP-4", "COMP-5", "COMPUTATIONAL",
			"COMPUTATIONAL-0", "COMPUTATIONAL-4", "COMPUTATIONAL-5", "BINARY",
			"COMP-9", "COMPUTATIONAL-9":
			return Binary
		case "COMP-1", "COMPUTATIONAL-1":
			return Comp1
		case "COMP-2", "COMPUTATIONAL-2":
			return Comp2
		}
	}
	return Display
}
