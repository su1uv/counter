# Counter

Counter is a Go service. A store manager asks, in Spanish or English, a question such as "¿Por qué bajó el margen en la tienda Centro esta semana?" An agent answers by calling typed SQL tools over sales, inventory, cash-register, and customer invoice data, and by retrieving passages from operating manuals and public SAT CFDI guides. Answers include citations.

## How work is done

- Do not assume. If a task is unclear, ask before starting.
- Every feature, bug, chore, or other activity that changes code starts with a plan. Split a complex activity into phases. One subagent writes each phase plan. Implementation starts only after Emilio approves that plan, and a different subagent implements it.
- Emilio specifies the model and the effort for every plan and every implementation. Do not choose them.
- Each plan or phase is a sequence of steps. Each step is one atomic, self-explanatory commit. Write simple, readable, maintainable code. Simplicity over ingenuity.
- Commit messages are short and use one of these prefixes: `feat:`, `chore:`, `bug:`, `misc:`, `docs:`.
- Use test-driven development. Aim for 100% coverage when that is meaningful. Prefer table-driven tests when they fit.
- Before asking to push, run the checks CI runs: `golangci-lint run ./...` (v2.15.0), `go mod tidy -diff`, `make sqlc-check`, and `make test-integration`.
- When a task is finished, create a new local branch and commit the work there. Then stop. Ask Emilio before pushing, and before opening a draft pull request into `main`.
- Never push to `main`, and never push to a branch that runs an automated pipeline, such as staging or pre-prod.
- When a task finishes, reread this file. If it should change, show the proposed edit and wait for Emilio's explicit approval before changing it.

## PR bots

Two skills in `.claude/skills/` check a PR before it is merged into `main`. If the current branch does not have them yet, say so and continue.

- `go-pr-review`: reviews the code as a senior Go developer and posts a short review with a verdict.
- `qa-bot`: runs the service at the PR commit, tests the new behavior with hurl, and posts a pass/fail report. It applies only when the PR changes something visible over HTTP.

After opening a draft PR, decide which of them apply. Tell Emilio which ones and why, then ask to run them. Wait for his explicit OK every time: an OK covers only the named skills, on that PR, for one run, including posting the result. Run them again after new commits only with a new OK.

The bots only report. Fixing what they find follows the normal process: a plan, then Emilio's approval.

## Follow-ups

A follow-up is added only after Emilio's explicit approval. This section stays within 60 lines.

Do these before building the agent loop on `internal/llm/gemini` (PR #11):

- Add a total time limit to `Provider.Generate`. The SDK waits for Google's `Retry-After` before each of its 4 retries, with no cap, so without a context deadline an overloaded model can block a call for minutes. Test it with a server that sends `Retry-After`.
- Define what happens when a cut-off reply (`StopMaxTokens`) contains a tool call. Today the call stays in the message, and a caller that runs tools only on `StopToolUse` would leave it without a result. Add the case to `TestFromInteraction`.
- Claude adapter (PR #13): fail at once when `Retry-After` is longer than the time left. Today the call waits the full 5 minutes for a retry that can't happen.
