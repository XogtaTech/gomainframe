# gomainframe v1 stability policy

This policy applies beginning with the `v1.0.0` release.

## Compatibility guarantee

Public Go identifiers in `canon`, `copybook`, `db2`, `decode`, `encode`, `encoding`, `lenfield`, `reader`, and `writer` follow semantic import versioning. Releases within v1 will not remove exported identifiers, change function signatures, change documented decoding meaning, or require callers to change valid copybooks and options.

New decoders, formats, fields, options, and error detail may be added compatibly. Bug fixes may reject input that was previously accepted only because it was malformed, ambiguous, unsafe, or decoded contrary to the documented mainframe format. Such changes require a release note and regression fixture.

Deprecated APIs remain available for the rest of v1 and identify their replacement in Go documentation. Any necessary incompatible API change uses a `/v2` module path.

## Data compatibility

For a fixed input byte sequence, copybook/control card, option set, and code-page registration, patch and minor releases must produce equivalent decoded values. Corrections to provably incorrect decoding require an oracle-backed test, release note, and affected-format statement.

The following remain part of the v1 contract:

- Streaming decoders use bounded memory and return errors rather than panic on malformed input.
- `DecodeFile` and `NewDecoder` use the same decoding semantics.
- `EncodeFile` and `NewEncoder` use the same encoding semantics. For a fixed
  row, copybook, option set and code-page registration, patch and minor
  releases write the same bytes; whatever they write decodes, with the same
  options, to the values written.
- An encode option's zero value is the strict choice: a value the field
  cannot hold exactly is an error unless an option says how to lose it.
- Record framing and data-derived lengths are bounded before allocation.
- No cgo or JVM runtime is required.
- The lowercase module identity is `github.com/xogtatech/gomainframe`.

## Supported Go versions

`main` requires Go 1.26 or newer; v1.1.0 through v1.2.0 require Go 1.26.8 or newer, and v1.0.x Go 1.22. Support follows the two most recent stable Go release families where practical; dropping an older toolchain requires a minor release and release note.

## Security and correctness

Security reports are handled privately through `security@xogtatech.com`. A decoder panic, unbounded allocation from untrusted data, silent record-boundary loss, or incorrect numeric sign/value is treated as a correctness or security defect according to impact.