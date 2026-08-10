# Changelog

This project follows the compatibility rules in `STABILITY.md`. Entries that
reject input a previous release accepted are called out explicitly, with the
reason and the change a caller needs to make.

## v1.0.1 (unreleased)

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

### Notes

No exported identifier was added, removed or changed. Copybooks that produced a
correct layout before produce a byte-identical layout now.
