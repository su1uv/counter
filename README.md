# counter

Counter is a Go service. A store manager asks a question in Spanish or English, and an agent answers by calling typed SQL tools over sales, inventory and cash-register data, and by retrieving passages from operating manuals and SAT CFDI guides, with citations. This repository currently holds the foundation (config, HTTP server, Postgres, migrations and typed queries) and a provider-neutral LLM interface (`internal/llm`) with Gemini and Claude adapters.

## Documentation

- [Setup](docs/setup.md) covers prerequisites, environment variables, and the local quickstart.
- [Seed data](docs/seed.md) covers Joyería Aurora, the patterns in the data, and the planted anomalies with the SQL that proves them.
- [Operations](docs/operations.md) covers deploy order, tests, and generated code.
