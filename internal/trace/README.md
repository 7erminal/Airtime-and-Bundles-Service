# Vendored `trace` module (DO NOT EDIT LOCALLY)

This directory is a **byte-identical, source-pinned copy** of the shared tracing
primitive module used by the API gateway.

- **Source repo:** `7erminal/msys_mobilization_gateway`
- **Path in source:** `go-common/trace`
- **Pinned commit:** `a79a370ee178066e3f5a163ce69f0813cb6b249c`
- **Language:** Go 1.22
- **git-blob SHA-1 of `trace.go`:** `c8725f302bd6676f9500202bb8d09f87b9657236`

## Rules
1. **Never edit `trace.go` locally.** Any fix or improvement must be made upstream
   in `msys_mobilization_gateway` and re-copied at a new pinned commit.
2. The `trace_integrity_test.go` recomputes the git-blob SHA-1 of `trace.go` and
   fails if it differs from the pinned value above. This guarantees the copy stays
   byte-identical.
3. To refresh the copy:
   - `gh api repos/7erminal/msys_mobilization_gateway/contents/go-common/trace/trace.go?ref=<new-commit> --jq '.content' | base64 -d > trace.go`
   - Update the SHA and commit reference in this file and in `trace_integrity_test.go`.

## API provided by this module (at the pinned commit)
`SanitizeHeader`, `NewID`, `IsValidID`, `WithIDs`/`FromContext`, `WithState`/`FromState`,
`ApplyToHeader`, `ApplyToRequest`, `Configure`, `ConfigureCapture`, `Logger`, `Recover`,
`StandardError`, `ClassifyError`, `AccessLog`, `StripInternalHeaders`.

Note: there is **no** `Sanitize`, `Resolve`, `SetResponseHeaders`, `Detached`, or queue
helper in this pinned commit. `Detached`-style contexts use `context.WithoutCancel`
(per the service's DB-write rule); outbound forwarding uses `ApplyToRequest`.
