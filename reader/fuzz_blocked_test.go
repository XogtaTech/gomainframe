package reader

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

// A differential fuzz target for blocked, spanned framing.
//
// FuzzFraming next door asserts that arbitrary bytes never panic and never
// allocate past the cap. Both framing bugs found on 2026-09-08 satisfied it
// perfectly: a record assembled across a block boundary, and two logical
// records merged into one, are both short enough and neither crashes. What was
// missing was an oracle — something that says what the right answer is.
//
// So this carries a second parser, written to be obviously correct rather than
// fast: it allocates freely, keeps its own position, and refuses anything it
// cannot justify. The reader is then required to agree with it, or to stop
// earlier. Producing a record the reference will not produce is the failure.

var errRef = errors.New("reference: malformed framing")

// referenceBlocked parses VariableBlockedBDW with the default configuration:
// big-endian descriptors, both lengths including their own 4 bytes, spanned
// records assembled as first(,middle)*last.
//
// Deliberately not shared with the reader. An oracle that calls the code under
// test is not an oracle.
func referenceBlocked(data []byte) ([][]byte, error) {
	var out [][]byte
	var pending []byte
	spanning := false
	truncated := false
	pos := 0

	for pos < len(data) {
		if len(data)-pos < 4 {
			return out, errRef
		}
		blockLen := int(binary.BigEndian.Uint16(data[pos:pos+2])) - 4
		if blockLen < 0 {
			return out, errRef
		}
		pos += 4
		// A block declaring more than the file holds is a truncated file, not
		// a malformed one: the reader emits the records that are there and
		// fails when it runs out, and this has to agree with that contract
		// rather than impose a stricter one. The fuzzer found this within a
		// second — the oracle was wrong, not the reader.
		blockEnd := pos + blockLen
		if blockEnd > len(data) {
			blockEnd = len(data)
			truncated = true
		}

		for pos < blockEnd {
			if blockEnd-pos < 4 {
				return out, errRef
			}
			payloadLen := int(binary.BigEndian.Uint16(data[pos:pos+2])) - 4
			flag := data[pos+2] & 0x03
			if payloadLen < 0 {
				return out, errRef
			}
			// The segment, descriptor included, must fit the block.
			if 4+payloadLen > blockEnd-pos {
				return out, errRef
			}
			pos += 4
			payload := data[pos : pos+payloadLen]
			pos += payloadLen

			switch {
			case !spanning && (flag == segComplete || flag == segLast):
				// segLast with nothing open is a stray continuation; the
				// reader treats it as a whole record, so the reference does
				// too. Agreement is what is being tested, not taste.
				out = append(out, append([]byte(nil), payload...))
			case !spanning && flag == segFirst:
				spanning = true
				pending = append([]byte(nil), payload...)
			case !spanning && flag == segMiddle:
				// A middle segment opening a record: the reader starts
				// assembling from it, so the reference does the same.
				spanning = true
				pending = append([]byte(nil), payload...)
			case spanning && flag == segMiddle:
				pending = append(pending, payload...)
			case spanning && flag == segLast:
				pending = append(pending, payload...)
				out = append(out, pending)
				pending, spanning = nil, false
			default:
				// A first or a complete segment cannot continue a record.
				return out, errRef
			}
		}
	}
	if spanning || truncated {
		return out, errRef // unterminated, or the input ran out mid-block
	}

	return out, nil
}

func FuzzBlockedFramingAgainstAReference(f *testing.F) {
	// Seeds: well-formed shapes, then the two that were broken.
	f.Add([]byte{0x00, 0x0C, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 'A', 'B', 'C', 'D'})
	f.Add([]byte{0x00, 0x14, 0x00, 0x00,
		0x00, 0x08, 0x01, 0x00, 'A', 'B', 'C', 'D',
		0x00, 0x08, 0x02, 0x00, 'E', 'F', 'G', 'H'}) // first + last
	// An RDW claiming more than its block holds, with enough behind it that
	// the overlong read succeeds instead of hitting the end of the input.
	// Without that the read fails, both parsers error, and they agree for the
	// wrong reason — which is what the first version of this seed did.
	//
	//   block one declares 8 bytes: RDW(4) + 4 of payload
	//   its RDW claims 12 of payload, which reaches into block two
	f.Add([]byte{
		0x00, 0x0C, 0x00, 0x00, // BDW: 12 - 4 = an 8-byte block
		0x00, 0x10, 0x00, 0x00, // RDW: 16 - 4 = 12 bytes of payload
		'A', 'B', 'C', 'D', // the 4 the block actually holds
		0x00, 0x0C, 0x00, 0x00, // block two's BDW, which the read swallows
		0x00, 0x08, 0x00, 0x00, // and its RDW
		'E', 'F', 'G', 'H',
	})
	// A complete segment where a continuation belongs.
	f.Add([]byte{0x00, 0x14, 0x00, 0x00,
		0x00, 0x08, 0x01, 0x00, 'A', 'B', 'C', 'D',
		0x00, 0x08, 0x00, 0x00, 'E', 'F', 'G', 'H'})
	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF})

	f.Fuzz(func(t *testing.T, data []byte) {
		// Bound the input so a fuzzer cannot spend its time on size alone.
		if len(data) > 4096 {
			return
		}
		want, refErr := referenceBlocked(data)

		cfg := DefaultConfig(VariableBlockedBDW, 0)
		cfg.MaxRecordLength = 4096
		// This target is about framing. A stream beginning 1f 8b is
		// transparently gunzipped, which means the reader would be framing
		// different bytes from the reference and every disagreement would be
		// about compression instead. The fuzzer reached a gzip header in about
		// a second, so this is not hypothetical. Decompression has its own
		// tests.
		cfg.NoDecompress = true
		rr := NewWithConfig(bytes.NewReader(data), cfg)

		var got [][]byte
		for i := 0; i < 256; i++ {
			rec, err := rr.Next()
			if err != nil {
				if err != io.EOF && len(got) > len(want) {
					break
				}
				break
			}
			got = append(got, rec)
		}

		// The reader may stop earlier than the reference — it has checks of its
		// own — but it must never produce a record the reference would not.
		if len(got) > len(want) {
			t.Fatalf("reader returned %d records, the reference accepts %d (ref err: %v)\ninput: %x",
				len(got), len(want), refErr, data)
		}
		for i := range got {
			if !bytes.Equal(got[i], want[i]) {
				t.Fatalf("record %d differs\n reader:    %x\n reference: %x\n input: %x",
					i, got[i], want[i], data)
			}
		}
	})
}
