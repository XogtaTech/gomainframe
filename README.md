# gomainframe

Pure-Go reading and writing of mainframe data: COBOL copybooks, EBCDIC,
packed/zoned decimal, IBM floating point, DB2 UNLOAD — decoded to plain Go
values, and encoded back to the exact records a COBOL program expects
([Writing mainframe files](#writing-mainframe-files)).

**No Spark. No JVM. No cgo. Two dependencies: the standard library and
`golang.org/x/text`.** Nothing else — so there is effectively zero third-party
CVE surface. You bring the sink (Parquet, JSON, a database, Kafka, a struct);
gomainframe does the hard part, which is turning mainframe bytes into correct
values.

```go
import "github.com/xogtatech/gomainframe/canon"

rows, err := canon.DecodeFile(copybookText, ebcdicData, canon.Default())
// rows is []map[string]any — CHAR→string, packed/zoned→int64/decimal-string,
// COMP-1/2→float64, OCCURS→[]any, groups→nested map. Send it anywhere.
```

A mainframe extract is routinely larger than the machine converting it, so the
same decode is available as a stream — constant memory, one record at a time,
straight off an `io.Reader`:

```go
d, err := canon.NewDecoder(copybookText, file, canon.Default())
for {
    row, err := d.Next()
    if err == io.EOF { break }
    if err != nil { return err }
    // ... one record; nothing accumulates
}
```

`DecodeFile` is a thin wrapper over `NewDecoder`, so both paths decode
identically.

## Install

```bash
go get github.com/xogtatech/gomainframe
```

Requires Go 1.26 or newer (v1.3.0 onwards); v1.1.0 through v1.2.0 require
Go 1.26.8+, and v1.0.x supports Go 1.22+.

**Status:** v1, stable. The latest release is v1.5.0; exported APIs and decoded
values follow [STABILITY.md](STABILITY.md), and every change is in
[CHANGELOG.md](CHANGELOG.md). Security reports go to security@xogtatech.com
([SECURITY.md](SECURITY.md)).

## Why it exists

The Go ecosystem can write Parquet, talk to every database, and stream to
Kafka — but there was no clean, pure-Go way to *read the mainframe data in the
first place*. The alternatives are Spark/Scala, JVM libraries, or hand-rolled
byte-fiddling that gets zoned-decimal sign overpunch subtly wrong. gomainframe is
the missing decode layer: correct, dependency-light, and composable.

## What it decodes

- **Copybook-driven**: full PICTURE parsing — `X/A`, `9`, `S9`, `V`/`P` scaling,
  `COMP/COMP-3/COMP-4/COMP-5`, `COMP-1/COMP-2`, `USAGE DECFLOAT`, `OCCURS` (fixed
  **and** DEPENDING ON, nested), `REDEFINES`, `SYNCHRONIZED`, group nesting,
  report-editing PICTUREs, stored decimal points (`PIC S9(3).99`),
  `SIGN LEADING/SEPARATE`. Fixed- and free-format copybooks are both accepted
  (`CopybookFormat`). A member holding several 01-level layouts — the usual
  header/detail/trailer trio — is either pinned with `RecordName` or dispatched
  per record by a discriminator field with `RecordSelector`, so a dataset that
  interleaves record types decodes in one pass.
- **Numeric formats**: zoned decimal (with overpunch), packed decimal (COMP-3,
  COMP-3U), binary (big- and little-endian), IEEE-754 **and** IBM hexadecimal
  floating point, and **DECFLOAT** (IEEE 754-2008 decimal64/128, DPD).
- **Strict sign checking** (`Options.StrictOverpunch`): rejects an overpunched
  sign on an unsigned DISPLAY field and a zone that is not a digit zone,
  instead of decoding them leniently. The digit zone depends on the file's
  code page: `0xF` (`0xF0`-`0xF9`) for EBCDIC, `0x3` (`'0'`-`'9'`) for ASCII,
  latin1 and windows-1252. An ASCII file's sign position is read with the
  ASCII overpunch table, strict or not: `'0'`-`'9'`, `'{'`, `'A'`-`'I'`
  positive; `'}'`, `'J'`-`'R'` and Micro Focus / GnuCOBOL `'p'`-`'y'`
  negative. `SIGN SEPARATE` takes the file's own `'+'`/`'-'`, and strict
  checks its digits too. The primitives are `decode.DecodeZonedCharset` and
  `decode.DecodeZonedSeparateCharset`.
- **EBCDIC code pages**: cp037, the Latin-1 national family and euro variants,
  cp1047 — all compiled in. Mixed SBCS/DBCS (SI/SO) host pages for
  Japanese/Korean/Chinese are supported by the decode engine, but their
  repertoires run to thousands of code points and are **not** compiled in:
  generate a table for the CCSID you need from its ICU `.ucm` file with
  `tools/ucm2go.py` and register it with `encoding.RegisterDBCS`. Any other
  single-byte page can be added with `encoding.Register`.
- **DB2 UNLOAD**: parses a DB2 (z/OS) LOAD control card as a schema source —
  no copybook required — including null indicators and VARCHAR length prefixes.
- **Record framing**: fixed (FB), RDW (V), BDW (VB), spanned segments
  (VS/VBS — reassembled from the RDW segment control code), ASCII text
  (D/D2/T), transparent gzip.
- **Buffered or streaming input**: `canon.DecodeFile` takes the bytes and
  returns every row at once. `canon.NewDecoder` reads from any `io.Reader` — a
  file, a pipe, a network stream — and yields one record at a time in constant
  memory, so an extract larger than the machine still converts. Both go through
  the same decode path, so they produce identical values.

## Writing mainframe files

The library also writes: give it a copybook and ordinary rows (maps, as the
decoder returns them, or as JSON, CSV or Parquet give them) and it produces the
EBCDIC records a COBOL program reading that copybook expects. The encoder is
the decoder run backwards, built on the same copybook parser, code-page tables
and options, so one configuration reads a file and writes it back.

```go
e, err := canon.NewEncoder(copybookText, out, canon.DefaultEncode())
for _, row := range rows {          // map[string]any, keyed like decoded rows
    if err := e.Write(row); err != nil {
        return err                  // "canon: record 7, field CUST-AMT: ..."
    }
}
return e.Close()
```

`canon.EncodeFile` is the in-memory form. `canon.Codec` encodes and decodes
single records without framing.

- **Fields**: `PIC X`/`A` in every built-in code page (and pages added with
  `encoding.Register`), padded with the page's space; zoned decimal with
  trailing or leading overpunch, `SIGN SEPARATE LEADING`/`TRAILING`, and
  ASCII-family files' overpunch letters; `COMP-3` and `COMP-3U`;
  `COMP`/`COMP-4`/`BINARY`, `COMP-5` and little-endian `COMP-9`; `COMP-1`/`COMP-2`
  as IEEE or IBM hexadecimal float (`FloatIBM`); `USAGE DECFLOAT`; implied
  decimals (`V`), `P` scaling and stored decimal points; `PIC N`/`G` through a
  registered double-byte page; groups, `OCCURS`, and `OCCURS DEPENDING ON`, whose
  counter is set from the number of elements in the row (a supplied counter
  that disagrees is an error); DB2 LOAD-card layouts, null indicators and
  `VARCHAR` included.
- **REDEFINES**: one member of each group is written. `RedefineChoice` names
  it; otherwise `RedefineSegmentIdMap` picks it from the row's segment field;
  otherwise it is the longest member the row has a value for. Bytes the
  chosen member does not cover get `Filler`.
- **Records**: fixed (F/FB, padded to the record length), RDW (V) and BDW-blocked
  (VB, `BlockSize`, default 32,760; spanned records are not written), ASCII
  text lines, and unframed records sized by `RecordLengthField`, with the same
  RDW/BDW byte-order, adjustment and offset knobs the reader takes. Framing
  alone is `writer.New`.
- **Strict by default**: a value with more digits than its PICTURE, a negative
  value in an unsigned field, decimal places the field has no room for, text
  longer than its field and a character the code page cannot represent are
  each an `*canon.EncodeError` naming the record and the field. Binary fields
  follow `TRUNC(STD)`: `PIC S9(4) COMP` holds -9999..9999, and a wider value is
  an error rather than a silent wrap; `TruncBin` gives `TRUNC(BIN)`, and
  `COMP-5` always has its full binary range. The loosening options —
  `TextOverflow: "truncate"`, `Unmappable: "substitute"`, `Rounding`,
  `OnMissing` — are off unless set.
- **Signs**: IBM's preferred nibbles by default (C positive, D negative, F
  unsigned); `ZonedSigns` and `PackedSigns` choose F for positive or C for
  unsigned where a reading program expects it.

Not written: report-edited PICTUREs (`Z`, `*`, `CR` ...) — write the field as
`PIC X` with the edited text — and spanned (VS/VBS) records.

### What the round trip proves

`internal/conformance/roundtrip_test.go` decodes every fixture in `testdata/`
and encodes the rows back with the same options, with and without text
trimming. 20 of the 28 fixtures come back byte for byte as they are; `types`
does too once `TruncBin` is set (it holds -32768 in a `PIC S9(4) COMP`, which
`TRUNC(STD)` rightly refuses). The other seven lose bytes on the way in, so no
writer could restore them, and the test pins exactly which bytes differ:
`filler` (FILLER dropped by `drop_value_fillers`), `rec_offsets` (record
start/end offset bytes the reader skips), `rlfield` and `rlmap` (records
longer than their copybook), `nulls` (null detection reads spaces and
low-values alike), and `corruptf` and `fielderr` (a field nulled by
`on_field_error_null`). The DB2 UNLOAD fixture and `examples/customer.dat`
round-trip exactly. Every written file must also decode to the rows it was
written from.

Where the decoder reads several byte patterns as one value, the writer emits
the preferred one, so these inputs do not come back byte for byte
(`canon.TestDecoderNormalisations` pins each): an F or B zoned sign (written C
or D), A/E/F packed signs on a signed field (C), C on an unsigned packed
field (F), negative zero (positive zero), a non-F zone on a zoned digit, a
trailing NUL in text decoded with trimming (space), unnormalised HFP
(normalised), and a DECFLOAT whose exponent the decimal string does not
carry.

Encode-then-decode is the identity at every PICTURE boundary — zero, ±1, the
largest value of 1 to 38 digits, every sign convention, both charsets — and one
digit too many is an error (`encode/encode_test.go`). Fuzz targets:
`FuzzNumericRoundTrip`, `FuzzFloatRoundTrip`, `FuzzDecFloatRoundTrip` and
`FuzzDecodeEncodeDecode` (`make fuzz`).

Nothing here has been tested against a particular program or product that
reads mainframe files; the tests prove agreement with this library's own
decoder and with the published formats. Check output against the program
that will read it before relying on it.

## Correctness

Decoders are validated against an independent, hand-computed **oracle** — not
against another engine — across a fixture corpus (`internal/conformance/`). DPD, IBM HFP,
and packed/zoned sign handling are each checked against their authoritative
specifications.

The parser and decoders are additionally exercised against real EBCDIC extracts
and copybooks published by other mainframe projects, comparing field-by-field
against those projects' own expected output. Copybooks in the wild carry things
a synthetic corpus never produces — Ctrl-Z end-of-file markers, change tags in
the sequence area, `SKIP1`/`EJECT` directives, several 01-level layouts in one
member, `COMP-0`, binary items wider than 18 digits, `SIGN SEPARATE` without an
`S` in the PICTURE, and stored decimal points — and each of those is covered by
a regression test (`copybook/realworld_test.go`).

Both the copybook and the data are treated as untrusted input. Every
data-derived length is bounded before it is used to allocate — a corrupt length
prefix, RDW/BDW descriptor, ODO counter or newline-free text stream cannot force
an oversized allocation — and PICTURE repeat counts are capped at the maximum
COBOL item size. `go test ./... -run x -fuzz Fuzz...` covers the copybook
parser, the numeric decoders and record framing; none of them may panic.

## Layout

```
canon/      the decode-to-values and encode-from-values API — start here
copybook/   copybook parsing, PICTURE parsing, offset/length + SYNC layout
db2/        DB2 UNLOAD LOAD-card schema source
decode/     zoned / packed / binary / IEEE+IBM-HFP float / DECFLOAT / edited
encode/     the inverse: zoned / packed / binary / float / DECFLOAT encoders
encoding/   EBCDIC single-byte code pages + DBCS engine (x/text)
lenfield/   per-record length from a field
reader/     fixed / RDW / BDW record splitting, bounded allocation
writer/     fixed / RDW / BDW record framing on write

internal/conformance/   the oracle harness (tests only)
testdata/               fixture corpus + expected values
tools/                  ucm2go.py code-page generator, fixture/oracle scripts
```

Most callers only need `canon`. The other packages are exported so a caller can
use one piece on its own — parse a copybook to generate a schema, or frame
records without decoding them.

## Using it

gomainframe decodes; you choose the sink. `canon.DecodeFile` hands back
`[]map[string]any`, which goes straight into Parquet, JSON, a database, a Kafka
producer or your own structs. Nothing in this module knows or cares what happens
next, which is why it stays dependency-light.

Apache-2.0.

## Checks

```bash
ci/check.sh
```

`ci/check.sh` needs network access to the Go module proxy (the modules
`go.mod` pins); for an air-gapped run, fill the module cache first and run
it with `GOPROXY=off`.

gofmt, vet, build and `go test -race` over every module in the repository,
plus what the repository has beyond Go. It prints, on success, the list of
things it does not cover — the live databases, the cloud accounts, the
fuzzers beyond their seed corpus. A gate that quietly covers less than the
reader assumes is how a guarantee turns back into a habit.
