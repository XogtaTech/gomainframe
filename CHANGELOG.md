# Changelog

This project follows the compatibility rules in `STABILITY.md`. Entries that
reject input a previous release accepted are called out explicitly, with the
reason and the change a caller needs to make.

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
