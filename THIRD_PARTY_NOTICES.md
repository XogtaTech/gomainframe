# Third-party notices

gomainframe is a clean-room implementation and carries no vendored source.
It has one dependency.

## Direct dependencies

| Module | Version | Licence |
|---|---|---|
| `golang.org/x/text` | v0.44.0 | BSD-3-Clause |

`golang.org/x/text` is used for its `encoding/charmap` tables when decoding
single-byte code pages. Copyright 2009 The Go Authors. The full licence text
travels with the module and is reproduced at
https://cs.opensource.google/go/x/text/+/master:LICENSE.

## Reference data

EBCDIC code-page mappings are derived from authoritative, permissively
licensed references: the `golang.org/x/text` charmaps, the Compart
character-set tables (https://www.compart.com/en/unicode/charsets), and ICU
`.ucm` mapping files under the Unicode licence. Character mappings are
factual data; no code was taken.

## Test inputs

A few test inputs reproduce short excerpts from third-party mainframe test
corpora, so that the parser and decoders are checked against data they did not
write:

- `decode/explicitpoint_test.go` uses two byte sequences taken verbatim from
  Cobrix (https://github.com/AbsaOSS/cobrix), Copyright ABSA Group Limited,
  licensed under the Apache License, Version 2.0.
- `copybook/realworld_test.go` uses one- to four-line copybook fragments
  modelled on copybooks in Cobrix's test corpus and in AWS
  mainframe-data-utilities (https://github.com/aws-samples/mainframe-data-utilities),
  Copyright Amazon.com, Inc. or its affiliates, licensed under the Apache
  License, Version 2.0.

Neither is shipped in the library; both are test files. The Apache License,
Version 2.0 text is in `LICENSE`.

## What this file is not

A transitive dependency audit. `golang.org/x/text` brings nothing else, so
for this module the direct list and the full list are the same — a claim that
stops being true the moment a second dependency is added, which is why
`ci/oss-release-gate.sh` checks that every direct dependency is named here.
