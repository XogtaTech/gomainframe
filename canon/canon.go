// Package canon decodes mainframe records into plain Go values.
//
// It is the entry point for the library: give it a copybook and the bytes, and
// it hands back one map per record. Nothing here writes a file or assumes a
// destination, so the result goes equally well into Parquet, JSON, a database,
// a message queue or your own structs.
//
//	rows, err := canon.DecodeFile(copybookText, ebcdicData, canon.Default())
//
// Use NewDecoder instead when the input is larger than memory; DecodeFile is a
// wrapper over it.
//
// The reverse direction — rows in, EBCDIC records out — is NewEncoder and
// EncodeFile, configured with EncodeOptions, which embed these Options.
//
// # How values are represented
//
//	PIC X / A, PIC N / G, report-edited   string
//	numeric, scale 0, fits int64          int64
//	numeric, scale 0, wider than int64    string (exact digits)
//	numeric with a scale                  string, at the PICTURE's scale ("123.45")
//	COMP-1 / COMP-2                       float64
//	DECFLOAT                              string (exact, up to 34 digits)
//	group item                            map[string]any
//	OCCURS / OCCURS DEPENDING ON          []any
//	a null indicator, or a nulled field   nil
//
// Scaled numerics are strings rather than float64 on purpose: a COBOL amount
// can carry more significant digits than a float64 holds, and silently rounding
// a balance is worse than making the caller parse a string. Field names are
// lower-cased with '-' replaced by '_'.
package canon

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/decode"
	"github.com/xogtatech/gomainframe/encoding"
	"github.com/xogtatech/gomainframe/lenfield"
	"github.com/xogtatech/gomainframe/reader"
)

// Options is a minimal subset of the full config (kept local so this package
// pulls in no Arrow dependency).
type Options struct {
	CodePage     string
	RecordFormat string // fixed | rdw | bdw
	RecordLength int
	TrimRight    bool

	// CopybookFormat selects copybook line handling: "" / "auto" (strip the
	// sequence and identification areas only when the line looks like a
	// fixed-format card), "fixed" (always strip), or "free" (never strip).
	CopybookFormat string

	// RecordName selects one 01-level record from a copybook that declares
	// several — the header/detail/trailer layouts of one file are commonly
	// shipped together. Required when the copybook has more than one, unless
	// RecordSelector dispatches per record.
	RecordName string

	// RecordSelector dispatches each record to one of the copybook's 01-level
	// layouts by the value of a discriminator field, so a file that interleaves
	// header, detail and trailer records decodes in a single pass.
	RecordSelector *RecordSelector

	// IgnoreSpannedFlag disables VS/VBS spanned-record reassembly; see
	// reader.Config.IgnoreSpannedFlag.
	IgnoreSpannedFlag bool

	// DBCS is set when CodePage is a mixed East-Asian host page (cp930/939/
	// 933/935/937). PIC N / PIC G fields are decoded through it; when nil,
	// such fields fall back to raw hex rather than being mis-read as numbers.
	DBCS *encoding.MixedDecoder

	// framing knobs (optional; zero values mean standard IBM defaults)
	RDWBigEndian          *bool
	BDWBigEndian          *bool
	RDWAdjustment         int
	BDWAdjustment         int
	RDWPartOfRecordLength *bool
	RecordStartOffset     int
	RecordEndOffset       int
	MinRecordLength       int
	MaxRecordLength       int

	// Decode behaviour.
	NullDetection        bool              // improved_null_detection
	StrictDecimal        bool              // strict_integral_precision
	FloatIBM             bool              // floating_point_format = IBM (HFP)
	DisplayAlwaysString  bool              // display_pic_always_string
	ODOUseMaxSize        bool              // variable_size_occurs=false: use max OCCURS, not the counter
	StrictOverpunch      bool              // strict_sign_overpunch
	FieldCodePages       map[string]string // sanitized field name -> code page
	RecordLengthField    string            // record_length_field
	RecordLengthMap      map[string]int    // record_length_map
	SegmentField         string            // segment_field discriminator
	RedefineSegmentIdMap map[string]string // upper(name) -> segment-id value
	GenerateRecordId     bool              // generate_record_id
	GenerateRecordBytes  bool              // generate_record_bytes (raw record as hex)
	SchemaKeepOriginal   bool              // schema_retention_policy=keep_original
	DropGroupFillers     bool              // drop_group_fillers
	DropValueFillers     bool              // drop_value_fillers
	SegmentIdLevel0      string            // hierarchical: value marking a root record
	SegmentIdLevel1      string            // hierarchical: value marking a level-1 child
	SegmentIdPrefix      string            // prefix for generated Seg_Id values
	NonTerminals         []string          // group names to also emit as raw strings
	Debug                bool              // per-field debug hex columns (top-level)
	NestChildren         bool              // nest level-1 children under level-0 roots
	OnFieldErrorNull     bool              // on decode error, null the field instead of failing
	OnShort              string            // "" (error) | "null" | "pad": handling for records shorter than the layout
	CorruptFields        bool              // emit a _corrupt_fields list column

	corrupt       *[]string                    // per-record collector for nulled fields
	fieldDecoders map[string]*encoding.Decoder // built by DecodeFile from FieldCodePages
}

// RecordSelector maps a per-record discriminator value to one of the copybook's
// 01-level layouts. A mainframe file routinely holds several record types in one
// dataset — the classic header / detail / trailer — each described by its own
// 01 in the same copybook member and told apart by a type field, usually the
// first few bytes:
//
//	01 CLI-HEADER.   03 HDR-RECTYPE PIC 9(2).  88 RECTYPE-HEADER  VALUE 01.
//	01 CLI-DETAIL.   03 DTL-RECTYPE PIC 9(2).  88 RECTYPE-DETAIL  VALUE 02.
//	01 CLI-TRAILER.  03 TRL-RECTYPE PIC 9(2).  88 RECTYPE-TRAILER VALUE 99.
//
// Because each layout names its own discriminator, the field is normally located
// by Offset/Length; Field is available when every layout shares one name.
type RecordSelector struct {
	// Field names the discriminator. It is resolved against whichever layouts
	// declare it, which must agree on its position. Leave empty to use
	// Offset/Length instead.
	Field string

	// Offset and Length locate the discriminator by position (0-based) when
	// Field is empty.
	Offset, Length int

	// Map takes a discriminator value to a 01-record name. Both the decoded
	// text ("01") and its canonical integer form ("1") are tried, so a copybook
	// written with VALUE 01 works whether the map says "01" or "1".
	Map map[string]string

	// Default names the layout for a value that Map does not cover. When empty,
	// an unmapped value is an error.
	Default string
}

// Default returns the options most extracts need: the US/Canada EBCDIC code
// page (cp037), fixed-length records, and trailing spaces trimmed from text.
func Default() Options {
	return Options{CodePage: "cp037", RecordFormat: "fixed", TrimRight: true}
}

// layoutCtx is the per-layout state DecodeFile precomputes once and then reuses
// for every record that selects that layout.
type layoutCtx struct {
	root    *copybook.Node
	odo     bool
	targets map[string]bool
}

func newLayoutCtx(root *copybook.Node, opt Options) (*layoutCtx, error) {
	if err := copybook.Layout(root); err != nil {
		return nil, err
	}
	copybook.ResolveFillers(root, opt.DropGroupFillers, opt.DropValueFillers)
	return &layoutCtx{
		root:    root,
		odo:     copybook.HasODO(root) && !opt.ODOUseMaxSize,
		targets: redefineTargets(root),
	}, nil
}

// resolve locates the discriminator and returns a function mapping a record to
// its layout.
func (s *RecordSelector) resolve(byName map[string]*layoutCtx, order []*layoutCtx, dec *encoding.Decoder) (func([]byte) (*layoutCtx, error), error) {
	if len(s.Map) == 0 {
		return nil, fmt.Errorf("canon: record_selector needs a non-empty map of discriminator values to record names")
	}
	off, length := s.Offset, s.Length
	if s.Field != "" {
		found := false
		for _, ctx := range order {
			n, at := findFieldC(ctx.root, s.Field)
			if n == nil {
				continue
			}
			if found && (at != off || n.ElemLen != length) {
				return nil, fmt.Errorf("canon: record_selector field %q sits at different positions in different layouts; use offset/length instead", s.Field)
			}
			off, length, found = at, n.ElemLen, true
		}
		if !found {
			return nil, fmt.Errorf("canon: record_selector field %q is not a field of any layout", s.Field)
		}
	}
	if length <= 0 {
		return nil, fmt.Errorf("canon: record_selector needs a positive length (or a field name)")
	}
	// Validate the map up front rather than failing on some later record.
	names := append([]string{}, s.Default)
	for _, name := range s.Map {
		names = append(names, name)
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, ok := byName[normalizeName(name)]; !ok {
			return nil, fmt.Errorf("canon: record_selector names layout %q, which the copybook does not declare", name)
		}
	}

	return func(rec []byte) (*layoutCtx, error) {
		if off < 0 || off+length > len(rec) {
			return nil, fmt.Errorf("canon: record_selector range [%d:%d] is outside a %d-byte record", off, off+length, len(rec))
		}
		key := strings.TrimRight(dec.String(rec[off:off+length]), " \x00")
		name, ok := s.Map[key]
		if !ok {
			// "01" and "1" are the same discriminator value.
			if iv, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64); err == nil {
				name, ok = s.Map[strconv.FormatInt(iv, 10)]
			}
		}
		if !ok {
			if s.Default == "" {
				return nil, fmt.Errorf("canon: no record_selector entry for discriminator %q", key)
			}
			name = s.Default
		}
		return byName[normalizeName(name)], nil
	}, nil
}

func normalizeName(s string) string {
	return strings.ToUpper(strings.ReplaceAll(s, "_", "-"))
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// DecodeFile decodes every record into a canonical map keyed by snake_case
// field name.
//
// It takes the input as a byte slice and returns every row at once, so both the
// file and the decoded result are held in memory. That is what most callers
// want for an extract that fits comfortably.
//
// For an input larger than memory — mainframe extracts routinely are — use
// NewDecoder, which reads from an io.Reader and yields one record at a time in
// constant memory. DecodeFile is a loop over NewDecoder, so the two decode
// identically; the only difference is whether the result accumulates.
func DecodeFile(copybookText string, data []byte, opt Options) ([]map[string]any, error) {
	d, err := NewDecoder(copybookText, bytes.NewReader(data), opt)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for {
		row, err := d.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
}

// Decoder streams records from an io.Reader, decoding one at a time.
//
// DecodeFile is the convenient form, but it holds the whole input and every
// decoded row in memory at once. A mainframe extract is routinely larger than
// the machine converting it, so a Decoder reads record by record and keeps only
// the state that genuinely spans records: the hierarchical segment counters and,
// when NestChildren is set, the root currently collecting children.
//
//	d, err := canon.NewDecoder(copybookText, file, canon.Default())
//	for {
//	    row, err := d.Next()
//	    if err == io.EOF { break }
//	    if err != nil { return err }
//	    // ... one record, constant memory
//	}
type Decoder struct {
	opt          Options
	rr           *reader.RecordReader
	dec          *encoding.Decoder
	prepared     []*layoutCtx
	selectLayout func([]byte) (*layoutCtx, error)

	multiseg bool
	hier     bool
	capSeg   bool
	nonTerm  map[string]bool

	// state that spans records
	seg0, seg1 int64
	rows       int64
	curRoot    map[string]any // NestChildren: the root still collecting children
	done       bool
}

// NewDecoder prepares a streaming decode of r against copybookText.
//
// Records are read and decoded one at a time, so memory stays flat regardless of
// how large the input is — r can be a file, a network stream, a pipe from
// another process, or anything else implementing io.Reader. Gzipped input is
// detected and decompressed transparently.
//
// Call Next until it returns io.EOF. Use DecodeFile instead when the extract
// fits in memory and a single slice of rows is more convenient.
func NewDecoder(copybookText string, r io.Reader, opt Options) (*Decoder, error) {
	cbFormat, err := parseCopybookFormat(opt.CopybookFormat)
	if err != nil {
		return nil, err
	}
	roots, err := copybook.ParseAllWithFormat(copybookText, cbFormat)
	if err != nil {
		return nil, err
	}
	// Prepare either the one selected layout, or every layout when records are
	// dispatched by a discriminator.
	byName := map[string]*layoutCtx{}
	var prepared []*layoutCtx
	dispatch := opt.RecordSelector != nil
	if dispatch {
		for _, rt := range roots {
			ctx, err := newLayoutCtx(rt, opt)
			if err != nil {
				return nil, err
			}
			byName[normalizeName(rt.Name)] = ctx
			prepared = append(prepared, ctx)
		}
	} else {
		// Refusing to guess is the point: silently decoding every record with
		// the first of several layouts would produce plausible, wrong output.
		// Say what the copybook offers and which option resolves it.
		if len(roots) > 1 && opt.RecordName == "" {
			return nil, fmt.Errorf(
				"canon: this copybook declares %d record layouts (%s); set RecordName to decode one of them, "+
					"or RecordSelector to dispatch each record to a layout by a discriminator field",
				len(roots), strings.Join(copybook.RecordNames(roots), ", "))
		}
		rt, err := copybook.Select(roots, opt.RecordName)
		if err != nil {
			return nil, err
		}
		ctx, err := newLayoutCtx(rt, opt)
		if err != nil {
			return nil, err
		}
		byName[normalizeName(rt.Name)] = ctx
		prepared = append(prepared, ctx)
	}
	// The layout used for framing and for options that name a single field.
	root := prepared[0].root

	// Build per-field code-page decoders (field_code_page).
	if len(opt.FieldCodePages) > 0 {
		opt.fieldDecoders = map[string]*encoding.Decoder{}
		for field, cp := range opt.FieldCodePages {
			fd, err := encoding.NewDecoder(cp, opt.TrimRight)
			if err != nil {
				return nil, err
			}
			opt.fieldDecoders[field] = fd
		}
	}

	format, err := parseFormat(opt.RecordFormat)
	if err != nil {
		return nil, err
	}
	recLen := opt.RecordLength
	if format == reader.Fixed && recLen == 0 {
		// A fixed-length file has one physical record size; when several layouts
		// share it they are padded to the longest.
		for _, ctx := range prepared {
			if n := ctx.root.RecordLength(); n > recLen {
				recLen = n
			}
		}
	}
	policy := encoding.TrimNone
	if opt.TrimRight {
		policy = encoding.TrimRight
	}
	var dec *encoding.Decoder
	if opt.DBCS == nil && encoding.IsDBCS(opt.CodePage) {
		d, md, err := encoding.BuildDecoders(opt.CodePage, policy)
		if err != nil {
			return nil, err
		}
		dec, opt.DBCS = d, md
	} else {
		d, err := encoding.NewDecoder(opt.CodePage, opt.TrimRight)
		if err != nil {
			return nil, err
		}
		dec = d
	}

	rcfg := reader.Config{
		Format:                format,
		RecordLength:          recLen,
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
	if opt.RecordLengthField != "" {
		prefix, resolver, err := lenfield.Build(root, opt.RecordLengthField, opt.RecordLengthMap, dec)
		if err != nil {
			return nil, err
		}
		rcfg.LengthPrefixSize = prefix
		rcfg.LengthResolver = resolver
	}

	d := &Decoder{
		opt:      opt,
		rr:       reader.NewWithConfig(r, rcfg),
		dec:      dec,
		prepared: prepared,
		multiseg: opt.SegmentField != "",
		hier:     opt.SegmentIdLevel0 != "" && !opt.NestChildren,
		nonTerm:  map[string]bool{},
	}
	d.capSeg = d.multiseg || d.hier
	for _, nt := range opt.NonTerminals {
		d.nonTerm[strings.ToUpper(nt)] = true
	}

	// selectLayout is nil unless records are dispatched by a discriminator, in
	// which case every record picks its own layout.
	if dispatch {
		d.selectLayout, err = opt.RecordSelector.resolve(byName, prepared, dec)
		if err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Next returns the next decoded record, or io.EOF when the input is exhausted.
func (d *Decoder) Next() (map[string]any, error) {
	if d.done {
		return nil, io.EOF
	}
	for {
		rec, err := d.rr.Next()
		if err == io.EOF {
			d.done = true
			// NestChildren holds the last root until the input ends.
			if d.opt.NestChildren && d.curRoot != nil {
				row := d.curRoot
				d.curRoot = nil
				return row, nil
			}
			return nil, io.EOF
		}
		if err != nil {
			return nil, err
		}
		row, isRoot, err := d.decodeRecord(rec)
		if err != nil {
			return nil, err
		}
		// Without nesting every record is a row.
		if !d.opt.NestChildren || d.opt.SegmentIdLevel0 == "" {
			return row, nil
		}
		if isRoot {
			prev := d.curRoot
			row["children"] = []any{}
			d.curRoot = row
			if prev != nil {
				return prev, nil // the previous root is now complete
			}
			continue
		}
		if d.curRoot != nil {
			d.curRoot["children"] = append(d.curRoot["children"].([]any), row)
			continue
		}
		return row, nil // orphan child before any root
	}
}

// decodeRecord turns one framed record into a row, reporting whether it is a
// hierarchy root.
func (d *Decoder) decodeRecord(rec []byte) (map[string]any, bool, error) {
	opt := d.opt
	ctx := d.prepared[0]
	if d.selectLayout != nil {
		var err error
		if ctx, err = d.selectLayout(rec); err != nil {
			return nil, false, err
		}
	}
	root, odo, targets := ctx.root, ctx.odo, ctx.targets

	var segID string
	if d.capSeg {
		segID = readSegID(root, rec, d.dec, opt.SegmentField)
	}

	var corruptList []string
	if opt.CorruptFields {
		corruptList = []string{}
		opt.corrupt = &corruptList
	} else {
		opt.corrupt = nil
	}

	var inner map[string]any
	if odo {
		var err error
		inner, err = decodeRecordDyn(root, rec, d.dec, opt, segID, targets, d.nonTerm)
		if err != nil {
			return nil, false, err
		}
	} else {
		inner = make(map[string]any, len(root.Children))
		for _, c := range root.Children {
			if c.Drop {
				continue
			}
			if d.multiseg && isRedefineMember(c, targets) {
				if opt.RedefineSegmentIdMap[strings.ToUpper(c.Name)] != segID {
					inner[sanitize(c.Name)] = nil
					continue
				}
			}
			v, err := decodeNode(c, rec, c.Offset, d.dec, opt)
			if err != nil {
				return nil, false, err
			}
			inner[sanitize(c.Name)] = v

			// debug hex + non-terminal raw string (top-level only)
			endc := c.Offset + c.Span
			if endc <= len(rec) {
				if opt.Debug && !c.IsGroup() {
					inner[sanitize(c.Name)+"_debug"] = hex.EncodeToString(rec[c.Offset : c.Offset+c.ElemLen])
				}
				if c.IsGroup() && d.nonTerm[strings.ToUpper(c.Name)] {
					inner[sanitize(c.Name)+"_raw"] = d.dec.String(rec[c.Offset:endc])
				}
			}
		}
	}

	row := d.finalize(inner, rec, segID, root)
	if opt.CorruptFields {
		row["_corrupt_fields"] = corruptList
	}
	return row, segID == opt.SegmentIdLevel0, nil
}

// finalize wraps the decoded fields and adds the generated columns.
func (d *Decoder) finalize(inner map[string]any, rec []byte, segID string, root *copybook.Node) map[string]any {
	opt := d.opt
	segVal := func(n int64) any {
		if opt.SegmentIdPrefix != "" {
			return fmt.Sprintf("%s_%d", opt.SegmentIdPrefix, n)
		}
		return n
	}

	var row map[string]any
	if opt.SchemaKeepOriginal {
		row = map[string]any{sanitize(root.Name): inner}
	} else {
		row = inner
	}
	if d.hier {
		switch {
		case segID == opt.SegmentIdLevel0:
			d.seg0++
			d.seg1 = 0
			row["seg_id0"] = segVal(d.seg0)
			row["seg_id1"] = nil
		case opt.SegmentIdLevel1 == "" || segID == opt.SegmentIdLevel1:
			// Either no level-1 id was configured (any non-root record is a
			// child) or this record carries it.
			d.seg1++
			row["seg_id0"] = segVal(d.seg0)
			row["seg_id1"] = segVal(d.seg1)
		default:
			// A segment id that is neither level 0 nor level 1: keep it under
			// the current root but do not number it as a level-1 child.
			row["seg_id0"] = segVal(d.seg0)
			row["seg_id1"] = nil
		}
	}
	if opt.GenerateRecordId {
		row["record_id"] = d.rows
	}
	if opt.GenerateRecordBytes {
		row["record_bytes"] = hex.EncodeToString(rec)
	}
	d.rows++
	return row
}

// DecodeOneRecord decodes a single already-framed record into a canonical map
// of its data fields (redefine selection applied; no generated/extra columns).
// It reuses the same validated per-field primitives as DecodeFile and is used by
// the Parquet writer to serialize heterogeneous nested children as JSON.
//
// root must already be laid out (copybook.Layout). A layout with OCCURS
// DEPENDING ON is decoded as DecodeFile decodes it: each table holds as many
// elements as its counter says and everything after it moves with it, unless
// opt.ODOUseMaxSize asks for the fixed maximum-size layout.
func DecodeOneRecord(root *copybook.Node, rec []byte, dec *encoding.Decoder, opt Options) (map[string]any, error) {
	segID := ""
	if opt.SegmentField != "" {
		segID = readSegID(root, rec, dec, opt.SegmentField)
	}
	targets := redefineTargets(root)
	if !opt.ODOUseMaxSize && copybook.HasODO(root) {
		// The per-record walk, not the fixed offsets below: those place every
		// field after a table as if the table were at its maximum, so a short
		// table read past the end of the record ("out of bounds"). Debug hex
		// columns are DecodeFile's to add, as on the fixed path here.
		opt.Debug = false
		return decodeRecordDyn(root, rec, dec, opt, segID, targets, nil)
	}
	inner := make(map[string]any, len(root.Children))
	for _, c := range root.Children {
		if c.Drop {
			continue
		}
		if opt.SegmentField != "" && isRedefineMember(c, targets) {
			if opt.RedefineSegmentIdMap[strings.ToUpper(c.Name)] != segID {
				inner[sanitize(c.Name)] = nil
				continue
			}
		}
		v, err := decodeNode(c, rec, c.Offset, dec, opt)
		if err != nil {
			return nil, err
		}
		inner[sanitize(c.Name)] = v
	}
	return inner, nil
}

func decodeNode(n *copybook.Node, rec []byte, base int, dec *encoding.Decoder, opt Options) (any, error) {
	if n.Occurs > 1 {
		list := make([]any, 0, n.Occurs)
		for k := 0; k < n.Occurs; k++ {
			v, err := decodeElement(n, rec, base+k*n.ElemLen, dec, opt)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	}
	return decodeElement(n, rec, base, dec, opt)
}

func decodeElement(n *copybook.Node, rec []byte, base int, dec *encoding.Decoder, opt Options) (any, error) {
	if n.IsGroup() {
		m := make(map[string]any, len(n.Children))
		for _, c := range n.Children {
			if c.Drop {
				continue
			}
			v, err := decodeNode(c, rec, base+c.Offset, dec, opt)
			if err != nil {
				return nil, err
			}
			m[sanitize(c.Name)] = v
		}
		return m, nil
	}
	return decodeBounded(n, rec, base, dec, opt)
}

// decodeBounded decodes one elementary cell at an absolute offset, applying the
// null-indicator, on-short and on-field-error policies. Both the fixed-layout
// path and the OCCURS DEPENDING ON path go through it, so the two agree on how a
// short record or an undecodable field is handled.
func decodeBounded(n *copybook.Node, rec []byte, base int, dec *encoding.Decoder, opt Options) (any, error) {
	// DB2 null indicator: a separate byte flags the column as NULL.
	if n.HasNullInd && n.NullIndAt >= 0 && n.NullIndAt < len(rec) && rec[n.NullIndAt] == n.NullIndVal {
		return nil, nil
	}
	if base < 0 {
		return nil, fmt.Errorf("canon: field %q negative offset %d", n.Name, base)
	}
	end := base + n.ElemLen
	if end > len(rec) {
		// Record is shorter than the layout expects (a V-file that omits trailing
		// optional fields). Apply the on-short policy before falling back to the
		// error / on-field-error behaviour.
		switch opt.OnShort {
		case "null":
			return nil, nil
		case "pad":
			cell := make([]byte, n.ElemLen)
			if base < len(rec) {
				copy(cell, rec[base:])
			}
			return decodeScalarPolicy(n, cell, dec, opt)
		}
		if opt.OnFieldErrorNull {
			noteCorrupt(opt, n)
			return nil, nil
		}
		return nil, fmt.Errorf("canon: field %q out of bounds [%d:%d] (record %d bytes)", n.Name, base, end, len(rec))
	}
	return decodeScalarPolicy(n, rec[base:end], dec, opt)
}

// decodeScalarPolicy decodes a cell and applies on_field_error_null.
func decodeScalarPolicy(n *copybook.Node, cell []byte, dec *encoding.Decoder, opt Options) (any, error) {
	v, err := decodeScalar(n, cell, dec, opt)
	if err != nil {
		if opt.OnFieldErrorNull {
			noteCorrupt(opt, n)
			return nil, nil
		}
		// Name the field: without it a "invalid zoned digit nibble" from deep in
		// a 200-field record is untraceable.
		return nil, fmt.Errorf("canon: field %q (offset %d, %d bytes): %w", n.Name, n.Offset, n.ElemLen, err)
	}
	return v, nil
}

func noteCorrupt(opt Options, n *copybook.Node) {
	if opt.corrupt != nil {
		*opt.corrupt = append(*opt.corrupt, sanitize(n.Name))
	}
}

// zonedCharset is the character set zoned-decimal bytes are written in when
// dec decodes the file's text: decode.ASCII for an ASCII-family page,
// decode.EBCDIC otherwise. It picks the overpunch table, the SIGN SEPARATE
// '+'/'-' bytes and the digits strict_sign_overpunch expects.
func zonedCharset(dec *encoding.Decoder) decode.Charset {
	if dec.IsASCII() {
		return decode.ASCII
	}
	return decode.EBCDIC
}

func decodeScalar(n *copybook.Node, cell []byte, dec *encoding.Decoder, opt Options) (any, error) {
	// improved_null_detection: low-values / all-spaces → null
	if opt.NullDetection && decode.IsNull(cell) {
		return nil, nil
	}

	if n.Usage == copybook.DecFloat {
		return decode.DecodeDecFloat(cell)
	}

	// alphanumeric or COMP-1/COMP-2 (no PICTURE)
	if n.Pic == nil {
		if opt.FloatIBM {
			f, err := decode.DecodeFloatHFP(cell)
			if err != nil {
				return nil, err
			}
			return f, nil
		}
		f, err := decode.DecodeFloat(cell)
		if err != nil {
			return nil, err
		}
		return f, nil
	}
	if n.Pic.Category == copybook.CatAlnum {
		// DB2 VARCHAR: 2-byte big-endian length prefix, then that many bytes.
		if n.VarLen == 2 && len(cell) >= 2 {
			ln := int(cell[0])<<8 | int(cell[1])
			if 2+ln <= len(cell) {
				cell = cell[2 : 2+ln]
			} else {
				cell = cell[2:]
			}
		}
		if opt.fieldDecoders != nil {
			if fd, ok := opt.fieldDecoders[sanitize(n.Name)]; ok {
				return fd.String(cell), nil
			}
		}
		if opt.DBCS != nil {
			return opt.DBCS.DecodeMixed(cell), nil // may contain SI/SO-shifted DBCS
		}
		return dec.String(cell), nil
	}
	if n.Pic.Category == copybook.CatDBCS {
		// DB2 VARGRAPHIC: a 2-byte big-endian length that counts double-byte
		// characters (not bytes, unlike VARCHAR), then that many characters.
		if n.VarLen == 2 && len(cell) >= 2 {
			ln := 2 * (int(cell[0])<<8 | int(cell[1]))
			if 2+ln <= len(cell) {
				cell = cell[2 : 2+ln]
			} else {
				cell = cell[2:]
			}
		}
		// PIC N / PIC G (USAGE DISPLAY-1): pure double-byte. Decode through the
		// mixed decoder when the code page provides one; otherwise emit hex so
		// the bytes are preserved and clearly not mistaken for a number.
		if opt.DBCS != nil {
			return opt.DBCS.DecodeDouble(cell), nil
		}
		return hex.EncodeToString(cell), nil
	}

	if n.Pic.Category == copybook.CatEdited {
		// Report-edited DISPLAY: the bytes are the formatted string; recover the
		// numeric value as a normalized string. A PICTURE such as "+9(6)V99"
		// carries an *implied* point, so the formatted text has no '.' and the
		// scale has to be applied here.
		v := decode.ParseEdited(dec.String(cell))
		if n.Pic.Scale > 0 && !strings.ContainsRune(v, '.') {
			v = applyImpliedScale(v, n.Pic.Scale)
		}
		return v, nil
	}

	// A stored decimal point makes the field text-shaped rather than a fixed
	// grid of digits, so it is decoded as text and returned already scaled.
	if n.Pic.ExplicitPoint {
		return decode.DecodeExplicitPoint(cell, n.Pic.Scale)
	}

	signed := n.Pic.Signed
	var v *big.Int
	var err error
	switch n.Usage {
	case copybook.Display:
		if n.SignSeparate {
			v, err = decode.DecodeZonedSeparateCharset(cell, n.SignLeading, opt.StrictOverpunch, zonedCharset(dec))
		} else {
			v, err = decode.DecodeZonedCharset(cell, signed, n.SignLeading, opt.StrictOverpunch, zonedCharset(dec))
		}
	case copybook.Packed:
		if n.PackedUnsigned {
			v, err = decode.DecodePackedUnsigned(cell) // COMP-3U: no sign nibble
		} else {
			v, err = decode.DecodePacked(cell, signed)
		}
	case copybook.Binary:
		v, err = decode.DecodeBinaryEndian(cell, signed, !n.BinaryLittleEndian)
	default:
		return nil, fmt.Errorf("canon: field %q non-numeric usage", n.Name)
	}
	if err != nil {
		return nil, err
	}

	// display_pic_always_string: DISPLAY numerics kept as fixed-width strings.
	if opt.DisplayAlwaysString && n.Usage == copybook.Display {
		return displayString(v, n.Pic.Digits, signed), nil
	}

	// trailing-P integer scaling: value = unscaled * 10^ScaleUp
	if n.Pic.ScaleUp > 0 {
		mul := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n.Pic.ScaleUp)), nil)
		v = new(big.Int).Mul(v, mul)
	}

	if n.Pic.Scale > 0 || opt.StrictDecimal {
		return formatDecimal(v, n.Pic.Scale), nil
	}
	if v.IsInt64() {
		return v.Int64(), nil
	}
	return v.String(), nil // wider than int64: emit as string
}

// applyImpliedScale inserts a decimal point scale digits from the right of a
// normalized numeric string.
func applyImpliedScale(s string, scale int) string {
	neg := strings.HasPrefix(s, "-")
	d := strings.TrimPrefix(s, "-")
	if len(d) <= scale {
		d = strings.Repeat("0", scale-len(d)+1) + d
	}
	d = d[:len(d)-scale] + "." + d[len(d)-scale:]
	if neg {
		return "-" + d
	}
	return d
}

// displayString renders a DISPLAY numeric as a fixed-width digit string with
// leading zeros retained (display_pic_always_string).
func displayString(v *big.Int, width int, signed bool) string {
	neg := v.Sign() < 0
	s := new(big.Int).Abs(v).String()
	if len(s) < width {
		s = strings.Repeat("0", width-len(s)) + s
	}
	if signed && neg {
		return "-" + s
	}
	return s
}

// formatDecimal renders an unscaled big.Int with an implied decimal scale as a
// fixed-scale decimal string, matching the oracle's dec_str().
func formatDecimal(unscaled *big.Int, scale int) string {
	neg := unscaled.Sign() < 0
	s := new(big.Int).Abs(unscaled).String()
	if scale > 0 {
		if len(s) <= scale {
			s = strings.Repeat("0", scale-len(s)+1) + s
		}
		s = s[:len(s)-scale] + "." + s[len(s)-scale:]
	}
	if neg {
		return "-" + s
	}
	return s
}

func sanitize(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "-", "_"))
}

func parseCopybookFormat(s string) (copybook.SourceFormat, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return copybook.AutoFormat, nil
	case "fixed":
		return copybook.FixedFormat, nil
	case "free":
		return copybook.FreeFormat, nil
	default:
		return 0, fmt.Errorf("canon: unknown copybook format %q (want auto, fixed or free)", s)
	}
}

func parseFormat(s string) (reader.Format, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "fixed", "fb", "f":
		return reader.Fixed, nil
	case "rdw", "v", "variable":
		return reader.VariableRDW, nil
	case "bdw", "vb":
		return reader.VariableBlockedBDW, nil
	case "d", "d2", "t", "ascii":
		return reader.ASCIIText, nil
	default:
		return 0, fmt.Errorf("canon: unknown record format %q", s)
	}
}
