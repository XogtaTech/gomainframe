# v1.0.0 release gate

The source is ready to tag only after these checks pass in the actual Git checkout:

```bash
go test ./...
go test -race ./...
go vet ./...
go test ./copybook -run '^$' -fuzz '^FuzzParse$' -fuzztime=60s
go test ./decode -run '^$' -fuzz '^FuzzDecoders$' -fuzztime=60s
go test ./decode -run '^$' -fuzz '^FuzzParseEdited$' -fuzztime=60s
go test ./reader -run '^$' -fuzz '^FuzzFraming$' -fuzztime=60s
```

Before tagging:

1. Confirm the module path is exactly `github.com/xogtatech/gomainframe` and no mixed-case imports remain.
2. Review exported APIs and `STABILITY.md` as the v1 compatibility commitment.
3. Verify Apache-2.0 `LICENSE`, `NOTICE`, DCO policy, dependency licenses, and provenance.
4. Generate release notes covering formats, security posture, known exclusions, and supported Go versions.
5. Ensure the conformance oracle and real-world fixture tests pass on Linux, macOS, and Windows where CI supports them.
6. Create and push a signed annotated tag from the approved commit:

```bash
git tag -s v1.0.0 -m "gomainframe v1.0.0"
git push origin v1.0.0
```

7. Verify `go list -m github.com/xogtatech/gomainframe@v1.0.0` resolves the lowercase module and checksum database entry.

A source archive without Git metadata cannot create or prove the release tag.
Do not mark IN-3 complete until the signed tag resolves publicly.