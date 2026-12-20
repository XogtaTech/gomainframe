package canon

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/decode"
	"github.com/xogtatech/gomainframe/encode"
	"github.com/xogtatech/gomainframe/encoding"
	"github.com/xogtatech/gomainframe/lenfield"
	"github.com/xogtatech/gomainframe/reader"
	"github.com/xogtatech/gomainframe/writer"
)

// EncodeOptions configures writing records: the inverse of decoding.
//
// The embedded Options are the decode options, used with the same meaning in
// the other direction, so one configuration reads a file and writes it back:
// CodePage, RecordFormat, RecordLength and the RDW/BDW framing knobs,
// CopybookFormat, RecordName and RecordSelector, FieldCodePages, FloatIBM,
// ODOUseMaxSize, SchemaKeepOriginal, DropGroupFillers/DropValueFillers (they
// decide the names fields go by), SegmentField with RedefineSegmentIdMap,
// NestChildren, and RecordLengthField/RecordLengthMap. Options that only shape
// decoded output (TrimRight, NullDetection, Debug, GenerateRecordId, ...) have
// no effect on what is written; the columns they add are ignored on input.
//
// Every field below has a zero value that is the strict choice: nothing is
// truncated, rounded, substituted or invented unless an option says so.
type EncodeOptions struct {
	Options

	// TextOverflow is what happens to text longer than its PIC X field:
	// "" or "error" (the default) refuses the record, "truncate" keeps the
	// leftmost bytes that fit.
	TextOverflow string

	// Unmappable is what happens to a character the code page has no byte
	// for: "" or "error" (the default) refuses the record, "substitute" writes
	// the page's SUB character (0x3F in EBCDIC) in its place.
	Unmappable string

	// Rounding governs decimal places a numeric field has no room for. The
	// zero value, encode.RoundError, refuses them.
	Rounding encode.Rounding

	// OnMissing is what a field with no value (absent, nil, or an empty
	// string for a numeric field) gets: "" or "error" (the default) refuses
	// the record; "default" writes zero for a number and spaces for text;
	// "spaces" fills the field with the page's space; "low-values" with 0x00.
	// FILLER is never an error: it gets Filler.
	OnMissing string

	// Filler is what FILLER items, SYNCHRONIZED slack and the unwritten tail
	// of a short record are filled with: "" or "spaces" (the page's space,
	// 0x40 in EBCDIC) or "low-values" (0x00). A FILLER that has a value in
	// the input (decoding keeps FILLER as FILLER_1, ...) is written as text.
	Filler string

	// ZonedSigns and PackedSigns pick the sign nibbles written. Their zero
	// values are IBM's preferred signs: C positive, D negative, F unsigned.
	ZonedSigns  encode.ZonedSigns
	PackedSigns encode.PackedSigns

	// TruncBin lets a COMP, COMP-4 or BINARY field hold any value its storage
	// holds, as under the TRUNC(BIN) compiler option. By default those fields
	// follow TRUNC(STD): a value with more digits than the PICTURE is an error,
	// never a silent wrap. COMP-5 always has the full storage range.
	TruncBin bool

	// RedefineChoice names the member of a REDEFINES group to write, keyed by
	// the upper-case name of any member of the group. Without an entry, the
	// member is chosen by RedefineSegmentIdMap when the row carries the
	// segment field, otherwise it is the longest member that has a value in
	// the row (the first declared on a tie). Only the chosen member is
	// written; bytes of the group it does not cover get Filler.
	RedefineChoice map[string]string

	// RejectUnknown makes a key in the input that names no field an error,
	// instead of being ignored. The generated columns decoding adds
	// (record_id, seg_id0, *_debug, ...) are always ignored.
	RejectUnknown bool

	// BlockSize bounds a VB block, BDW included (0 = 32,760).
	BlockSize int
}

// DefaultEncode returns the encode options matching Default: cp037,
// fixed-length records, and every policy strict.
func DefaultEncode() EncodeOptions {
	return EncodeOptions{Options: Default()}
}

// EncodeError reports a record that could not be written, naming the record
// (1-based, counted by the Encoder) and the field.
type EncodeError struct {
	Record int64  // 1-based record number; 0 when not known (Codec.Encode)
	Field  string // the copybook name, with subscripts for OCCURS elements
	Err    error
}

func (e *EncodeError) Error() string {
	var b strings.Builder
	b.WriteString("canon: ")
	if e.Record > 0 {
		fmt.Fprintf(&b, "record %d", e.Record)
		if e.Field != "" {
			b.WriteString(", ")
		}
	}
	if e.Field != "" {
		fmt.Fprintf(&b, "field %s", e.Field)
	}
	b.WriteString(": ")
	b.WriteString(e.Err.Error())
	return b.String()
}

func (e *EncodeError) Unwrap() error { return e.Err }

// ErrMissing is wrapped by the error for a field with no value under the
// default OnMissing policy.
var ErrMissing = errors.New("no value (set OnMissing to fill missing fields)")

// ErrUnsupported is wrapped by the error for a field whose format is decoded
// but not written: report-edited PICTUREs.
var ErrUnsupported = errors.New("not supported for writing")

// Codec is a prepared copybook that encodes rows to record bytes and decodes
// record bytes to rows with the same options. It does no framing; Encoder adds
// that. A Codec is not safe for concurrent use.
type Codec struct {
	opt      EncodeOptions
	prepared []*layoutCtx
	byName   map[string]*layoutCtx
	fillers  map[*copybook.Node]bool

	enc     *encoding.Encoder
	mixed   *encoding.MixedEncoder
	fieldEn map[string]*encoding.Encoder
	dec     *encoding.Decoder
	cs      decode.Charset
	fill    byte

	recLen   int // fixed record length (the longest layout, or RecordLength)
	lenField *lenFieldInfo
}

type lenFieldInfo struct {
	prefix   int
	resolve  func([]byte) (int, error)
	node     *copybook.Node
	computed bool // the field holds the length itself (no map)
}

// NewCodec prepares copybookText for encoding with opt.
func NewCodec(copybookText string, opt EncodeOptions) (*Codec, error) {
	cbFormat, err := parseCopybookFormat(opt.CopybookFormat)
	if err != nil {
		return nil, err
	}
	roots, err := copybook.ParseAllWithFormat(copybookText, cbFormat)
	if err != nil {
		return nil, err
	}
	return newCodec(roots, opt, true)
}

// NewCodecFromRoot prepares an already-parsed and laid-out record — a DB2
// LOAD card from db2.Parse, say — for encoding with opt.
func NewCodecFromRoot(root *copybook.Node, opt EncodeOptions) (*Codec, error) {
	return newCodec([]*copybook.Node{root}, opt, false)
}

func newCodec(roots []*copybook.Node, opt EncodeOptions, layout bool) (*Codec, error) {
	if len(roots) == 0 {
		return nil, fmt.Errorf("canon: copybook declares no record")
	}
	switch strings.ToLower(opt.TextOverflow) {
	case "", "error", "truncate":
	default:
		return nil, fmt.Errorf("canon: unknown TextOverflow %q (want error or truncate)", opt.TextOverflow)
	}
	switch strings.ToLower(opt.Unmappable) {
	case "", "error", "substitute":
	default:
		return nil, fmt.Errorf("canon: unknown Unmappable %q (want error or substitute)", opt.Unmappable)
	}
	switch strings.ToLower(opt.OnMissing) {
	case "", "error", "default", "spaces", "low-values":
	default:
		return nil, fmt.Errorf("canon: unknown OnMissing %q (want error, default, spaces or low-values)", opt.OnMissing)
	}
	c := &Codec{opt: opt, byName: map[string]*layoutCtx{}, fillers: map[*copybook.Node]bool{}}

	if opt.RecordSelector == nil && len(roots) > 1 && opt.RecordName != "" {
		rt, err := copybook.Select(roots, opt.RecordName)
		if err != nil {
			return nil, err
		}
		roots = []*copybook.Node{rt}
	}
	for _, rt := range roots {
		markFillers(rt, false, c.fillers)
		var ctx *layoutCtx
		if layout {
			var err error
			if ctx, err = newLayoutCtx(rt, opt.Options); err != nil {
				return nil, err
			}
		} else {
			copybook.ResolveFillers(rt, opt.DropGroupFillers, opt.DropValueFillers)
			ctx = &layoutCtx{root: rt, odo: copybook.HasODO(rt) && !opt.ODOUseMaxSize, targets: redefineTargets(rt)}
		}
		c.byName[normalizeName(rt.Name)] = ctx
		c.prepared = append(c.prepared, ctx)
		if n := rt.RecordLength(); n > c.recLen {
			c.recLen = n
		}
	}
	if opt.RecordLength > 0 {
		c.recLen = opt.RecordLength
	}

	if encoding.IsDBCS(opt.CodePage) {
		m, err := encoding.NewMixedEncoder(opt.CodePage)
		if err != nil {
			return nil, err
		}
		c.mixed, c.enc = m, m.SBCS()
		d, md, err := encoding.BuildDecoders(opt.CodePage, trimPolicy(opt.TrimRight))
		if err != nil {
			return nil, err
		}
		c.dec = d
		if c.opt.DBCS == nil {
			c.opt.DBCS = md
		}
	} else {
		e, err := encoding.NewEncoder(opt.CodePage)
		if err != nil {
			return nil, err
		}
		c.enc = e
		d, err := encoding.NewDecoder(opt.CodePage, opt.TrimRight)
		if err != nil {
			return nil, err
		}
		c.dec = d
	}
	c.cs = zonedCharset(c.dec)
	if len(opt.FieldCodePages) > 0 {
		c.fieldEn = map[string]*encoding.Encoder{}
		c.opt.fieldDecoders = map[string]*encoding.Decoder{}
		for field, cp := range opt.FieldCodePages {
			e, err := encoding.NewEncoder(cp)
			if err != nil {
				return nil, err
			}
			c.fieldEn[field] = e
			d, err := encoding.NewDecoder(cp, opt.TrimRight)
			if err != nil {
				return nil, err
			}
			c.opt.fieldDecoders[field] = d
		}
	}
	switch strings.ToLower(opt.Filler) {
	case "", "spaces", "space":
		c.fill = c.enc.Space()
	case "low-values", "low-value", "lowvalues":
		c.fill = 0x00
	default:
		return nil, fmt.Errorf("canon: unknown Filler %q (want spaces or low-values)", opt.Filler)
	}
	if opt.RecordLengthField != "" {
		prefix, resolve, err := lenfield.Build(c.prepared[0].root, opt.RecordLengthField, opt.RecordLengthMap, c.dec)
		if err != nil {
			return nil, err
		}
		c.lenField = &lenFieldInfo{prefix: prefix, resolve: resolve,
			node: findChild(c.prepared[0].root, opt.RecordLengthField), computed: opt.RecordLengthMap == nil}
	}
	return c, nil
}

func trimPolicy(trimRight bool) encoding.TrimPolicy {
	if trimRight {
		return encoding.TrimRight
	}
	return encoding.TrimNone
}

func findChild(root *copybook.Node, name string) *copybook.Node {
	for _, c := range root.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

// markFillers records every FILLER item, and everything under a FILLER group,
// before ResolveFillers renames them FILLER_1, FILLER_2, ...
func markFillers(n *copybook.Node, under bool, set map[*copybook.Node]bool) {
	for _, c := range n.Children {
		f := under || strings.EqualFold(c.Name, "FILLER")
		if f {
			set[c] = true
		}
		markFillers(c, f, set)
	}
}

// Root returns the layout used when the copybook declares one record, or the
// first layout otherwise. The tree is laid out and its FILLERs named as the
// decoder names them.
func (c *Codec) Root() *copybook.Node { return c.prepared[0].root }

// Roots returns every prepared layout in copybook order.
func (c *Codec) Roots() []*copybook.Node {
	out := make([]*copybook.Node, len(c.prepared))
	for i, p := range c.prepared {
		out[i] = p.root
	}
	return out
}

// RecordLength is the fixed record length: Options.RecordLength when set,
// otherwise the longest layout.
func (c *Codec) RecordLength() int { return c.recLen }

// FillByte returns the byte FILLER and padding are written with.
func (c *Codec) FillByte() byte { return c.fill }

// Encode encodes one row to record bytes, choosing the layout as described on
// EncodeAs with an empty name.
func (c *Codec) Encode(row map[string]any) ([]byte, error) {
	return c.EncodeAs("", row)
}

// EncodeAs encodes one row with the named 01-level layout. With an empty
// name the layout is the only one, Options.RecordName, or the one the row's
// RecordSelector field value maps to.
func (c *Codec) EncodeAs(layout string, row map[string]any) ([]byte, error) {
	ctx, err := c.pick(layout, row)
	if err != nil {
		return nil, err
	}
	return c.encodeWith(ctx, row)
}

func (c *Codec) pick(layout string, row map[string]any) (*layoutCtx, error) {
	if layout != "" {
		ctx, ok := c.byName[normalizeName(layout)]
		if !ok {
			return nil, fmt.Errorf("canon: the copybook declares no layout %q", layout)
		}
		return ctx, nil
	}
	if len(c.prepared) == 1 {
		return c.prepared[0], nil
	}
	if c.opt.RecordName != "" {
		return c.pick(c.opt.RecordName, row)
	}
	if s := c.opt.RecordSelector; s != nil && s.Field != "" {
		v, ok := lookupDeep(row, s.Field)
		if ok && v != nil {
			key := strings.TrimRight(scalarString(v), " \x00")
			name, hit := s.Map[key]
			if !hit {
				if iv, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64); err == nil {
					name, hit = s.Map[strconv.FormatInt(iv, 10)]
				}
			}
			if !hit {
				name, hit = s.Default, s.Default != ""
			}
			if hit {
				return c.pick(name, row)
			}
			return nil, fmt.Errorf("canon: no record_selector entry for discriminator %q", key)
		}
	}
	return nil, fmt.Errorf("canon: this copybook declares %d record layouts (%s); name one with RecordName, EncodeAs, or a RecordSelector field the row carries",
		len(c.prepared), strings.Join(copybook.RecordNames(c.Roots()), ", "))
}

// lookupDeep finds a field value by copybook name anywhere in a row, the
// shallowest first.
func lookupDeep(row map[string]any, name string) (any, bool) {
	key := sanitize(name)
	queue := []map[string]any{row}
	for len(queue) > 0 {
		m := queue[0]
		queue = queue[1:]
		if v, ok := getKey(m, key); ok {
			return v, true
		}
		for _, v := range m {
			if sub, ok := v.(map[string]any); ok {
				queue = append(queue, sub)
			}
		}
	}
	return nil, false
}

// encState is the per-record state of one encode.
type encState struct {
	c        *Codec
	buf      []byte
	end      int              // highest byte written (dynamic layouts)
	counters map[string]int64 // ODO counter values implied by array lengths
	segID    string
	hasSeg   bool
}

func (c *Codec) encodeWith(ctx *layoutCtx, row map[string]any) ([]byte, error) {
	root := ctx.root
	if row == nil {
		row = map[string]any{}
	}
	// SchemaKeepOriginal wraps the fields in a map under the record's name.
	if inner, ok := row[sanitize(root.Name)].(map[string]any); ok && findChild(root, root.Name) == nil {
		row = inner
	}
	if c.lenField != nil && c.lenField.computed {
		if v, ok := getKey(row, sanitize(c.lenField.node.Name)); !ok || isMissing(v, c.lenField.node) {
			row = withKey(row, sanitize(c.lenField.node.Name), root.RecordLength())
		}
	}
	st := &encState{c: c, counters: map[string]int64{}}
	if c.opt.SegmentField != "" {
		if v, ok := lookupDeep(row, c.opt.SegmentField); ok && v != nil {
			st.segID, st.hasSeg = strings.TrimRight(scalarString(v), " \x00"), true
		}
	}
	if err := st.collectCounters(root, row); err != nil {
		return nil, err
	}
	st.buf = bytes.Repeat([]byte{c.fill}, root.Span)
	var err error
	if ctx.odo {
		var n int
		n, err = st.groupDyn(root, row, 0, "", true)
		st.end = n
	} else {
		err = st.group(root, row, 0, "")
		st.end = root.Span
	}
	if err != nil {
		return nil, err
	}
	if c.opt.RejectUnknown {
		if err := checkUnknown(root, row, c.fillers); err != nil {
			return nil, err
		}
	}
	rec := st.buf[:st.end]
	if c.lenField != nil {
		if len(rec) < c.lenField.prefix {
			return nil, &EncodeError{Field: c.lenField.node.Name, Err: fmt.Errorf("record shorter than its length field")}
		}
		total, err := c.lenField.resolve(rec[:c.lenField.prefix])
		if err != nil {
			return nil, &EncodeError{Field: c.lenField.node.Name, Err: err}
		}
		switch {
		case total < len(rec):
			for i := total; i < len(rec); i++ {
				if rec[i] != c.fill {
					return nil, &EncodeError{Field: c.lenField.node.Name,
						Err: fmt.Errorf("gives a record length of %d, but the record holds data at byte %d", total, i)}
				}
			}
			if total < c.lenField.prefix {
				return nil, &EncodeError{Field: c.lenField.node.Name, Err: fmt.Errorf("record length %d is shorter than the length field itself", total)}
			}
			rec = rec[:total]
		case total > len(rec):
			if total > 1<<24 {
				return nil, &EncodeError{Field: c.lenField.node.Name, Err: fmt.Errorf("record length %d is implausible", total)}
			}
			rec = append(rec, bytes.Repeat([]byte{c.fill}, total-len(rec))...)
		}
	}
	return rec, nil
}

func withKey(row map[string]any, key string, v any) map[string]any {
	out := make(map[string]any, len(row)+1)
	for k, x := range row {
		out[k] = x
	}
	out[key] = v
	return out
}

// ---- value lookup -----------------------------------------------------------

// normKey folds a column name the way field names are matched: case-blind,
// with '-' and '_' the same character.
func normKey(k string) string { return strings.ToLower(strings.ReplaceAll(k, "-", "_")) }

// getKey looks a sanitized field name up in m, exactly first and then
// case-blind with '-' and '_' equivalent.
func getKey(m map[string]any, key string) (any, bool) {
	if v, ok := m[key]; ok {
		return v, true
	}
	for k, v := range m {
		if normKey(k) == key {
			return v, true
		}
	}
	return nil, false
}

// isMissing reports whether v counts as no value for field n.
func isMissing(v any, n *copybook.Node) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
		// Empty text is a value (spaces) for PIC X; for a number it is a
		// CSV cell with nothing in it.
		return n.Pic == nil || n.Pic.Category != copybook.CatAlnum
	}
	return false
}

// generatedKey reports whether a key is one of the columns decoding adds.
func generatedKey(k string) bool {
	switch k {
	case "record_id", "record_bytes", "seg_id0", "seg_id1", "_corrupt_fields", "children":
		return true
	}
	return strings.HasSuffix(k, "_debug") || strings.HasSuffix(k, "_raw")
}

func checkUnknown(n *copybook.Node, v any, fillers map[*copybook.Node]bool) error {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	known := map[string]*copybook.Node{}
	for _, c := range n.Children {
		known[sanitize(c.Name)] = c
	}
	for k, x := range m {
		c, ok := known[normKey(k)]
		if !ok {
			if generatedKey(normKey(k)) {
				continue
			}
			return &EncodeError{Field: k, Err: fmt.Errorf("names no field of %s", n.Name)}
		}
		if c.IsGroup() {
			if list, ok := toList(x); ok {
				for _, e := range list {
					if err := checkUnknown(c, e, fillers); err != nil {
						return err
					}
				}
			} else if err := checkUnknown(c, x, fillers); err != nil {
				return err
			}
		}
	}
	return nil
}

// toList returns v as a slice of elements, accepting []any and any other
// slice or array type.
func toList(v any) ([]any, bool) {
	switch t := v.(type) {
	case []any:
		return t, true
	case nil, string, []byte:
		return nil, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

// asMap returns v as a map of fields. A JSON object held as a string — how a
// CSV cell carries a group — is decoded.
func asMap(v any) (map[string]any, bool) {
	switch t := v.(type) {
	case map[string]any:
		return t, true
	case string:
		s := strings.TrimSpace(t)
		if strings.HasPrefix(s, "{") {
			var m map[string]any
			d := json.NewDecoder(strings.NewReader(s))
			d.UseNumber()
			if d.Decode(&m) == nil {
				return m, true
			}
		}
	}
	return nil, false
}

// asList is toList plus a JSON array held as a string (a CSV cell).
func asList(v any) ([]any, bool) {
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "[") {
			var l []any
			d := json.NewDecoder(strings.NewReader(s))
			d.UseNumber()
			if d.Decode(&l) == nil {
				return l, true
			}
		}
		return nil, false
	}
	return toList(v)
}

// ---- ODO counters -----------------------------------------------------------

// collectCounters records, for every OCCURS DEPENDING ON table reachable from
// n without entering another table, the number of elements the row gives it.
// Tables inside a table are handled per element, as the element is encoded.
func (st *encState) collectCounters(n *copybook.Node, v any) error {
	m, ok := asMap(v)
	if !ok {
		return nil
	}
	seen := map[string]int64{}
	for _, c := range n.Children {
		x, ok := getKey(m, sanitize(c.Name))
		if !ok {
			continue
		}
		if c.DependingOn != "" {
			l, ok := asList(x)
			if !ok {
				if x == nil {
					continue
				}
				return &EncodeError{Field: c.Name, Err: fmt.Errorf("OCCURS DEPENDING ON %s needs a list, got %T", c.DependingOn, x)}
			}
			if max := copybook.ODOBound(c); len(l) > max {
				return &EncodeError{Field: c.Name, Err: fmt.Errorf("%d elements exceed the OCCURS maximum %d: %w", len(l), max, encode.ErrOverflow)}
			}
			key := strings.ToUpper(c.DependingOn)
			if prev, dup := seen[key]; dup && prev != int64(len(l)) {
				return &EncodeError{Field: c.Name, Err: fmt.Errorf("tables depending on %s have %d and %d elements", c.DependingOn, prev, len(l))}
			}
			seen[key] = int64(len(l))
			st.counters[key] = int64(len(l))
			continue
		}
		if c.Occurs > 1 {
			continue
		}
		if c.IsGroup() {
			if err := st.collectCounters(c, x); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- static layouts ---------------------------------------------------------

func subscript(path string, k int) string { return fmt.Sprintf("%s(%d)", path, k+1) }

func fieldPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "." + name
}

// group writes the children of n, whose occurrence starts at base, from v.
func (st *encState) group(n *copybook.Node, v any, base int, path string) error {
	m, _ := asMap(v)
	for _, c := range st.chooseChildren(n, m) {
		var x any
		has := false
		if m != nil {
			x, has = getKey(m, sanitize(c.Name))
		}
		if err := st.node(c, x, has, base+c.Offset, fieldPath(path, c.Name)); err != nil {
			return err
		}
	}
	return nil
}

// node writes n (all its occurrences) at off.
func (st *encState) node(n *copybook.Node, v any, has bool, off int, path string) error {
	if n.Occurs > 1 || n.DependingOn != "" {
		var list []any
		if has && v != nil {
			l, ok := asList(v)
			if !ok {
				return &EncodeError{Field: path, Err: fmt.Errorf("OCCURS %d needs a list, got %T", n.Occurs, v)}
			}
			list = l
		}
		occ := n.Occurs
		if occ < 1 {
			occ = 1
		}
		if len(list) > occ {
			return &EncodeError{Field: path, Err: fmt.Errorf("%d elements exceed OCCURS %d: %w", len(list), occ, encode.ErrOverflow)}
		}
		for k := 0; k < occ; k++ {
			var x any
			present := k < len(list)
			if present {
				x = list[k]
			}
			if err := st.element(n, x, present, off+k*n.ElemLen, subscript(path, k)); err != nil {
				return err
			}
		}
		return nil
	}
	return st.element(n, v, has, off, path)
}

func (st *encState) element(n *copybook.Node, v any, has bool, off int, path string) error {
	if n.IsGroup() {
		if !has || v == nil {
			return st.groupMissing(n, off, path)
		}
		if _, ok := asMap(v); !ok {
			return &EncodeError{Field: path, Err: fmt.Errorf("group item needs a map of its fields, got %T", v)}
		}
		return st.group(n, v, off, path)
	}
	return st.scalarAt(n, v, has, off, path)
}

// groupMissing handles a group with no value: its fields are each missing.
func (st *encState) groupMissing(n *copybook.Node, off int, path string) error {
	return st.group(n, nil, off, path)
}

// scalarAt encodes an elementary item into the buffer at off.
func (st *encState) scalarAt(n *copybook.Node, v any, has bool, off int, path string) error {
	c := st.c
	if off < 0 || off+n.ElemLen > len(st.buf) {
		return &EncodeError{Field: path, Err: fmt.Errorf("offset %d+%d is outside the %d-byte record", off, n.ElemLen, len(st.buf))}
	}
	// An ODO counter takes the length of the table that depends on it.
	if want, ok := st.counters[strings.ToUpper(n.Name)]; ok {
		if !has || isMissing(v, n) {
			v, has = want, true
		} else if !c.opt.ODOUseMaxSize {
			got, err := c.toUnscaled(n, v)
			if err == nil && (!got.IsInt64() || got.Int64() != want) {
				return &EncodeError{Field: path, Err: fmt.Errorf("counter is %s but its table has %d elements", got, want)}
			}
		}
	}
	if n.HasNullInd && n.NullIndAt >= 0 && n.NullIndAt < len(st.buf) {
		if !has || v == nil {
			st.buf[n.NullIndAt] = n.NullIndVal
			return nil
		}
		st.buf[n.NullIndAt] = 0x00
	}
	if !has || isMissing(v, n) {
		if c.fillers[n] {
			return nil // already filled
		}
		b, err := c.missing(n)
		if err != nil {
			return &EncodeError{Field: path, Err: err}
		}
		copy(st.buf[off:], b)
		return nil
	}
	b, err := c.encodeScalar(n, v)
	if err != nil {
		return &EncodeError{Field: path, Err: err}
	}
	if len(b) != n.ElemLen {
		return &EncodeError{Field: path, Err: fmt.Errorf("encoded %d bytes for a %d-byte field", len(b), n.ElemLen)}
	}
	copy(st.buf[off:], b)
	return nil
}

// chooseChildren returns the children of n to write: every child, except
// that each REDEFINES group contributes only its chosen member.
func (st *encState) chooseChildren(n *copybook.Node, m map[string]any) []*copybook.Node {
	hasRedef := false
	for _, c := range n.Children {
		if c.Redefines != "" {
			hasRedef = true
			break
		}
	}
	if !hasRedef {
		return n.Children
	}
	// Group members by the item they ultimately redefine.
	baseOf := map[string]string{}
	groups := map[string][]*copybook.Node{}
	var order []string
	for _, c := range n.Children {
		key := strings.ToUpper(c.Name)
		if c.Redefines != "" {
			b := strings.ToUpper(c.Redefines)
			if bb, ok := baseOf[b]; ok {
				b = bb
			}
			key = b
		}
		baseOf[strings.ToUpper(c.Name)] = key
		if _, seen := groups[key]; !seen {
			order = append(order, key)
		}
		groups[key] = append(groups[key], c)
	}
	chosen := map[*copybook.Node]bool{}
	for _, key := range order {
		members := groups[key]
		if len(members) == 1 {
			chosen[members[0]] = true
			continue
		}
		chosen[st.chooseMember(members, m)] = true
	}
	out := make([]*copybook.Node, 0, len(n.Children))
	for _, c := range n.Children {
		if chosen[c] {
			out = append(out, c)
		}
	}
	return out
}

func (st *encState) chooseMember(members []*copybook.Node, m map[string]any) *copybook.Node {
	byName := func(name string) *copybook.Node {
		for _, c := range members {
			if strings.EqualFold(c.Name, name) || normKey(c.Name) == normKey(name) {
				return c
			}
		}
		return nil
	}
	for _, c := range members {
		if want, ok := st.c.opt.RedefineChoice[strings.ToUpper(c.Name)]; ok {
			if n := byName(want); n != nil {
				return n
			}
		}
	}
	if st.hasSeg && len(st.c.opt.RedefineSegmentIdMap) > 0 {
		for _, c := range members {
			if seg, ok := st.c.opt.RedefineSegmentIdMap[strings.ToUpper(c.Name)]; ok && seg == st.segID {
				return c
			}
		}
	}
	var best *copybook.Node
	for _, c := range members {
		if m == nil {
			break
		}
		if v, ok := getKey(m, sanitize(c.Name)); ok && v != nil && !c.Drop {
			if best == nil || c.Span > best.Span {
				best = c
			}
		}
	}
	if best == nil {
		best = members[0] // nothing supplied: the base, which is then missing
	}
	return best
}

// ---- dynamic (OCCURS DEPENDING ON) layouts ----------------------------------

// groupDyn writes the children of n starting at base and returns the bytes
// they occupy, placing each field where decodeRecordDyn / decodeElemDyn look
// for it. top selects the record-level cursor rule (a REDEFINES member that
// is longer than its base pushes the following fields along), which the
// decoder applies to the 01's children only.
func (st *encState) groupDyn(n *copybook.Node, v any, base int, path string, top bool) (int, error) {
	m, _ := asMap(v)
	chosen := map[*copybook.Node]bool{}
	for _, c := range st.chooseChildren(n, m) {
		chosen[c] = true
	}
	childStart := map[string]int{}
	off, maxEnd := 0, 0
	for _, c := range n.Children {
		cbase := base + off
		if c.Redefines != "" {
			if s, ok := childStart[strings.ToUpper(c.Redefines)]; ok {
				cbase = s
			}
		}
		childStart[strings.ToUpper(c.Name)] = cbase
		var consumed int
		if chosen[c] {
			var x any
			has := false
			if m != nil {
				x, has = getKey(m, sanitize(c.Name))
			}
			var err error
			consumed, err = st.nodeDyn(c, x, has, cbase, fieldPath(path, c.Name))
			if err != nil {
				return 0, err
			}
		} else {
			consumed = c.Span // an unwritten member still occupies its bytes
		}
		end := cbase - base + consumed
		if top {
			if c.Redefines == "" {
				off = end
			} else if end > off {
				off = end
			}
		} else if c.Redefines == "" {
			off += consumed
		}
		if end > maxEnd {
			maxEnd = end
		}
	}
	if maxEnd > off {
		off = maxEnd
	}
	return off, nil
}

func (st *encState) nodeDyn(n *copybook.Node, v any, has bool, base int, path string) (int, error) {
	occurs := 1
	isTable := n.Occurs > 1 || n.DependingOn != ""
	var list []any
	if isTable {
		if has && v != nil {
			l, ok := asList(v)
			if !ok {
				return 0, &EncodeError{Field: path, Err: fmt.Errorf("OCCURS needs a list, got %T", v)}
			}
			list = l
		}
		occurs = n.Occurs
		if n.DependingOn != "" {
			occurs = len(list)
			if cv, ok := st.counters[strings.ToUpper(n.DependingOn)]; ok {
				occurs = int(cv)
			}
			if max := copybook.ODOBound(n); occurs > max {
				return 0, &EncodeError{Field: path, Err: fmt.Errorf("%d elements exceed the OCCURS maximum %d: %w", occurs, max, encode.ErrOverflow)}
			}
		}
		if len(list) > occurs {
			return 0, &EncodeError{Field: path, Err: fmt.Errorf("%d elements exceed OCCURS %d: %w", len(list), occurs, encode.ErrOverflow)}
		}
	}
	total := 0
	for k := 0; k < occurs; k++ {
		x, present, p := v, has, path
		if isTable {
			present = k < len(list)
			x = nil
			if present {
				x = list[k]
			}
			p = subscript(path, k)
		}
		var used int
		if n.IsGroup() {
			if present && x != nil {
				if _, ok := asMap(x); !ok {
					return 0, &EncodeError{Field: p, Err: fmt.Errorf("group item needs a map of its fields, got %T", x)}
				}
			}
			if isTable {
				// A table element may hold its own ODO counters.
				if err := st.collectCounters(n, x); err != nil {
					return 0, err
				}
			}
			var err error
			if used, err = st.groupDyn(n, x, base+total, p, false); err != nil {
				return 0, err
			}
		} else {
			if base+total+n.ElemLen > len(st.buf) {
				st.buf = append(st.buf, bytes.Repeat([]byte{st.c.fill}, base+total+n.ElemLen-len(st.buf))...)
			}
			if err := st.scalarAt(n, x, present, base+total, p); err != nil {
				return 0, err
			}
			used = n.ElemLen
		}
		total += used
	}
	return total, nil
}

// ---- scalars ----------------------------------------------------------------

// missing returns the bytes for a field with no value under OnMissing.
func (c *Codec) missing(n *copybook.Node) ([]byte, error) {
	switch strings.ToLower(c.opt.OnMissing) {
	case "spaces":
		return bytes.Repeat([]byte{c.enc.Space()}, n.ElemLen), nil
	case "low-values":
		return make([]byte, n.ElemLen), nil
	case "default":
		if n.Pic != nil && (n.Pic.Category == copybook.CatAlnum || n.Pic.Category == copybook.CatEdited) {
			return bytes.Repeat([]byte{c.enc.Space()}, n.ElemLen), nil
		}
		if n.Pic != nil && n.Pic.Category == copybook.CatDBCS {
			return bytes.Repeat([]byte{0x40}, n.ElemLen), nil
		}
		if n.Usage == copybook.DecFloat {
			return encode.DecFloat("0", n.ElemLen)
		}
		if n.Pic == nil {
			return make([]byte, n.ElemLen), nil // floating-point zero, IEEE and HFP alike
		}
		return c.encodeScalar(n, int64(0))
	}
	return nil, ErrMissing
}

// encodeScalar encodes the value of one elementary item to exactly ElemLen
// bytes.
func (c *Codec) encodeScalar(n *copybook.Node, v any) ([]byte, error) {
	if n.Usage == copybook.DecFloat {
		if _, isStr := v.(string); !isStr {
			if _, _, err := toDecimal(v); err != nil {
				return nil, err
			}
		}
		return encode.DecFloat(scalarString(v), n.ElemLen)
	}
	if n.Pic == nil {
		f, err := toFloat(v)
		if err != nil {
			return nil, err
		}
		if c.opt.FloatIBM {
			return encode.FloatHFP(f, n.ElemLen)
		}
		return encode.FloatIEEE(f, n.ElemLen)
	}
	switch n.Pic.Category {
	case copybook.CatAlnum:
		return c.encodeText(n, v)
	case copybook.CatDBCS:
		return c.encodeDBCS(n, v)
	case copybook.CatEdited:
		return nil, fmt.Errorf("a report-edited PICTURE is %w; write the field as PIC X with the edited text", ErrUnsupported)
	}
	uv, err := c.toUnscaled(n, v)
	if err != nil {
		return nil, err
	}
	p := n.Pic
	if p.ExplicitPoint {
		return encode.ExplicitPoint(uv, p.Digits, p.Scale, p.Signed, c.cs)
	}
	switch n.Usage {
	case copybook.Display:
		if n.SignSeparate {
			return encode.ZonedSeparate(uv, p.Digits, n.SignLeading, c.cs)
		}
		return encode.Zoned(uv, p.Digits, p.Signed, n.SignLeading, c.cs, c.opt.ZonedSigns)
	case copybook.Packed:
		if n.PackedUnsigned {
			return encode.PackedUnsigned(uv, p.Digits)
		}
		return encode.Packed(uv, p.Digits, p.Signed, c.opt.PackedSigns)
	case copybook.Binary:
		if !n.NativeBinary && !c.opt.TruncBin && !encode.FitsDigits(uv, p.Digits) {
			return nil, fmt.Errorf("%s has more than the %d digits of its PICTURE (TRUNC(STD); COMP-5 or TruncBin allow the full binary range): %w",
				uv, p.Digits, encode.ErrOverflow)
		}
		return encode.Binary(uv, n.ElemLen, p.Signed, !n.BinaryLittleEndian)
	}
	return nil, fmt.Errorf("numeric PICTURE with usage %d is %w", n.Usage, ErrUnsupported)
}

// toUnscaled converts a value to the integer a numeric field stores: the
// value times 10^Scale, divided by 10^ScaleUp for trailing-P scaling.
func (c *Codec) toUnscaled(n *copybook.Node, v any) (*big.Int, error) {
	d, scale, err := toDecimal(v)
	if err != nil {
		return nil, err
	}
	return encode.Rescale(d, scale, n.Pic.Scale-n.Pic.ScaleUp, c.opt.Rounding)
}

func (c *Codec) textEncoder(n *copybook.Node) *encoding.Encoder {
	if c.fieldEn != nil {
		if e, ok := c.fieldEn[sanitize(n.Name)]; ok {
			return e
		}
	}
	return c.enc
}

func (c *Codec) encodeText(n *copybook.Node, v any) ([]byte, error) {
	s, err := textOf(v)
	if err != nil {
		return nil, err
	}
	e := c.textEncoder(n)
	var b []byte
	switch {
	case c.mixed != nil && e == c.enc:
		b, err = c.mixed.Mixed(s)
	case strings.EqualFold(c.opt.Unmappable, "substitute"):
		b = e.Substitute(s)
	default:
		b, err = e.Bytes(s)
	}
	if err != nil {
		return nil, err
	}
	width := n.ElemLen
	if n.VarLen == 2 {
		width -= 2 // DB2 VARCHAR: 2-byte length, then the text
		// The 2-byte prefix cannot name more than 65535 bytes, however wide
		// the field; past that it would wrap and name the wrong length.
		width = min(width, math.MaxUint16)
	}
	if len(b) > width {
		if !strings.EqualFold(c.opt.TextOverflow, "truncate") || c.mixed != nil {
			return nil, fmt.Errorf("%d bytes of text do not fit PIC X(%d): %w", len(b), width, encode.ErrOverflow)
		}
		b = b[:width]
	}
	out := make([]byte, 0, n.ElemLen)
	if n.VarLen == 2 {
		out = binary.BigEndian.AppendUint16(out, uint16(len(b))) // #nosec G115 -- len(b) <= width <= math.MaxUint16, both enforced above
	}
	out = append(out, b...)
	for len(out) < n.ElemLen {
		out = append(out, e.Space())
	}
	return out, nil
}

func (c *Codec) encodeDBCS(n *copybook.Node, v any) ([]byte, error) {
	s, err := textOf(v)
	if err != nil {
		return nil, err
	}
	// A DB2 VARGRAPHIC is a 2-byte length counting double-byte characters,
	// then the characters; the prefix names at most 65535 of them.
	width, prefix := n.ElemLen, 0
	if n.VarLen == 2 {
		prefix = 2
		width = min(n.ElemLen-2, 2*math.MaxUint16)
	}
	var b []byte
	if c.mixed == nil {
		// Without a double-byte page the decoder emits the field as hex; take
		// that back.
		b, err = hex.DecodeString(strings.TrimSpace(s))
		if err != nil || (prefix == 0 && len(b) != n.ElemLen) || len(b)%2 != 0 || len(b) > width {
			if prefix == 0 {
				return nil, fmt.Errorf("PIC N/G without a double-byte code page takes %d bytes as hex", n.ElemLen)
			}
			return nil, fmt.Errorf("VARGRAPHIC without a double-byte code page takes an even number of bytes, at most %d, as hex", width)
		}
	} else {
		b, err = c.mixed.Double(s)
		if err != nil {
			return nil, err
		}
		if len(b) > width {
			return nil, fmt.Errorf("%d double-byte characters do not fit a field of %d: %w", len(b)/2, width/2, encode.ErrOverflow)
		}
	}
	out := make([]byte, 0, n.ElemLen)
	if prefix == 2 {
		out = binary.BigEndian.AppendUint16(out, uint16(len(b)/2)) // #nosec G115 -- len(b) <= width <= 2*math.MaxUint16, enforced above
	}
	out = append(out, b...)
	for len(out) < n.ElemLen {
		out = append(out, 0x40) // the double-byte space is 0x4040
	}
	return out, nil
}

// textOf renders a value written into a text field.
func textOf(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case []byte:
		return string(t), nil
	case bool:
		return "", fmt.Errorf("a boolean is not text")
	}
	if _, _, err := toDecimal(v); err == nil {
		return scalarString(v), nil
	}
	return "", fmt.Errorf("cannot write %T as text", v)
}

// scalarString renders a scalar the way it would be typed.
func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(t), 'f', -1, 32)
	case fmt.Stringer:
		return t.String()
	}
	return fmt.Sprint(v)
}

// toDecimal converts a value to an unscaled integer and its scale.
func toDecimal(v any) (*big.Int, int, error) {
	switch t := v.(type) {
	case int:
		return big.NewInt(int64(t)), 0, nil
	case int8:
		return big.NewInt(int64(t)), 0, nil
	case int16:
		return big.NewInt(int64(t)), 0, nil
	case int32:
		return big.NewInt(int64(t)), 0, nil
	case int64:
		return big.NewInt(t), 0, nil
	case uint:
		return new(big.Int).SetUint64(uint64(t)), 0, nil
	case uint8:
		return big.NewInt(int64(t)), 0, nil
	case uint16:
		return big.NewInt(int64(t)), 0, nil
	case uint32:
		return big.NewInt(int64(t)), 0, nil
	case uint64:
		return new(big.Int).SetUint64(t), 0, nil
	case float32:
		if math.IsNaN(float64(t)) || math.IsInf(float64(t), 0) {
			return nil, 0, fmt.Errorf("%v is not a number a decimal field holds: %w", t, encode.ErrNotRepresentable)
		}
		return encode.ParseDecimal(strconv.FormatFloat(float64(t), 'f', -1, 32))
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, 0, fmt.Errorf("%v is not a number a decimal field holds: %w", t, encode.ErrNotRepresentable)
		}
		return encode.ParseDecimal(strconv.FormatFloat(t, 'f', -1, 64))
	case string:
		return encode.ParseDecimal(t)
	case json.Number:
		return encode.ParseDecimal(string(t))
	case *big.Int:
		return new(big.Int).Set(t), 0, nil
	case big.Int:
		return new(big.Int).Set(&t), 0, nil
	case *big.Rat:
		return ratDecimal(t)
	case *big.Float:
		if t.IsInf() {
			return nil, 0, fmt.Errorf("infinity: %w", encode.ErrNotRepresentable)
		}
		return encode.ParseDecimal(t.Text('f', -1))
	case bool:
		return nil, 0, fmt.Errorf("a boolean is not a number")
	}
	return nil, 0, fmt.Errorf("cannot write %T as a number", v)
}

// ratDecimal converts a rational with a power-of-ten denominator (how Avro
// decimals arrive) to an unscaled integer and scale.
func ratDecimal(r *big.Rat) (*big.Int, int, error) {
	num, den := new(big.Int).Set(r.Num()), r.Denom()
	pow := big.NewInt(1)
	for s := 0; s <= 64; s++ {
		q, m := new(big.Int).QuoRem(new(big.Int).Mul(num, pow), den, new(big.Int))
		if m.Sign() == 0 {
			return q, s, nil
		}
		pow.Mul(pow, bigTen)
	}
	return nil, 0, fmt.Errorf("%s is not a terminating decimal: %w", r.String(), encode.ErrNotRepresentable)
}

var bigTen = big.NewInt(10)

func toFloat(v any) (float64, error) {
	switch t := v.(type) {
	case float64:
		return t, nil
	case float32:
		return float64(t), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(t), 64)
	case json.Number:
		return t.Float64()
	}
	d, s, err := toDecimal(v)
	if err != nil {
		return 0, err
	}
	f, _ := new(big.Rat).SetFrac(d, pow10Int(s)).Float64()
	return f, nil
}

func pow10Int(s int) *big.Int {
	if s < 0 {
		s = 0
	}
	return new(big.Int).Exp(bigTen, big.NewInt(int64(s)), nil)
}

// ---- decoding with the same options -----------------------------------------

// Decode decodes one framed record with the codec's options, choosing the
// layout as EncodeAs would for a decoded row: the only one, RecordName, or
// the RecordSelector. It is what the Encoder uses to read back what it wrote.
func (c *Codec) Decode(rec []byte) (map[string]any, error) {
	return c.DecodeAs("", rec)
}

// DecodeAs decodes one framed record with the named layout.
func (c *Codec) DecodeAs(layout string, rec []byte) (map[string]any, error) {
	ctx := c.prepared[0]
	switch {
	case layout != "":
		var ok bool
		if ctx, ok = c.byName[normalizeName(layout)]; !ok {
			return nil, fmt.Errorf("canon: the copybook declares no layout %q", layout)
		}
	case len(c.prepared) > 1 && c.opt.RecordName != "":
		return c.DecodeAs(c.opt.RecordName, rec)
	case len(c.prepared) > 1 && c.opt.RecordSelector != nil:
		sel, err := c.opt.RecordSelector.resolve(c.byName, c.prepared, c.dec)
		if err != nil {
			return nil, err
		}
		if ctx, err = sel(rec); err != nil {
			return nil, err
		}
	}
	opt := c.opt.Options
	segID := ""
	if opt.SegmentField != "" {
		segID = readSegID(ctx.root, rec, c.dec, opt.SegmentField)
	}
	if ctx.odo {
		return decodeRecordDyn(ctx.root, rec, c.dec, opt, segID, ctx.targets, map[string]bool{})
	}
	return DecodeOneRecord(ctx.root, rec, c.dec, opt)
}

// NewRecordReader frames r with the codec's record format and framing
// options, as NewDecoder does.
func (c *Codec) NewRecordReader(r io.Reader) (*reader.RecordReader, error) {
	cfg, err := c.readerConfig()
	if err != nil {
		return nil, err
	}
	return reader.NewWithConfig(r, cfg), nil
}

func (c *Codec) readerConfig() (reader.Config, error) {
	opt := c.opt.Options
	format, err := parseFormat(opt.RecordFormat)
	if err != nil {
		return reader.Config{}, err
	}
	cfg := reader.Config{
		Format:                format,
		RecordLength:          c.recLen,
		RDWBigEndian:          boolOr(opt.RDWBigEndian, true),
		BDWBigEndian:          boolOr(opt.BDWBigEndian, true),
		RDWAdjustment:         opt.RDWAdjustment,
		BDWAdjustment:         opt.BDWAdjustment,
		RDWPartOfRecordLength: boolOr(opt.RDWPartOfRecordLength, true),
		RecordStartOffset:     opt.RecordStartOffset,
		RecordEndOffset:       opt.RecordEndOffset,
		MinRecordLength:       opt.MinRecordLength,
		MaxRecordLength:       opt.MaxRecordLength,
		IgnoreSpannedFlag:     opt.IgnoreSpannedFlag,
	}
	if c.lenField != nil {
		cfg.LengthPrefixSize = c.lenField.prefix
		cfg.LengthResolver = c.lenField.resolve
	}
	return cfg, nil
}

// NewRecordWriter returns a framing writer for w with the codec's record
// format and framing options.
func (c *Codec) NewRecordWriter(w io.Writer) (*writer.Writer, error) {
	cfg, err := c.readerConfig()
	if err != nil {
		return nil, err
	}
	return writer.New(w, writer.Config{Config: cfg, BlockSize: c.opt.BlockSize, Pad: c.fill, Unframed: c.lenField != nil})
}

// ---- streaming writer -------------------------------------------------------

// Encoder writes rows as framed records to an io.Writer, one at a time in
// constant memory: the inverse of Decoder.
//
//	e, err := canon.NewEncoder(copybookText, file, canon.DefaultEncode())
//	for _, row := range rows {
//	    if err := e.Write(row); err != nil { return err }
//	}
//	return e.Close()
//
// Errors name the record (1-based) and the field.
type Encoder struct {
	c       *Codec
	w       *writer.Writer
	records int64
}

// NewEncoder prepares a streaming encode of rows to w against copybookText.
func NewEncoder(copybookText string, w io.Writer, opt EncodeOptions) (*Encoder, error) {
	c, err := NewCodec(copybookText, opt)
	if err != nil {
		return nil, err
	}
	return NewEncoderFor(c, w)
}

// NewEncoderFor is NewEncoder with a prepared Codec.
func NewEncoderFor(c *Codec, w io.Writer) (*Encoder, error) {
	rw, err := c.NewRecordWriter(w)
	if err != nil {
		return nil, err
	}
	return &Encoder{c: c, w: rw}, nil
}

// Codec returns the codec the encoder writes with.
func (e *Encoder) Codec() *Codec { return e.c }

// Records returns the number of records written, header and trailer
// records written with WriteRaw included.
func (e *Encoder) Records() int64 { return e.records }

// Write encodes and writes one row. With NestChildren, a row carrying a
// "children" list (as the decoder nests them) is written as the root record
// followed by each child.
func (e *Encoder) Write(row map[string]any) error {
	return e.WriteAs("", row)
}

// WriteAs is Write with a named 01-level layout.
func (e *Encoder) WriteAs(layout string, row map[string]any) error {
	_, err := e.write(layout, row, false)
	return err
}

// WriteChecked writes a row and returns the record as it decodes from the
// bytes written, so totals taken from it describe the file exactly — after
// any rounding, truncation or substitution the options allowed.
func (e *Encoder) WriteChecked(row map[string]any) (map[string]any, error) {
	return e.write("", row, true)
}

func (e *Encoder) write(layout string, row map[string]any, readBack bool) (map[string]any, error) {
	var children []any
	if e.c.opt.NestChildren {
		if ch, ok := row["children"]; ok {
			children, _ = toList(ch)
		}
	}
	rec, err := e.c.EncodeAs(layout, row)
	if err != nil {
		return nil, e.number(err)
	}
	var back map[string]any
	if readBack {
		if back, err = e.c.DecodeAs(layout, rec); err != nil {
			return nil, e.number(fmt.Errorf("reading back the encoded record: %w", err))
		}
	}
	if err := e.WriteRaw(rec); err != nil {
		return nil, err
	}
	for _, ch := range children {
		m, ok := ch.(map[string]any)
		if !ok {
			return nil, e.number(fmt.Errorf("a child record must be a map, got %T", ch))
		}
		if _, err := e.write(layout, m, false); err != nil {
			return nil, err
		}
	}
	return back, nil
}

func (e *Encoder) number(err error) error {
	var ee *EncodeError
	if errors.As(err, &ee) {
		cp := *ee
		cp.Record = e.records + 1
		return &cp
	}
	return &EncodeError{Record: e.records + 1, Err: err}
}

// WriteRaw writes an already-encoded record payload — a header or trailer
// from another layout, say — through the same framing.
func (e *Encoder) WriteRaw(payload []byte) error {
	if err := e.w.Write(payload); err != nil {
		return &EncodeError{Record: e.records + 1, Err: err}
	}
	e.records++
	return nil
}

// Close finishes the last block and flushes. It does not close the
// underlying writer.
func (e *Encoder) Close() error { return e.w.Close() }

// EncodeFile encodes every row and returns the framed file: the inverse of
// DecodeFile.
func EncodeFile(copybookText string, rows []map[string]any, opt EncodeOptions) ([]byte, error) {
	var buf bytes.Buffer
	e, err := NewEncoder(copybookText, &buf, opt)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if err := e.Write(r); err != nil {
			return nil, err
		}
	}
	if err := e.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
