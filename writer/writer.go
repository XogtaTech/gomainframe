// Package writer frames encoded records into a mainframe byte stream: the
// inverse of package reader. It writes fixed-length records (F/FB), variable
// records each behind a Record Descriptor Word (V), variable records gathered
// into blocks behind a Block Descriptor Word (VB), newline-terminated text
// records, and unframed records whose length a field inside them gives.
//
// Framing is described by the same reader.Config the reader takes, so a file
// written with a configuration reads back with that configuration: the RDW
// and BDW byte order, the length adjustment, whether the descriptor counts its
// own four bytes, and the per-record start and end offsets.
package writer

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/xogtatech/gomainframe/reader"
)

// DefaultBlockSize is the largest VB block written when Config.BlockSize is
// zero: 32,760 bytes, the largest block size z/OS supports for a
// non-large-format sequential data set on disk, BDW included.
const DefaultBlockSize = 32760

// maxDescriptor is the largest value a 2-byte descriptor length can hold.
const maxDescriptor = 0xFFFF

// Config controls record framing on write.
type Config struct {
	reader.Config

	// BlockSize bounds a VB block, BDW included (0 = DefaultBlockSize).
	// Records are packed into a block until the next one would not fit.
	// A record too large for an empty block is an error: spanned (VBS)
	// output is not written.
	BlockSize int

	// Pad fills the bytes the reader skips without reading: the remainder of
	// a fixed record shorter than RecordLength, and the RecordStartOffset and
	// RecordEndOffset bytes around every payload. It is normally the code
	// page's space (0x40 in EBCDIC) or low-values (0x00).
	Pad byte

	// Unframed writes each payload as it stands, with no descriptor and no
	// padding: the layout of a file whose record length comes from a field
	// inside the record (record_length_field). The caller sizes each record.
	Unframed bool
}

// Writer writes framed records to an io.Writer. It buffers: call Close to
// flush the final block and the buffer. Close does not close the underlying
// writer.
type Writer struct {
	w       *bufio.Writer
	cfg     Config
	block   []byte // VB: the block being filled, without its BDW
	records int64
	closed  bool
}

// New returns a Writer for cfg, rejecting a configuration whose files the
// reader could not read back.
func New(w io.Writer, cfg Config) (*Writer, error) {
	if cfg.RecordStartOffset < 0 || cfg.RecordEndOffset < 0 {
		return nil, fmt.Errorf("writer: negative record offset")
	}
	if !cfg.Unframed {
		switch cfg.Format {
		case reader.Fixed:
			if cfg.RecordLength <= 0 {
				return nil, fmt.Errorf("writer: fixed format requires a positive record length")
			}
			if cfg.RecordStartOffset+cfg.RecordEndOffset >= cfg.RecordLength {
				return nil, fmt.Errorf("writer: record offsets %d+%d leave no room in a %d-byte record",
					cfg.RecordStartOffset, cfg.RecordEndOffset, cfg.RecordLength)
			}
		case reader.VariableRDW, reader.ASCIIText:
		case reader.VariableBlockedBDW:
			if cfg.BlockSize == 0 {
				cfg.BlockSize = DefaultBlockSize
			}
			if cfg.BlockSize < 9 || cfg.BlockSize-4 > maxDescriptor {
				return nil, fmt.Errorf("writer: block size %d outside 9..%d", cfg.BlockSize, maxDescriptor+4)
			}
		default:
			return nil, fmt.Errorf("writer: unknown record format %d", cfg.Format)
		}
	}
	return &Writer{w: bufio.NewWriterSize(w, 1<<20), cfg: cfg}, nil
}

// Records returns the number of records written so far.
func (w *Writer) Records() int64 { return w.records }

// Write frames and writes one record payload. The payload is what the reader
// returns for that record: the bytes the copybook describes.
func (w *Writer) Write(payload []byte) error {
	if w.closed {
		return fmt.Errorf("writer: write after Close")
	}
	cfg := w.cfg
	if cfg.MinRecordLength > 0 && len(payload) < cfg.MinRecordLength {
		return fmt.Errorf("writer: record length %d below minimum %d", len(payload), cfg.MinRecordLength)
	}
	if cfg.MaxRecordLength > 0 && len(payload) > cfg.MaxRecordLength {
		return fmt.Errorf("writer: record length %d above maximum %d", len(payload), cfg.MaxRecordLength)
	}
	if cfg.Unframed {
		w.records++
		_, err := w.w.Write(payload)
		return err
	}
	switch cfg.Format {
	case reader.Fixed:
		room := cfg.RecordLength - cfg.RecordStartOffset - cfg.RecordEndOffset
		if len(payload) > room {
			return fmt.Errorf("writer: %d-byte record does not fit a fixed record of %d bytes", len(payload), room)
		}
		rec := w.wrap(payload, room-len(payload))
		w.records++
		_, err := w.w.Write(rec)
		return err
	case reader.ASCIIText:
		for _, b := range payload {
			if b == '\n' || b == '\r' {
				return fmt.Errorf("writer: a text record cannot contain a line terminator")
			}
		}
		w.records++
		if _, err := w.w.Write(w.wrap(payload, 0)); err != nil {
			return err
		}
		return w.w.WriteByte('\n')
	case reader.VariableRDW:
		rec, err := w.rdw(payload)
		if err != nil {
			return err
		}
		w.records++
		_, err = w.w.Write(rec)
		return err
	case reader.VariableBlockedBDW:
		rec, err := w.rdw(payload)
		if err != nil {
			return err
		}
		if 4+len(rec) > cfg.BlockSize {
			return fmt.Errorf("writer: %d-byte record does not fit a %d-byte block (spanned records are not written)", len(payload), cfg.BlockSize)
		}
		if 4+len(w.block)+len(rec) > cfg.BlockSize {
			if err := w.flushBlock(); err != nil {
				return err
			}
		}
		w.block = append(w.block, rec...)
		w.records++
		return nil
	}
	return fmt.Errorf("writer: unknown record format %d", cfg.Format)
}

// wrap surrounds a payload with the start and end offset bytes and trailing
// padding.
func (w *Writer) wrap(payload []byte, pad int) []byte {
	s, e := w.cfg.RecordStartOffset, w.cfg.RecordEndOffset
	if s == 0 && e == 0 && pad == 0 {
		return payload
	}
	rec := make([]byte, s+len(payload)+pad+e)
	for i := range rec {
		rec[i] = w.cfg.Pad
	}
	copy(rec[s:], payload)
	return rec
}

// descriptor renders a 4-byte RDW or BDW for a length of n bytes (the bytes
// after the descriptor), honouring the adjustment and part-of-length options
// the reader applies in reverse.
func (w *Writer) descriptor(n, adjustment int, partOfLen, bigEndian bool, what string) ([]byte, error) {
	val := n - adjustment
	if partOfLen {
		val += 4
	}
	if val < 0 || val > maxDescriptor {
		return nil, fmt.Errorf("writer: %s length %d does not fit a 2-byte descriptor", what, val)
	}
	d := make([]byte, 4)
	if bigEndian {
		binary.BigEndian.PutUint16(d, uint16(val))
	} else {
		binary.LittleEndian.PutUint16(d, uint16(val))
	}
	return d, nil
}

func (w *Writer) rdw(payload []byte) ([]byte, error) {
	body := w.wrap(payload, 0)
	d, err := w.descriptor(len(body), w.cfg.RDWAdjustment, w.cfg.RDWPartOfRecordLength, w.cfg.RDWBigEndian, "RDW")
	if err != nil {
		return nil, err
	}
	return append(d, body...), nil
}

func (w *Writer) flushBlock() error {
	if len(w.block) == 0 {
		return nil
	}
	d, err := w.descriptor(len(w.block), w.cfg.BDWAdjustment, true, w.cfg.BDWBigEndian, "BDW")
	if err != nil {
		return err
	}
	if _, err := w.w.Write(d); err != nil {
		return err
	}
	if _, err := w.w.Write(w.block); err != nil {
		return err
	}
	w.block = w.block[:0]
	return nil
}

// Flush writes out the buffered bytes. A VB block still being filled is left
// open, since closing it early would only waste block space; Close ends it.
func (w *Writer) Flush() error { return w.w.Flush() }

// Close ends the last block and flushes the buffer. It is safe to call twice.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if w.cfg.Format == reader.VariableBlockedBDW && !w.cfg.Unframed {
		if err := w.flushBlock(); err != nil {
			return err
		}
	}
	return w.w.Flush()
}
