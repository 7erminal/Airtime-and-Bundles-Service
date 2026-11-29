# PROPOSAL — observability correlation columns on `bil_transactions`

**Status: PROPOSAL ONLY — do not apply as part of this change.**

- This file is deliberately **outside** `database/migrations/` (the auto-run
  beego migration directory). Nothing in this repository registers, imports, or
  executes it.
- The application **does not write** these columns. There are no ORM model
  fields for them (`models.Bil_transactions` is unchanged), and no code path
  persists trace IDs to the database — correlation lives in logs only.
- Scope decision: **`bil_transactions` only** (the table under investigation).
  No other tables are touched in this proposal.

## Columns

Nullable, `VARCHAR(64)`, no defaults, **no indexes, no keys, no idempotency
changes**:

| Column | Purpose |
|---|---|
| `observability_request_id` | Gateway `X-Request-Id` (named to avoid any confusion with the existing `request_id` FK column) |
| `trace_id` | Gateway `X-Trace-Id` |
| `session_id` | Gateway `X-Session-Id` |

> **Never** add a column named `request_id` — `bil_transactions.request_id`
> already exists as a foreign key to `requests(request_id)`.

## Proposed SQL (MySQL)

```sql
-- PROPOSAL ONLY — run manually after review, not via database/migrations.
ALTER TABLE `bil_transactions`
  ADD COLUMN `observability_request_id` VARCHAR(64) NULL DEFAULT NULL,
  ADD COLUMN `trace_id`                VARCHAR(64) NULL DEFAULT NULL,
  ADD COLUMN `session_id`              VARCHAR(64) NULL DEFAULT NULL;
```

## Preflight — record row counts / size / engine / version first

```sql
SELECT VERSION() AS mysql_version;

SELECT table_name,
       engine,
       table_rows          AS approx_rows,
       data_length         AS data_bytes,
       index_length        AS index_bytes,
       table_collation
FROM information_schema.tables
WHERE table_schema = DATABASE()
  AND table_name = 'bil_transactions';

-- Exact count (information_schema.table_rows is an estimate for InnoDB):
SELECT COUNT(*) FROM `bil_transactions`;
```

Record these in the change ticket before applying. The statement adds three
nullable columns with no default rewrite of existing rows; storage growth is
≈ `3 × 64 bytes × row_count` worst case (typically far less — values are only
written by a future opt-in writer; today all rows stay `NULL` and use ~0 payload
bytes with nullable storage).

## Engine / version and lock risk

| MySQL version | Algorithm for this ALTER | Lock risk |
|---|---|---|
| 8.0.12+ | `ALGORITHM=INSTANT` (add nullable column at end of table) | Seconds; only a brief metadata lock (MDL) at start and end |
| 5.7 / 5.6 (no INSTANT) | `ALGORITHM=INPLACE`, no table rebuild for a nullable column add | Brief MDL at start/end; **any long-running query on the table can hold MDL and queue the ALTER (and subsequent queries) behind it** |

Mitigations:

1. Apply in a low-traffic window (MDL queue risk is the main hazard on 5.7).
2. Check for long-running queries first:
   `SELECT * FROM information_schema.innodb_trx ORDER BY trx_started;`
   and `SHOW PROCESSLIST;`
3. For very large tables or 24/7 duty cycles, prefer `pt-online-schema-change`
   or `gh-ost` — the statement above is compatible with both.

## Apply order

1. Record preflight numbers (version, engine, rows, size).
2. Apply the single `ALTER TABLE` above (one statement, one table — there is no
   multi-statement ordering to manage).
3. Deploy/rollback of the application code is **independent**: the current code
   never reads or writes these columns, so schema-first or code-first are both
   safe. Recommended: schema first (columns exist, unused).

## Rollback

```sql
ALTER TABLE `bil_transactions`
  DROP COLUMN `observability_request_id`,
  DROP COLUMN `trace_id`,
  DROP COLUMN `session_id`;
```

Safe at any time while no writer exists (all values `NULL`, nothing reads them).
