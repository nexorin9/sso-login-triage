# SSO Login Triage

A single-batch CLI for hospital IT support teams. It turns a day of unified identity authentication audit logs into grouped answer drafts, each with three likely causes, one paste-ready reply, and citations that point back to real source lines.

The product is a Go 1.22 single binary. There is no HTTP service, no listening port, no database, and no message broker.

## Quick start

```bash
go build -o bin/sso-triage ./cmd/sso-triage
go run ./cmd/sso-triage run --audit-dir tests/samples --tickets tests/fixtures --date 2026-11-19 --out ./out
```

The `run` command executes nine stages in order: ingest, normalize, cluster, recall, fuse, rank, slice, answer, and writeback. It produces `answers.md`, `clusters.csv`, `writeback_receipts.json`, `trace.jsonl`, and `model_calls.jsonl` under `out/<batch>/`.

## Commands

| Command | Purpose |
|---------|---------|
| `run` | Run the full pipeline and export the answer pack |
| `reindex` | Rebuild BM25, literal, and recall indexes only |
| `writeback` | Create ITSM tickets for clusters confirmed by a human operator |
| `doctor` | Report unmapped event codes, missed terms, mapping version, and tokenizer degradation |

## Configuration

All credentials come from environment variables. See `.env.example` for the full list. Missing credentials are reported by variable name and provider, never silently skipped. When the model gateway is unreachable, `run` falls back to retrieval-only answers and skips writeback.

## Safety rules

Account identity is the primary key and terminal identity is secondary. Multiple accounts on one terminal are rejected. Security-related symptoms are never merged with password errors. Every cited line must exist in the source file. Writeback requires explicit human confirmation and an idempotency key of `sha256(cluster_id|batch_date)`. Exports use a field whitelist, mask the last IP octet, and reject patient identifiers.

## Verification

```bash
go build ./... && go vet ./... && go test ./...
./scripts/verify_slice.sh
./scripts/verify.sh
```

Chinese documentation, command samples, and real terminal screenshots are in `README.md` and `docs/screenshots/`.

## License

MIT

---

## Follow Us

Scan the QR code to follow our official account for updates and community access:

![Follow Us](qrcode.jpg)