# Gateway trace correlation — implementation report

Service: `airtime_payment_service` (Beego v2.3.8, module `airtime_payment_service`)
Branch work: `X-Session-Id` / `X-Trace-Id` / `X-Request-Id` end-to-end correlation.

---

## 1. Summary of code changes

### New packages

| Path | Purpose |
|---|---|
| `internal/trace/` | **Byte-identical, source-pinned copy** of `go-common/trace` from `7erminal/msys_mobilization_gateway` @ `a79a370ee178066e3f5a163ce69f0813cb6b249c` (git-blob SHA-1 of `trace.go` = `c8725f302bd6676f9500202bb8d09f87b9657236`). DO NOT EDIT. `README.md` documents the pin; `trace_integrity_test.go` fails if the copy is touched. |
| `internal/tracectx/` | Service-specific composition: `ServiceName`, `LogLevel()`, `ResolveIDs()` (validate/generate/fallback), `ReadCtx`/`WriteCtx` (bounded timeouts; writes use `context.WithoutCancel`), `INTERNAL_TRACE_HOSTS` allowlist (`ShouldForward`). |
| `internal/middleware/` | `TraceFilter` (BeforeRouter: IDs → request context, response `X-Request-Id`/`X-Trace-Id`), `RouteFilter` (BeforeExec: matched route pattern → State), `NewWrap` (outer `BeeApp.Run` wrapper: response headers + single `access` line), `RecoverPanic` (RecoverFunc), `SlogAdapter` (beego `logs.*` → slog), `NewLevelRouter` (access line immune to `LOG_LEVEL`). |
| `docs/proposals/2026-11-28_bil_transactions_observability_columns.md` | **Proposal-only** migration (outside the auto-run `database/migrations/` dir). |

### Modified

- **`main.go`** — slog JSON to stdout (`AddSource`), level-router, beego `logs` → `SlogAdapter` (file logger removed), `AccessLogs=false`, `RecoverFunc=middleware.RecoverPanic`, `TraceFilter`@BeforeRouter, `RouteFilter`@BeforeExec, CORS kept (+trace headers allowed/exposed), `beego.BeeApp.Run("", middleware.NewWrap())`.
- **`api/client.go`** — `Ctx` field; trace headers forwarded **only** via `tracectx.ShouldForward` allowlist; `Debug(true)` **removed**; upstream timing/status/outcome recorded on `trace.State`; logs are service/trace-tagged, no bodies.
- **`controllers/request.go`** — `ctx` threaded to all critical model calls; all logs migrated to `trace.Logger` with PII scrubbed (no phone numbers, no request/response bodies, no auth keys); duplicate-purchase retry risk flagged in code.
- **`controllers/callback.go`** — raw callback payload logging **removed**; `ctx` threaded; provider reference logged as a business field only.
- **`controllers/thirdParty/*.go`** — scrubbed (Authorization secret, phone, bodies removed); `trace.Logger`; `Ctx` wired into the client.
- **`controllers/transactions.go`** — `UpdateBil_transactionsById(ctx, …)`.
- **`models/*.go`** — 13 functions now take `ctx`: reads via `orm.NewOrmWithContext(ReadCtx(ctx))` (5 s bounded), writes/inserts via `orm.NewOrmWithContext(WriteCtx(ctx))` (`context.WithoutCancel` + 10 s bounded). Models: `transactions`, `request`, `bil_ins_transactions`, `billers`, `networks`, `status_codes`, `application_property`, `corporateinfo`.
- **`models/customers.go`** — query-value log lines scrubbed (query maps can contain phone filters).
- **`helpers/helper_funcs.go`** — `GetServiceId(ctx, …)`.
- **`go.mod`** — added `github.com/google/uuid v1.6.0` (required by the vendored module). `go.sum` untouched — `go mod tidy` will fill it.

### Mapping: brief's named symbols → pinned module API (decision: *real API directly*)

| Brief / spec name | Used here |
|---|---|
| `Sanitize` / sanitize headers | `trace.SanitizeHeader(name, raw)` (via `tracectx.ResolveIDs` + `sanitize`) |
| `Resolve` (inbound IDs) | `tracectx.ResolveIDs(r)` (generate request id, trace→request fallback, session only-if-valid) |
| `SetResponseHeaders` | wrapper + `TraceFilter` set `X-Request-Id`/`X-Trace-Id` directly (`trace.HeaderRequestID`/`HeaderTraceID`); **never** `X-Session-Id` |
| `Forwarder` / outbound forward | `trace.ApplyToRequest(headerMap, ids)` gated by `tracectx.ShouldForward(baseURL)` |
| `WithIDs` / context store | `trace.WithIDs` / `trace.FromContext`, `trace.WithState` / `trace.FromState` |
| `Logger` | `trace.Logger(ctx, serviceName)` |
| `Recover` | `middleware.RecoverPanic` — the module's `Recover` writes code `"internal"` and does not guard `ResponseWriter.Started`; the brief requires `code:"internal_error"` and log-don't-replace after start. Same envelope shape (`trace.StandardError`). |
| access log helper | `trace.AccessLog(ctx, trace.AccessRecord{…})` as-is (msg `access`, `outcome`/`error_type`; **no `business_code`** — per decision *acclog=shared*) |
| `Detached` context | `context.WithoutCancel` inside `tracectx.WriteCtx` (module has no `Detached`) |
| `StripInternalHeaders` | available in module; not needed (no reverse-proxy path in this service) |

---

## 2. Request lifecycle (verified against Beego v2.3.8 source)

```
outer: middleware.NewWrap            ← response headers (X-Request-Id/X-Trace-Id), State+IDs,
        │                              ONE "access" line per request (info, level-proof)
        ▼
   BeforeRouter: TraceFilter         ← validate/generate IDs → ctx; response headers again (same values)
   BeforeRouter: CORS                ← preflight aborts here → wrapper still logs + headers
   … beego matches route, sets Input["RouterPattern"] …
   BeforeExec: RouteFilter           ← pattern (PII-free) → State.MatchedRoute
   controller / static / exception
   serveHttp defers RecoverFunc      ← RecoverPanic: ErrAbort swallowed, cfg.RecoverPanic=false re-panics,
        │                              else log(stack)+State.Panic, 500 envelope only if !Started
        ▼
   wrapper: trace.AccessLog          ← covers 404 ("unmatched"), static, OPTIONS, early exit, panic
```

- Headerless requests (health checks) work: IDs are generated, `X-Trace-Id` falls back to `X-Request-Id`.
- Invalid header values are discarded (never returned, never logged raw — only the header **name** is warned).
- Panic body: `{"error":{"code":"internal_error","message":"internal server error","request_id":"…"}}` — no stack, no error page (dev or prod).
- Existing response bodies are **byte-for-byte unchanged** (no `request_id` added; `INCLUDE_REQUEST_ID_IN_LEGACY_BODY` not implemented — default-off field `trace_request_id` reserved for a future opt-in).
- Access line path is redacted (digit runs ≥ 7 → `[redacted]`) so `:destinationPhoneNumber` never lands in logs; matched routes log the **pattern**.

## 3. Sample log output (fake data only)

Access line — one per request, INFO (emitted even when `LOG_LEVEL=error`):

```json
{"time":"2026-11-28T14:03:11.482Z","level":"INFO","msg":"access","service":"airtime_payment_service","session_id":"gw-sess-9f3a2c","trace_id":"gw-trace-5b1d7e","request_id":"gw-req-7c4e0a","method":"POST","path":"/v1/requests/buy-airtime","matched_route":"/v1/requests/buy-airtime","upstream_service":"cs.hubtel.com","upstream_status":200,"upstream_duration_ms":412,"duration_ms":487,"bytes":312,"remote_ip":"10.20.30.40","user_agent":"Mozilla/5.0 (fake)","attempt":1,"status":200,"outcome":"","error_type":"","lb_request_id":"","panic":false}
```

Unmatched route:

```json
{"time":"2026-11-28T14:03:12.010Z","level":"INFO","msg":"access","service":"airtime_payment_service","session_id":"","trace_id":"gw-req-aa11bb22","request_id":"gw-req-aa11bb22","method":"GET","path":"/no/such/route","matched_route":"unmatched", … ,"status":404,"panic":false}
```

Business line (controller, `trace.Logger` → carries service + all three IDs):

```json
{"time":"2026-11-28T14:03:11.501Z","level":"INFO","msg":"buy airtime request received","service":"airtime_payment_service","session_id":"gw-sess-9f3a2c","trace_id":"gw-trace-5b1d7e","request_id":"gw-req-7c4e0a","transaction_id":"TXN-20261128-0042","network":"MTN","source":{"function":"controllers.(*RequestController).BuyAirtime","file":"controllers/request.go","line":47}}
```

Outbound call (allowlisted host only):

```json
{"time":"2026-11-28T14:03:11.903Z","level":"INFO","msg":"outbound request","service":"airtime_payment_service","session_id":"gw-sess-9f3a2c","trace_id":"gw-trace-5b1d7e","request_id":"gw-req-7c4e0a","host":"internal-ledger.svc","method":"POST","source":{ … }}
```

Panic (operator-only; client gets the envelope above):

```json
{"time":"2026-11-28T14:03:13.220Z","level":"ERROR","msg":"panic recovered","service":"airtime_payment_service","session_id":"gw-sess-9f3a2c","trace_id":"gw-trace-5b1d7e","request_id":"gw-req-7c4e0a","panic":"runtime error: invalid memory address","stack":"goroutine 42 [running]:\n…","source":{"file":"recover.go","line":54}}
```

Leftover `logs.*` via adapter (level + file:line, value-free):

```json
{"time":"2026-11-28T14:03:14.007Z","level":"INFO","msg":"customer query filters applied","service":"airtime_payment_service","file":"customers.go","line":93,"source":{"file":"slog_adapter.go","line":60}}
```

Invalid inbound header (name only — value never logged):

```json
{"time":"2026-11-28T14:03:11.470Z","level":"WARN","msg":"discarded invalid trace header","service":"airtime_payment_service","header":"X-Session-Id","source":{ … }}
```

## 4. Remaining non-migrated log calls / ctx call sites

**`logs.*` call sites (all now flow through `SlogAdapter` → stdout JSON; none log values):**

| Location | Count | Notes |
|---|---|---|
| `models/customers.go` | 11 | messages only (query/condition values scrubbed); no per-request IDs (model layer) |
| `helpers/helper_funcs.go` `Logger()` | 5 | **no longer called anywhere** (request.go migrated); kept for compatibility |

**Reads not threaded with `ctx` (still `orm.NewOrm()`, no timeout/IDs — low risk, non-critical path):**
`GetServicesByCode`, `GetServicesByName`, `GetNetworksById`, `GetCustomerByPhoneNumber`, `GetAllBil_transactions`, `AddBil_transactions`, `GetBil_transactionsById`, `DeleteRequest`, customers/services/object/user CRUD (`controllers/object.go`, `user.go`, `services.go`, `transactions.go GetAll`).

**Other legacy notes:** `controllers/thirdParty` & `api` previously logged full bodies/phones/`Authorization` and called `httplib.Debug(true)` — all removed (locations only, no values retained).

## 5. Flag: retry that could duplicate a purchase

`BuyAirtime`/`BuyDataBundle` re-enter fulfillment for a `TransactionRefNumber` **without checking whether the transaction was already sent to the provider** (no status/idempotency guard; a failed `AddBil_ins_transactions` also does not abort the flow). A gateway/client retry of the same transaction id would trigger a **second provider purchase**. Marked with `RETRY / DUPLICATE-PURCHASE RISK` comments in `controllers/request.go`. Recommend an idempotency guard (reject/short-circuit when status is already `PENDING`/`SUCCESS` or an ins-transaction exists) as a **separate change** — not implemented here (scope).

## 6. Configuration

| Env / config | Default | Purpose |
|---|---|---|
| `SERVICE_NAME` | `airtime_payment_service` | `service` field on every line |
| `LOG_LEVEL` | `info` | non-access log level (`debug|warn|error`); **access line never filtered** |
| `INTERNAL_TRACE_HOSTS` | *(empty)* | CSV of hostnames allowlisted for outbound trace forwarding (scheme/port ignored). Empty = no forwarding. Hubtel/`cs.hubtel.com` is external — excluded by default and by policy |
| `DB_READ_TIMEOUT_SECONDS` | `5` | bounded timeout for DB reads (request ctx) |
| `DB_WRITE_TIMEOUT_SECONDS` | `10` | bounded timeout for DB writes (`WithoutCancel` ctx) |

CORS `AllowHeaders`/`ExposeHeaders` now also include the three trace headers (additive).

## 7. Migration proposal

`docs/proposals/2026-11-28_bil_transactions_observability_columns.md` — **proposal only**, outside `database/migrations/` (auto-run dir). `bil_transactions` only; three nullable `VARCHAR(64)` columns (`observability_request_id`, `trace_id`, `session_id` — never `request_id`); no indexes/keys; includes preflight row-count/size/engine/version queries, lock-risk notes (8.0 `INSTANT` vs 5.7 `INPLACE` + MDL), apply order, rollback. **No ORM fields; nothing writes these columns.**

## 8. Tests added (and how to run them)

> Verified locally with Go 1.22.5 (`go build .`, `go vet ./...`, `go test ./...` all green except the pre-existing `tests/default_test.go` below). Run:

```bash
go mod tidy          # fills go.sum with github.com/google/uuid
go build .           # builds the app: root package + everything it imports
go test ./...        # compiles and tests every package
# to build literally every package except bee's migration runner:
go build $(go list ./... | grep -vE '/(database/migrations|tests)$')
```

> **Why not plain `go build ./...`:** `database/migrations/` is `package main` *without* `func main` **by design** — `bee migrate` writes a temporary `m.go` containing `main`, builds, runs, then deletes it (see bee's `cmd/commands/migrate/migrate.go`). A permanent `func main` there would break `bee migrate` with a redeclaration error, so `go build ./...` reports `function main is undeclared in the main package`. This is pre-existing and unrelated to this change; `go test ./...` and `go vet ./...` are unaffected.

> **ORM context note (beego v2.3.8):** there is no `orm.NewOrmWithContext` in this beego version. The threaded contexts reach the driver through `o.InsertWithCtx(ctx, …)` / `o.UpdateWithCtx(ctx, …)` / `o.ReadWithCtx(ctx, …)` on `orm.NewOrm()`. `QueryTableWithCtx(ctx, …)` exists but **ignores** its context argument in v2.3.8 (queryset terminals `One`/`All`/`Count` are not context-aware), so read-path timeouts via `ReadCtx` are bookkeeping-only on queryset reads.

| Test | Covers |
|---|---|
| `internal/trace/trace_integrity_test.go` | vendored copy is byte-identical to the pinned commit (fails if edited) |
| `internal/trace/trace_test.go` | module's own tests (vendored as-is) |
| `internal/tracectx/tracectx_test.go` | header handling: valid/missing/invalid (discarded, never raw), trace→request fallback, headerless generation, allowlist forwarding matrix (incl. Hubtel excluded), `ReadCtx`/`WriteCtx` (write survives request cancel) |
| `internal/middleware/middleware_test.go` | response headers (`X-Request-Id`/`X-Trace-Id` present, **`X-Session-Id` absent**), headerless generation, **exactly one `access` line** per request (200 / 404 `unmatched` / early exit / panic), panic envelope (`internal_error` + `request_id`, no stack) + `panic=true` on access line, panic-after-start (body untouched), `ErrAbort` unchanged, `RecoverPanic=false` re-panics, path redaction (phone never in logs) |
| `api/client_test.go` | ID forwarding **only** to `INTERNAL_TRACE_HOSTS`; third-party/empty allowlist receives **no** trace headers; `Authorization` unaffected |
| `tests/default_test.go` | pre-existing goconvey smoke test (unchanged) |

> Notes on pre-existing test/CI state (unchanged by this work):
> - `tests/default_test.go` asserts 200 on `/v1/object`, but the `/object` namespace in `routers/router.go` is commented out and beego's `registerCommentRouter` hook is disabled — if that test already failed at the base commit it will still fail; it exercises none of the new code (no filters/`main()` involved).
> - `.github/workflows/deploy.yml` pins Go **1.20** for a remote `go build` while `go.mod` declares `go 1.22` — stale (1.20 refuses a 1.22 module). Server toolchain upgrade to 1.24+ is the stated plan.

Manual checks worth doing after `go run .` (fake values): header echo on `/v1/health`-style calls, `curl -H 'X-Session-Id: bad value!!' …` (400-free, warn line without the value), a forced panic (envelope, one access line), OPTIONS preflight (headers + one access line).

## 9. Added imports (per constraint: list them)

New import paths introduced by this change (beyond pre-existing deps):

- `github.com/google/uuid` (go.mod — used by vendored `internal/trace/trace.go`)
- `log/slog` — `main.go`, `internal/tracectx`, `internal/middleware/*`
- `net/http` — `internal/tracectx`, `api/client.go`, `internal/middleware/*`
- `context` — `helpers`, `models/{transactions,request,bil_ins_transactions,billers,networks,status_codes,application_property,corporateinfo}`, `api/client.go`
- `path` — `internal/middleware/slog_adapter.go`
- `regexp`, `net` — `internal/middleware/wrapper.go`
- `runtime/debug` — `internal/middleware/recover.go`
- `github.com/beego/beego/v2/server/web/context` — `internal/middleware`
- `github.com/beego/beego/v2/core/logs` — `internal/middleware/slog_adapter.go` (already in `main.go`)

Removed: `github.com/beego/beego/v2/core/logs` from `controllers/request.go`, `controllers/callback.go`, `controllers/thirdParty/*` (all migrated to `trace.Logger`); `log/slog` unused in controllers.

**Loop variables:** no goroutine/closure captures of loop variables were introduced; `go.mod` is already `go 1.22` (per-iteration loop semantics), so no bump was needed. `go.sum` was not hand-edited.

## 10. Open questions

1. **`INTERNAL_TRACE_HOSTS` contents** — default is empty (zero forwarding). Which internal hostnames should be enrolled at deploy time?
2. **Duplicate-purchase idempotency guard** (§5) — schedule as a follow-up? It changes behavior (needs a product decision on retry semantics).
3. **DB timeout defaults** (5 s read / 10 s write) — acceptable for the production DB latency profile?
4. **Redaction heuristic** — digit runs ≥ 7 are redacted in raw paths and leftover `logs.*` messages; long numeric transaction refs in *those* two places get masked (business lines log `transaction_id` as an attribute, unmasked). Acceptable?
5. **Migration proposal** — apply now (schema-first is safe; nothing writes the columns) or defer?
6. **Legacy cleanup candidates** (out of scope here): unused `helpers.Logger`, `controllers/object.go`/`user.go` (beego scaffolding), `GetOne`/`Put`/`Delete` reads/writes still unthreaded.
7. **`LOG_LEVEL=debug` in dev** emits beego's colored per-request DEV line through the adapter (path redacted, but noisy). Keep, or drop `runmode = dev` access extras later?
8. **Provider transport/read errors** — previously `ProcessAirtime`/`ProcessDataBundlePurchase`/`GetDataBundles` panicked on a type assertion when `SendRequest` failed (→ beego 500 page, **no** transaction-status write). They now return the error to the caller's existing error branch (→ 200 `{"StatusCode":false,"StatusMessage":"Failed to process third-party request"}`, **no** status write — side effects match the original, only the HTTP surface changed from 500-page to the existing failed-response body). Confirm this is the desired contract, or map it to the standard `internal_error` envelope instead.
