# Proposed migration: observability trace columns (PROPOSAL ONLY — not applied)

This file is **proposal only**. Nothing here is executed by the auto-run migration
directory (`database/migrations/`). No code in this service writes to these columns
today (see decision: persistence off). The columns exist purely so an operator can
correlate a specific row with the gateway trace that produced it.

## Target tables
- `bil_transactions` (the payment / transaction record)
- `bil_ins_transactions` (the fulfillment / ins transaction record)

These are the "main transaction tables" where an investigator would look up a
specific row. Reference tables (`customers`, `requests`, `services`, ...) are
intentionally excluded unless a concrete investigation need is raised.

## Columns (nullable VARCHAR(64), no indexes, no key/idempotency changes)
- `observability_request_id VARCHAR(64) NULL`  ← note: `request_id`, not `trace_id`
- `trace_id              VARCHAR(64) NULL`
- `session_id            VARCHAR(64) NULL`

Rationale for the naming:
- `request_id` is reserved by the business schema (`requests.request_id` FK, etc.),
  so the observability copy is named `observability_request_id` to avoid any
  collision or confusion with existing keys.
- No primary key, unique, or foreign-key changes. No idempotency logic is added.

## "created by" vs "last modified by" — recommendation
Recommendation: treat these columns as **"last actor"** (last request that touched
the row), populated on every INSERT and every UPDATE. For post-incident
investigation you almost always want the most recent trace that acted on a row; a
separate "created by" set is redundant for debugging and doubles the columns for no
investigative benefit. If both created-by and last-modified-by are truly required,
that is a follow-up change (add `observability_created_request_id` etc.) — not part
of this proposal.

## Apply order
1. `bil_transactions` (parent) first.
2. `bil_ins_transactions` (child) second.
Order does not affect correctness for nullable adds, but do parent-first to match
FK dependency intuition.

## SQL (MySQL)
```sql
-- 8.0.12+ : INSTANT, metadata-only, negligible lock
ALTER TABLE bil_transactions
  ADD COLUMN observability_request_id VARCHAR(64) NULL,
  ADD COLUMN trace_id              VARCHAR(64) NULL,
  ADD COLUMN session_id            VARCHAR(64) NULL,
  ALGORITHM=INSTANT;

ALTER TABLE bil_ins_transactions
  ADD COLUMN observability_request_id VARCHAR(64) NULL,
  ADD COLUMN trace_id              VARCHAR(64) NULL,
  ADD COLUMN session_id            VARCHAR(64) NULL,
  ALGORITHM=INSTANT;
```

### For MySQL 5.7 (no INSTANT for ADD COLUMN)
Use `ALGORITHM=COPY` inside a maintenance window; the table is rebuilt and write-
locked for the duration of the copy. Estimate the window from the row counts below.

## Engine / version / lock risk (fill in from the live DB before applying)
Run on the target instance:
```sql
SELECT VERSION();
SELECT TABLE_NAME, ENGINE,
       (SELECT COUNT(*) FROM bil_transactions)            AS bil_txn_rows,
       (SELECT COUNT(*) FROM bil_ins_transactions)        AS bil_ins_rows,
       ROUND(((DATA_LENGTH+INDEX_LENGTH)/1024/1024),2)     AS size_mb
FROM information_schema.TABLES
WHERE TABLE_NAME IN ('bil_transactions','bil_ins_transactions');
```
- **MySQL 8.0.12+ (InnoDB):** `ALGORITHM=INSTANT` is metadata-only; no table
  rebuild, near-zero lock. Safe to apply online.
- **MySQL 5.7:** `ADD COLUMN` triggers `ALGORITHM=COPY` (full rebuild) → exclusive
  metadata/table lock for the whole operation. Schedule a maintenance window;
  duration scales with table size from the query above.
- **Space:** three nullable varchar columns add ~3 bytes/nullable bitmap per row
  plus the INSTANT instant-columns BLOB overhead; negligible versus row count.

## Open items before applying
- [ ] Confirm MySQL version on production (INSTANT vs COPY path).
- [ ] Capture row counts / size from the query above.
- [ ] Decide "last actor" (recommended) vs "created + last modified".
- [ ] DBA review / change window approval.
