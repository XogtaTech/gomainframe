// Package lenfield derives each record's length from a field inside it.
//
// Some extracts are neither fixed-length nor RDW-framed: every record begins
// with a header whose value gives the length, either directly as a number or
// indirectly through a lookup of record-type codes to lengths. Build returns a
// resolver for reader.Config to call as it frames the stream.
package lenfield

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/xogtatech/gomainframe/copybook"
	"github.com/xogtatech/gomainframe/decode"
	"github.com/xogtatech/gomainframe/encoding"
)

// Build returns the header prefix size and a resolver that maps a record's
// header bytes to its total length. fieldName must name a top-level field. If
// lmap is non-nil the field's value is looked up in it (record_length_map);
// otherwise the field's numeric value is the record length (record_length_field).
func Build(root *copybook.Node, fieldName string, lmap map[string]int, dec *encoding.Decoder) (int, func([]byte) (int, error), error) {
	node := findChild(root, fieldName)
	if node == nil {
		return 0, nil, fmt.Errorf("lenfield: record_length_field %q not found as a top-level field", fieldName)
	}
	off := node.Offset // top-level offset is absolute within the record
	flen := node.ElemLen
	prefix := off + flen

	resolver := func(hdr []byte) (int, error) {
		if len(hdr) < off+flen {
			return 0, fmt.Errorf("lenfield: header %d bytes too short for field at [%d:%d]", len(hdr), off, off+flen)
		}
		cell := hdr[off : off+flen]
		if lmap != nil {
			key := keyString(node, cell, dec)
			l, ok := lmap[key]
			if !ok {
				return 0, fmt.Errorf("lenfield: no record_length_map entry for value %q", key)
			}
			return l, nil
		}
		iv, ok := rawInt(node, cell, zonedCharset(dec))
		if !ok {
			return 0, fmt.Errorf("lenfield: field %q is not an integer length", fieldName)
		}
		return int(iv), nil
	}
	return prefix, resolver, nil
}

func findChild(root *copybook.Node, name string) *copybook.Node {
	for _, c := range root.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

func keyString(n *copybook.Node, cell []byte, dec *encoding.Decoder) string {
	if n.Pic != nil && n.Pic.Category == copybook.CatAlnum {
		return strings.TrimRight(dec.String(cell), " \x00")
	}
	if iv, ok := rawInt(n, cell, zonedCharset(dec)); ok {
		return strconv.FormatInt(iv, 10)
	}
	return ""
}

func rawInt(n *copybook.Node, cell []byte, cs decode.Charset) (int64, bool) {
	// Only a numeric PICTURE carries an integer; decoding an alphanumeric field
	// as zoned digits would yield a plausible-looking but meaningless length.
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

// zonedCharset is the character set a zoned length field is written in, from
// the decoder for the file's text, as canon derives it.
func zonedCharset(dec *encoding.Decoder) decode.Charset {
	if dec.IsASCII() {
		return decode.ASCII
	}
	return decode.EBCDIC
}
