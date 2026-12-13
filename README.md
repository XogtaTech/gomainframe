# gomainframe

Pure-Go decoding of mainframe data: COBOL copybooks, EBCDIC, packed/zoned
decimal, IBM floating point, DB2 UNLOAD — decoded to plain Go values.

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

Requires Go 1.26 or newer on `main`; the tagged v1.1.0 through v1.2.0 require
Go 1.26.8+, and v1.0.x supports Go 1.22+.

**Status:** v1, stable. The latest release is v1.2.0; exported APIs and decoded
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
canon/      the decode-to-values API — start here
copybook/   copybook parsing, PICTURE parsing, offset/length + SYNC layout
db2/        DB2 UNLOAD LOAD-card schema source
decode/     zoned / packed / binary / IEEE+IBM-HFP float / DECFLOAT / edited
encoding/   EBCDIC single-byte code pages + DBCS engine (x/text)
lenfield/   per-record length from a field
reader/     fixed / RDW / BDW record splitting, bounded allocation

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

gofmt, vet, build and `go test -race` over every module in the repository,
plus what the repository has beyond Go. It prints, on success, the list of
things it does not cover — the live databases, the cloud accounts, the
fuzzers beyond their seed corpus. A gate that quietly covers less than the
reader assumes is how a guarantee turns back into a habit.
