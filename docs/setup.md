# Setup

## Prerequisites

- Go 1.27.4
- Docker with Compose (`pgvector/pgvector:pg18-trixie`)
- goose v3.27.3 CLI (only to create migration files)
- sqlc v1.31.1 CLI (only to regenerate `internal/store`)
- golangci-lint v2.15.0

## Environment variables

| Variable | Used by | Notes |
| --- | --- | --- |
| `DATABASE_URL` | service, `migrate`, `seed` | required |
| `ADDR` | service | default `:8080` |
| `TEST_DATABASE_URL` | integration tests | tests skip when unset |
| `TEST_GEMINI_API_KEY` | live Gemini test | test skips when unset; billed calls |
| `TEST_GEMINI_MODEL` | live Gemini test | default `gemini-4-hydrogen` |
| `TEST_CLAUDE_API_KEY` | live Claude test | test skips when unset; billed calls |
| `TEST_CLAUDE_MODEL` | live Claude test | default `claude-haiku-5-5` |

See `.env.example`. There is no `.env` loader: `export` the variables. If port 5432 is taken, start Compose with `POSTGRES_PORT=5433` and adjust the URLs.

## Quickstart

```bash
export DATABASE_URL='postgres://counter:counter@localhost:5432/counter?sslmode=disable'
make db-up
make migrate-up
make run
curl localhost:8080/healthz   # liveness, no database
curl localhost:8080/readyz    # readiness, pings the database
```
