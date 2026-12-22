# Changelog

This project follows the compatibility rules in `STABILITY.md`. Entries that
reject input a previous release accepted are called out explicitly, with the
reason and the change a caller needs to make.

## v1.5.0 — 2026-12-21

### Security — layout sizes are checked, and ODO counts must fit the record

Rejects input a previous release accepted:

- **OCCURS counts are bounded and every layout size is checked.** An OCCURS
  count must be between 0 and `copybook.MaxOccurs` (999,999,999, IBM
  Enterprise COBOL's own maximum); a count that is not a valid number is an
  error instead of being ignored (it used to leave `OCCURS 1`). `Layout`
  computes every offset, element length and span with checked arithmetic
  bounded by `copybook.MaxRecordBytes` (999,999,999 bytes), and fails instead
  of wrapping: `PIC X(8) OCCURS 2^61` used to produce a span of 0, laying
  every later field on top of the table. A copybook a real compiler accepts
  is unaffected.
- **An ODO count is checked against the record before anything is
  allocated.** Under the default (strict) short-record policy a count whose
  entries cannot fit in the rest of the record is refused up front, naming
  the count, the bytes it needs and the bytes left; a 7-byte record claiming
  1,048,576 entries used to preallocate 16 MiB first. Nested tables that may
  be empty count as zero bytes, so a record that fits is never refused. Under
  `OnShort` null/pad or `OnFieldErrorNull` the missing entries are still nulls,
  but the slice is sized by what the record holds.
- **LOAD-card positions are bounded.** `POSITION(s:e)` and `NULLIF(p)` must be
  between 1 and `copybook.MaxRecordBytes`. An overlong number used to be
  clamped to MaxInt64 and a position of 0 gave an offset of -1.

- The README says what `ci/check.sh` needs from the network, and how to run
  it air-gapped.

## v1.4.1 — 2026-12-21

### Fix — DB2 VARGRAPHIC ignored its length prefix

A DB2 VARGRAPHIC column is a 2-byte big-endian length that counts double-byte
characters (a VARCHAR's counts bytes), then that many characters. `canon`
treated a VARGRAPHIC from a LOAD card as a fixed double-byte field: decoding
read the 2 prefix bytes as a character and kept the bytes past the length;
encoding wrote no prefix at all. Decoding now takes exactly the characters
the prefix names (without a double-byte page, the hex of just those bytes),
and encoding writes the prefix in characters, pads with the double-byte
space, and refuses a value longer than the field or than 65535 characters
(`encode.ErrOverflow`). The 65535 limit is in characters, so a VARGRAPHIC may
hold more than 65535 bytes. Decoded VARGRAPHIC values change; the previous
values were wrong.

### Fix — encoding a DB2 VARCHAR longer than 65535 bytes wrote a wrong length

A DB2 VARCHAR carries its length in a 2-byte prefix. `canon` encoded a value
longer than 65535 bytes (possible only in a load-card field wider than that)
with the length wrapped modulo 65536, so the record named the wrong length.
The encoder now caps a VARCHAR's text at 65535 bytes: a longer value is
`encode.ErrOverflow`, or is truncated to 65535 bytes with
`TextOverflow: "truncate"`. This rejects input a previous release accepted;
such a value was written corrupt before, so no correct output changes.

## v1.4.0 — 2026-12-14

### Fix — `DecodeOneRecord` ignored OCCURS DEPENDING ON

`canon.DecodeOneRecord` laid every record out at fixed offsets, as if each
ODO table held its maximum. A table shorter than that left every later field
past the end of the record, and the call failed with `field "X" out of
bounds`; a counter above the maximum was not caught. `DecodeFile` and
`NewDecoder` always resolved ODO per record and are unchanged.
`DecodeOneRecord` now walks an ODO layout the same way (unless
`ODOUseMaxSize` is set), so the two agree record for record, and a counter
above the table's maximum is the error `ODO count N for "T" exceeds maximum
M`. Record-at-a-time callers such as mainframeconv's Avro, CSV, JSON and
JSONL writers failed on every ODO file because of this.

### Writing mainframe files

The encoder: rows plus a copybook in, EBCDIC records out, as the exact
inverse of the decoder. Additive API only; no decoded value changes.

- `canon.EncodeOptions` (embeds `canon.Options`), `canon.DefaultEncode`,
  `canon.Codec` (`NewCodec`, `NewCodecFromRoot`, `Encode`, `EncodeAs`,
  `Decode`, `DecodeAs`, `NewRecordReader`, `NewRecordWriter`),
  `canon.Encoder` (`NewEncoder`, `NewEncoderFor`, `Write`, `WriteAs`,
  `WriteChecked`, `WriteRaw`, `Close`), `canon.EncodeFile`,
  `canon.EncodeError`, `canon.ErrMissing`, `canon.ErrUnsupported`.
- New package `encode`: `Zoned`, `ZonedSeparate`, `Packed`,
  `PackedUnsigned`, `Binary`, `FloatIEEE`, `FloatHFP`, `DecFloat`,
  `ExplicitPoint`, `ParseDecimal`, `Rescale`, `ParseRounding`,
  `FitsDigits`, and the error kinds `ErrOverflow`, `ErrNegativeUnsigned`,
  `ErrNotRepresentable`.
- New package `writer`: fixed, RDW, BDW-blocked, text and unframed record
  framing, configured with `reader.Config`.
- `encoding.Encoder` (`NewEncoder`, `Bytes`, `Substitute`, `Byte`, `Space`,
  `Sub`, `IsASCII`), `encoding.MixedEncoder` and `encoding.UnmappableError`.
  The encoder inverts the decoder's own table; a test holds every built-in
  page to byte -> rune -> same byte (windows-1252's five unassigned bytes
  excepted, since they decode to U+FFFD).
- `copybook.Node.NativeBinary`, set for `COMP-5`/`COMPUTATIONAL-5` and for
  DB2 `SMALLINT`/`INTEGER`/`BIGINT`: their value range is the storage width,
  not the PICTURE. Decoding does not read it.

Tested: decode -> encode reproduces 20 of the 28 conformance fixtures byte
for byte unchanged, one more with `TruncBin`, the DB2 UNLOAD fixture and the
README example; the seven others differ only in bytes the decoder never
reads, which the test names. See README, "Writing mainframe files".

## v1.3.0

### Correctness — Latin-1 national pages regenerated from ICU

The 0x40-0xFF range of cp273, cp277, cp278, cp280, cp284, cp285, cp297,
cp500, cp871 and cp1141-cp1149 is now generated by `tools/ucm2go.py` from
ICU's `.ucm` files (IBM's CDRA mappings, ICU release-79.1) rather than
transcribed. The generated tables match the previous ones except at these
bytes, where the old tables disagreed with IBM's mapping (ICU and OpenJDK's
IBM charsets agree with each other at every one):

- **0xFF in every national page and euro update** decoded as U+007F (DEL);
  it is the EO control, U+009F, as in cp037, cp500 and cp1047. DEL is 0x07.
- **cp278 / cp1143:** 0x71 is `\` and 0xE0 is `É` (they were swapped).
- **cp285 / cp1146:** 0xA1 is `¯` (U+00AF) and 0xBC is `~` (they were swapped).
- **cp871 / cp1149:** 0x4A is `Þ` and 0xC0 is `þ` (they were swapped).

Data containing those bytes decodes differently. cp500 and cp1148 are
unchanged byte for byte.

### Go floor lowered to 1.26

`go.mod` says `go 1.26` rather than `go 1.26.8`. Nothing in the dependency
graph needs more than 1.26.0 (`golang.org/x/text` v0.44.0 declares 1.26), so
the patch-level floor only forced a toolchain on consumers. Lowering a floor is
compatible; no exported identifier changed. v1.1.0 through v1.2.0 still
declare 1.26.8.

## v1.2.0

Charset-aware zoned decoding: ASCII overpunch reads negatives correctly, ASCII
`SIGN SEPARATE` works, and strict mode checks separate-sign digits. Additive
API only.

### Correctness — ASCII signs read with ASCII conventions

Four ways a zoned field's sign came back wrong, or not at all:

- **Lenient ASCII overpunch.** The sign position of an ASCII field was read
  with the EBCDIC rule (the zone nibble), so `'P'`-`'R'` and `'p'`-`'y'`
  decoded as *positive* with no error (`45R` gave +452 rather than -459), and
  `'{'`, `'}'` and `'J'`-`'O'` were rejected. An ASCII-family file now reads
  the sign position with the ASCII overpunch table: `'0'`-`'9'`, `'{'` and
  `'A'`-`'I'` positive; `'}'` and `'J'`-`'R'` negative; and `'p'`-`'y'`
  negative -0 to -9, which is how Micro Focus COBOL (`SIGN"ASCII"`, its
  default) and GnuCOBOL store a negative sign on an ASCII machine. An unsigned
  field takes the digit and ignores the sign, as the EBCDIC decode ignores an
  unsigned field's zone. Any other byte is read as before.
- **ASCII `SIGN SEPARATE`.** The separate sign byte was accepted only as EBCDIC
  `'+'` (`0x4E`) / `'-'` (`0x60`), so every ASCII separate-sign field failed. It
  is now the file's own `'+'`/`'-'`: `0x2B`/`0x2D` in an ASCII-family file.
  A blank is not a sign in either charset (EBCDIC never accepted `0x40`).
- **Strict and `SIGN SEPARATE` digits.** `StrictOverpunch` did not look at the
  digit bytes of a separate-sign field, so EBCDIC letters with digit-valued low
  nibbles were read as digits. Strict now requires `0xF0`-`0xF9` (EBCDIC) or
  `'0'`-`'9'` (ASCII) there too.
- **Strict ASCII overpunch.** With the table above read correctly, strict
  accepts all of it on a signed field's sign position instead of only
  `'0'`-`'9'` and `'A'`-`'I'`. Strict still never reads a value differently
  from the lenient decode; it only errors.

ODO counters and `record_length_field` / `record_length_map` keys are read the
same way. EBCDIC files decode exactly as before without `StrictOverpunch`.
This **changes values and accepts input the previous release rejected** for
ASCII-family files: each change is a wrong or failing value becoming correct.
With `StrictOverpunch`, an EBCDIC `SIGN SEPARATE` field whose digit bytes are
not `0xF0`-`0xF9` is now **rejected**.

### Added (ASCII signs)

- `decode.DecodeZonedSeparateCharset(raw, signLeading, strict, cs)`.
  `DecodeZonedSeparate` is it with `EBCDIC` and no strict check, unchanged.
- `decode.DecodeZonedCharset` with `ASCII` now reads the ASCII overpunch table
  with or without strict; with `EBCDIC` it is still exactly
  `DecodeZonedStrict`. `DecodeZoned` and `DecodeZonedStrict` are unchanged
  (EBCDIC).

### Correctness — strict sign checking on ASCII files

`Options.StrictOverpunch` (`strict_sign_overpunch`) checked every file as
EBCDIC: it required a `0xF` zone on each digit byte, and ASCII digits
(`0x30`-`0x39`) have zone `0x3`, so with an ASCII, latin1 or windows-1252 code
page it rejected every unsigned DISPLAY numeric. It now checks ASCII-family
files against ASCII rules:

- every digit position, and the sign position of an unsigned field, must be
  `'0'`-`'9'`;
- a signed field's sign position (last byte, or first with `SIGN LEADING`) may
  be `'0'`-`'9'` (positive) or the positive overpunch `'A'`-`'I'` (+1 to +9);
- everything else is rejected, including the negative and zero overpunches
  `'{'`, `'}'`, `'J'`-`'R'` and Micro Focus `'p'`-`'y'`. The lenient decode reads
  the sign from an EBCDIC zone, so it rejects `'{'`, `'}'` and `'J'`-`'O'` and
  reads `'P'`-`'R'` and `'p'`-`'y'` as positive; strict refuses those bytes
  rather than return a value with the wrong sign.

Strict accepts only bytes the lenient decode also accepts, and decodes them to
the same value. This **accepts input the previous release rejected** — only
with `StrictOverpunch` set and an ASCII-family code page. EBCDIC files, and
every decode without `StrictOverpunch`, are unchanged. `SIGN SEPARATE` fields
are unchanged under either code page: strict does not apply to them, and the
separate sign byte is read as EBCDIC `'+'` (`0x4E`) / `'-'` (`0x60`).

### Added

- `decode.Charset` (`decode.EBCDIC`, `decode.ASCII`) and
  `decode.DecodeZonedCharset(raw, signed, signLeading, strict, cs)`. With
  `EBCDIC`, or without strict, it is exactly `DecodeZonedStrict`.
  `DecodeZoned` and `DecodeZonedStrict` are unchanged.
- `(*encoding.Decoder).IsASCII`, which reports an ASCII-family code page.
- `FuzzZonedCharset`: strict ASCII accepts a subset of the lenient decode and
  never a different value; EBCDIC is `DecodeZonedStrict`.

## v1.1.0

A minor release, because it raises the Go floor: **v1.1.0 requires Go 1.26.8**
(v1.0.x required 1.22). `STABILITY.md` says dropping a toolchain takes a minor
release and a note; this is both. Callers on Go 1.22 through 1.26.7 stay on
v1.0.3. No exported identifier was added, removed or changed.

### Dependencies — the known issue in v1.0.2 is fixed

`golang.org/x/text` v0.22.0 → v0.44.0. v1.0.2 held it at v0.22.0 to keep the Go
1.22 floor and carried `GO-2026-5970` (in every x/text below v0.39.0) as a known
issue it could not reach; with the floor raised the fix can be taken, and
`govulncheck` now reports no vulnerabilities at all. The data-compatibility
rule was verified, not assumed: `CodePage037`, `CodePage1047`, `CodePage1140`,
`ISO8859_1` and `Windows1252` decoded and re-encoded across all 256 byte values
hash identically under both versions, so no decoded value can change.

### Correctness — framing that produced a record which looked like data

These reject or re-report input the previous release accepted, and only input
that was malformed. Affected formats: variable-blocked (BDW/RDW) and spanned
records read through `reader`. Fixed-length and unblocked input is unaffected.

- **A segment longer than its block is an error.** An RDW claiming more bytes
  than its block holds was read anyway: the reader consumed the next block's
  BDW and records as this record's payload, so one record was assembled from
  two blocks. The error names the two lengths that disagree.
- **Only a middle or last segment may continue a spanned record.** A "first"
  or "complete" segment arriving mid-record was appended to it, merging two
  logical records into one. It is now refused.
- **A block that ends early is truncation, not end of file.** A BDW promising
  more bytes than the input holds returned plain `io.EOF`, which every caller
  reads as a clean end; the same truncation one field later returned
  `io.ErrUnexpectedEOF`. Both now return `io.ErrUnexpectedEOF`. **Caller
  change:** code that treated `io.EOF` from such a file as success now sees an
  error, which is what a transfer cut short in the middle of a block is.

Regression tests: `reader/truncation_test.go` and the framing cases in
`reader/`. `FuzzFraming` now carries a reference parser as an oracle and found
both framing bugs from scratch (in 0.15 s and 0.33 s) with the fixes reverted.

### Performance

`DecodePacked` and `DecodeZonedStrict` accumulate fields of 18 digits or fewer
(almost every COMP-3 and zoned field) in an `int64` and build one `big.Int` at
the end, instead of two `big.Int` operations and an allocation per digit. In
artio-ingest's mainframe unload this made the decoder 6.8 times faster. Values
are unchanged: the fast path is checked against the reference algorithm on
random inputs, including every sign nibble and the invalid ones.

### Project

`SECURITY.md`, a CI gate (`ci/check.sh`) that runs vet, tests, race and the
fuzz seed corpora without modifying the tree, and the release documents now
name the module's one dependency.

## v1.0.3

A patch release with one correction that rejects input v1.0.2 accepted.

### Correctness — a digit in the sign position is a framing error

`DecodePacked` treated any trailing nibble other than B or D as positive, so a
mis-framed record (an offset shift, a wrong record length) decoded into
plausible values and the pipeline carried on. A digit (0-9) in the sign
position is now an error; A, C, E and F stay positive, B and D negative.
Unsigned packed decoding still ignores the nibble. Affected format: signed
packed decimal (COMP-3). Regression cases are in `decode/decode_test.go`.

### Tests

The copybook parser is fuzzed (`FuzzParse`): arbitrary input yields a tree or
an error, never a panic, and successful parses are pushed through layout as
callers do.

## v1.0.2

A patch release, and a single fix: view selection could not work at all for the
ordinary shape of a multi-view copybook. No feature, no API change, no new
option. `go get -u` is the whole upgrade.

### Correctness — the segment discriminator was only ever looked for at the top

`SegmentField` was resolved among the direct children of the `01` alone. A
record-type code is normally a level below that, inside the group of fields
common to every view:

    01  SUMMARY-REC.
        02  COMMON-SUMMARY-REC.
            05  COM-RECORD-TYPE-CODE  PIC X(03).
        02  DHS-SUMMARY               PIC X(967).
        02  TAS-SUMMARY REDEFINES DHS-SUMMARY. ...

The field was not found, `readSegID` returned `""`, no entry in
`RedefineSegmentIdMap` ever matched, and every redefine view was decoded over
every record — so a text field in the live view was read as a zoned number by a
view that was not live, and the file failed with `invalid zoned digit nibble`
naming a field belonging to the wrong view. Selecting a view was impossible for
this shape of copybook, which is the common one.

The search now walks the whole record, breadth-first so the shallowest match
wins. It does not descend into a redefine view (which view is live is what the
discriminator decides) or an OCCURS table (a repeated field has one offset per
element), so neither can supply a discriminator.

Resolving a nested field also required fixing the offset it is read at:
`Node.Offset` is relative to the parent item and equals the record offset only
for a direct child of the `01`. The lookup now returns the record offset
alongside the node. `RecordSelector.Field` is resolved the same way and may now
name a nested field too; its "not a top-level field of any layout" error is
correspondingly now "not a field of any layout".

*Affected formats:* copybooks whose `segment_field` / `RecordSelector.Field` is
not a direct child of the `01`. *Action:* none — configurations that worked
before are unaffected, and ones that could not work now do.

## v1.0.1

A patch release. Everything here fixes a defect present in v1.0.0 — no feature,
no API change, no new option. `go get -u` is the whole upgrade.

### Correctness — copybook layouts that were silently wrong

Two malformed copybook forms parsed without error and produced a layout that did
not match the record on tape. Both are now refused. Under `STABILITY.md` these
qualify as bug fixes that "reject input that was previously accepted only because
it was malformed, ambiguous, unsafe, or decoded contrary to the documented
mainframe format", and as the "silent record-boundary loss" the policy treats as
a correctness defect.

Patch is the right level despite the new rejections. The data-compatibility rule
it has to satisfy — "for a fixed input byte sequence … patch and minor releases
must produce equivalent decoded values" — is met: no copybook that produced a
correct layout in v1.0.0 produces a different one now. The only inputs whose
behaviour changes are the ones v1.0.0 decoded wrongly.

- **A PICTURE split by a space is rejected.** `PIC X (05)` was sized from the
  bare symbol, with the orphaned `(05)` discarded — the item became one byte
  instead of five and every field after it in the record shifted by four, with no
  error. A COBOL PICTURE character-string may not contain spaces, so a compiler
  rejects this too.

  *Affected formats:* any copybook containing a space between a PICTURE symbol
  and its repeat count. *Action:* write `PIC X(5)`. Layouts that were already
  correct are unchanged; no valid copybook is affected.

- **A copybook with no 01 level is rejected.** A member that begins at 05 is a
  fragment, meant to be `COPY`d inside an 01 in the program; standing alone it
  has no record boundary. `ParseAll` used to return each top-level entry as a
  separate record, so a caller taking `roots[0]` decoded the first *field* as if
  it were the whole record and silently dropped the rest. `Parse` reported this
  as "declares N record layouts" and named fields as though they were records.

  *Affected formats:* fragment copybooks with no 01/77 entry. *Action:* wrap the
  fragment in an 01 record before parsing. Copybooks with one or more 01 records,
  and standalone 77 items, are unchanged.

### Errors — unresolved includes

`COPY` and `EXEC SQL INCLUDE` name text this parser never sees. Both already
failed, but with `expected level number, got "COPY"`, which did not say why or
what to do. They now report that the include is unresolved and that the text must
be expanded first. Ignoring the statement is not an option: the included fields
would be missing from the layout and every offset after them would shift.

These remain errors rather than features. Resolving an include needs a copy
library or DCLGEN path, which is a new API surface; it is not part of this
release.

### Tests

- `copybook/malformed_test.go` — regression fixtures for each rejection above.

### Dependencies

`golang.org/x/text` v0.19.0 → v0.22.0. The only direct dependency, and only
`encoding/charmap` is imported.

v0.22.0 rather than the current v0.40.0 because v0.23.0 raised the module's `go`
directive to 1.23, and every release since requires more (v0.40.0 wants 1.25).
Taking any of them would drop the Go 1.22 floor this module commits to, which
`STABILITY.md` says "requires a minor release and release note" — not something
a patch may do. v0.22.0 is the last release that still declares `go 1.18`.

The data-compatibility rule was verified rather than assumed: the five code-page
tables this module uses (`CodePage037`, `CodePage1047`, `CodePage1140`,
`ISO8859_1`, `Windows1252`) were decoded and re-encoded across all 256 byte
values under both versions and hash identically, so no decoded value can change.
The conformance oracle passes unchanged.

**Known issue, not fixed here.** `GO-2026-5970` (infinite loop on invalid input
in `golang.org/x/text`) is present in every version below v0.39.0, including
v0.22.0. It is not reachable from this module — `govulncheck` reports 0 affected
symbols, because the defect is outside `encoding/charmap`. Fixing it means
v0.39.0, which requires Go 1.25 and so drops three Go release families. That is a
v1.1.0 decision, and it should be made deliberately rather than carried in on a
patch.

### Notes

No exported identifier was added, removed or changed. Copybooks that produced a
correct layout before produce a byte-identical layout now.
