# go-common/trace (pinned copy)

This directory is a **byte-identical, source-pinned copy** of the shared tracing
module from the API gateway repository, used by this service so request tracing
stays consistent with the gateway without taking a network dependency at build time.

- **Source repository:** `github.com/7erminal/msys_mobilization_gateway`
  (module path of the copied package: `github.com/msys/go-common/trace`)
- **Pinned commit:** `a79a370ee178066e3f5a163ce69f0813cb6b249c`
- **Imported via:** a `replace github.com/msys/go-common => ./go-common` directive
  in this repo's root `go.mod`, so the original import path keeps working and the
  real module can replace this copy later by removing the directive.

## Rules (do NOT violate)

1. **Never edit `trace.go` or `trace_test.go` locally.** Any fix belongs in the
   upstream gateway module. `tests/trace_pinning_test.go` intentionally fails if
   either file is modified (it compares a recorded SHA-256).
2. Keep the copy in sync with the upstream commit above. To refresh, re-copy the
   two files from that exact commit and update the hashes in the pinning test.
3. The only files safe to add here are documentation (this README). Do not add
   code, helpers, or tests inside this directory — they would break the pin.

## Verified API (commit a79a370)

Context: `WithIDs`, `FromContext`, `WithState`, `FromState`.
IDs/validation: `SanitizeHeader`, `NewID`, `IsValidID`.
Logging: `Configure`, `ConfigureCapture`, `Logger`.
Outbound: `ApplyToHeader` (http.Header), `ApplyToRequest` (map[string]string).
Errors: `StandardError`, `ErrorBody`, `Recover`.
Hygiene: `StripInternalHeaders`, `ClassifyError`.
Access log: `AccessLog`, `AccessRecord`, `State`.

Note: there is **no** `SetResponseHeaders`, `Resolve`, `Detached`, `Forwarder`,
or queue-helper in this commit. Response-header writing and outbound allow-listing
are implemented locally in `internal/middleware` and `internal/outbound`.
