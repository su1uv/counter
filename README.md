# counter

Counter is a Go service. A store manager asks a question in Spanish or English, and an agent answers by calling typed SQL tools over sales, inventory and cash-register data, and by retrieving passages from operating manuals and SAT CFDI guides, with citations. This repository currently holds only the foundation: config, HTTP server, Postgres, migrations and typed queries.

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

## Seed data

`make seed` fills the database with synthetic data for "Joyería Aurora", a fictional jewelry chain: 15 branches, 8 categories, 300 items, employees, sales with lines, payments and returns, the inventory behind them (suppliers, purchase orders and a stock ledger), cash-register shifts, and customer and CFDI invoice records from 2026-05-01 to 2026-10-31. Money is MXN in integer centavos, and shelf prices include 16% IVA. Data values are in Spanish.

```bash
make migrate-up                  # seed never migrates
make seed                        # refuses if the seed tables already have rows
make seed SEED_FLAGS=-reset      # truncates the seed tables, then seeds
make seed SEED=7 SEED_FLAGS=-reset
```

Seeding is deterministic: the same `SEED` (default 1), code, and Go version produce the same rows and the same ids. The window is fixed, not relative to today. With `SEED=1` a full run inserts 78 employees, 82,013 sales, 112,878 sale lines, 85,237 payments, 2,023 returns, 9,491 purchase orders, 160,017 inventory movements, 15 cash registers, 3,615 shifts, 3,959 cash movements, 121 customers and 16,088 invoices in about 29 seconds on a laptop against the Compose Postgres. The `seed` command is separate from the service; the service binary does not import it.

The sales follow patterns an agent can find in SQL:

- **Calendar.** Saturday is the busiest day and Monday the quietest. Stores open 11:00–21:00, busiest around 18:00. Paydays (the 15th and the last day of the month) sell 30% more, and Mother's Day (May 10) is the busiest day of the window.
- **Branch tiers.** `branches.tier` is `large` (3 branches, including Centro), `medium` (7) or `small` (5). Large branches have more traffic, more staff, and sell more gold and watches, so their average ticket is higher.
- **Staff.** Each branch has one manager and 2–5 sellers. Some sellers sell more than others, each has a weekly day off, and a few leave during the window (`employees.terminated_on`, the last day worked) and are replaced.
- **Baskets.** Most sales have one line and one unit. About 10% of lines get 5–20% off, recorded in `sale_lines.discount_cents`. In the planted Centro week, every line is 20% off (see Planted anomalies).
- **Payments.** `sale_payments` is about 60% card, 30% cash and 10% bank transfer. About 5% of sales are split across two methods. Payments of a completed sale add up to its total.
- **Cancellations and returns.** About 1% of sales have `sales.status = 'cancelled'`; they keep their lines but have no payments. About 2% of lines come back within 30 days in `sale_returns` and `sale_return_lines`, which point to the original sale line. Filter on `status = 'completed'` for revenue.

Inventory follows the sales. The simulation runs day by day and branch by branch:

- **Ledger.** `inventory_movements` is the only record of stock. Each row has a signed `quantity`, the item's `unit_cost_cents`, and a `reference` to the source document (sale or return folio, purchase order, transfer or count). `kind` is `opening`, `receipt`, `sale`, `return`, `transfer_in`, `transfer_out` or `adjustment`. Sale, return and receipt rows point to their source line through `sale_line_id`, `sale_return_line_id` or `purchase_order_line_id`. The `stock_levels` view sums the ledger per branch and item.
- **Stock policy.** Each branch stocks every item. Opening stock covers about 30 days of that branch's expected demand, with at least 2 units. The reorder point is about 12 days of demand, with at least 1 unit.
- **Sales.** Every completed sale line takes stock at `sold_at`, and returned units go back on the shelf. Cancelled sales take no stock. When an item is short, the line is swapped for another in-stock item of the same category. If none is left, the line is lost, and a sale with no lines left never happens. Both are rare. Stock never goes negative.
- **Purchasing.** Suppliers deliver directly to branches: `PR01` silver, `PR02` gold 10k and 14k, `PR03` gold 18k, and `PR04` watches. After closing, each branch orders every item at or below its reorder point, up to its maximum, with one `purchase_orders` row per supplier. Orders arrive in full at 10:00, after the supplier's `lead_time_days` plus 0–2 days. Orders that would arrive after the window stay `ordered`.
- **Transfers.** When a branch sells out of an item, a branch in the same city with spare stock above its own reorder point sends some that night. The units arrive the next morning. Both rows share a `TR-` reference.
- **Counts.** On the last day of each month, each branch counts its stock. A few items come up one unit short and are recorded as `adjustment` rows of −1 with a `CONTEO-` reference. That is shrinkage, about 140 units chain-wide.

The cash register is the corte de caja a point-of-sale system would export:

- **Registers.** Each branch has one row in `cash_registers`, code `S01-C1` and name Caja 1.
- **Shifts.** `register_shifts` covers the open hours. A quiet day is one shift, 11:00–21:00. A day at least as busy as a Friday, including Mother's Day and a payday that reaches that level, splits at 16:00 into a morning shift and an evening shift. The manager opens; on a split day a seller takes the evening when one is on duty. The drawer starts with a float of 3,000 MXN. Every sale, cancelled ones included, sets `sales.shift_id`, and `sold_at` falls inside that shift.
- **Expected cash.** It equals the float, plus cash payments rung on the shift, minus the cash share of refunds paid while the shift was open, minus withdrawals and expenses. A return refunds cash in the same proportion as the original sale was paid in cash, on the shift open at `returned_at`, which can be a later day. Card and transfer refunds do not touch the drawer. A cash refund larger than the drawer leaves the expected balance negative.
- **Movements.** `cash_movements` is cash that left the drawer. On Monday, a shift that can cover it records a petty expense of 150 MXN (`Gasto menor`) an hour after opening. When the drawer is at least 1,000 MXN above the float, the excess goes to the safe in multiples of 100 MXN (`Retiro a caja fuerte`), 30 minutes before closing.
- **Count.** `counted_cash_cents` is the expected balance plus a small over or short. Four shifts in five count exact. Every fifth shift is off by a non-zero whole-peso amount of at most 200 MXN, except nine Polanco shifts that count 500 MXN under expected (see Planted anomalies).

Customers and CFDI invoices are the facturación metadata a point-of-sale export would carry. Nothing is stamped and nothing is sent to the SAT.

- **Customers.** `customers` holds the chain's receptors. `C0001` is Público en general, RFC `XAXX010101000`, régimen `616`, postal code `06000`. The other 120 are fictional: eight named customers per branch. Most are personas físicas (régimen `612`, a 13-character RFC). Every tenth named customer is a persona moral, `Joyería … SA de CV`, régimen `601`, a 12-character RFC. Postal codes are from the cities where the chain has branches.
- **Invoices.** About 20% of completed sales get one row in `invoices`, issued at `sold_at`. Cancelled sales are not invoiced. A later return leaves the invoice in place; there is no credit note. About 80% of invoices use Público en general with uso `S01`. A named persona física uses `G03`, and a persona moral uses `G01`. `payment_method` is always `PUE`, paid in full at the counter. `payment_form` follows the largest tender: `01` cash, `03` transfer, `04` credit card. Each invoice has its own UUID.

### Planted anomalies

Two anomalies are written over the ordinary rolls. They draw no random numbers, and on seed 1 they add no rows and drop none. The cash-movement count stays 3,959. A split's larger tender can change, so some `invoices.payment_form` values change; the count of invoices does not, and the rule above still explains each form.

**Centro margin.** Every sale line at Centro (`S01`), completed or cancelled, from Monday 2026-06-01 through Sunday 2026-06-07 is discounted exactly 20% of `quantity * unit_price_cents`, rounded half up. The cost stays the item's cost. Completed lines that week have a margin of 4551 basis points. The same lines with the discount ignored have a margin of 5640 basis points, so the discount is the cause. The next-lowest full Centro week is 2026-07-20 at 5544 basis points.

```sql
SELECT count(*)
FROM sale_lines l
JOIN sales s ON s.id = l.sale_id
JOIN branches b ON b.id = s.branch_id
WHERE b.code = 'S01' AND b.name = 'Centro'
  AND (s.sold_at AT TIME ZONE 'America/Mexico_City')::date
      BETWEEN DATE '2026-06-01' AND DATE '2026-06-07'
  AND l.discount_cents <> ((2 * l.quantity::bigint * l.unit_price_cents * 20 + 100) / 200);
```

A count of 0 means every line that week is discounted 20%. `sum()` of the centavos columns is `numeric`, so the margin query casts to `bigint` before dividing. That is integer basis points; casting the quotient would round.

```sql
WITH line AS (
    SELECT (s.sold_at AT TIME ZONE 'America/Mexico_City')::date AS sold_on,
           l.total_cents,
           l.unit_cost_cents * l.quantity::bigint AS cost_cents,
           l.quantity::bigint * l.unit_price_cents AS gross_cents
    FROM sale_lines l
    JOIN sales s ON s.id = l.sale_id
    JOIN branches b ON b.id = s.branch_id
    WHERE s.status = 'completed' AND b.code = 'S01' AND b.name = 'Centro'
),
week AS (
    SELECT date_trunc('week', sold_on)::date AS week_start,
           sum(total_cents) AS net,
           sum(cost_cents) AS cost,
           sum(gross_cents) AS gross
    FROM line
    GROUP BY 1
)
SELECT week_start,
       ((net - cost) * 10000)::bigint / net::bigint AS margin_bp,
       ((gross - cost) * 10000)::bigint / gross::bigint AS undiscounted_bp
FROM week
WHERE week_start BETWEEN DATE '2026-05-04' AND DATE '2026-10-19'
ORDER BY week_start;
```

The 2026-06-01 row is 4551 and 5640. Every other full week from 2026-05-04 through 2026-10-19 is at least 5544, and 5640 is above that minimum.

**Polanco register.** Register `S02-C1` at Polanco (`S02`) has nine shifts from Monday 2026-08-03 through Sunday 2026-08-09. Each counted cash is 500 MXN (50000 centavos) under expected cash. Expected cash is still the cash-flow balance. No `cash_movements` row is that 500 MXN. The shifts open at 11:00, and Friday 2026-08-07 and Saturday 2026-08-08 also open at 16:00.

```sql
SELECT (sh.opened_at AT TIME ZONE 'America/Mexico_City')::date AS opened_on,
       sh.counted_cash_cents - sh.expected_cash_cents AS short_cents
FROM register_shifts sh
JOIN cash_registers r ON r.id = sh.register_id
WHERE r.code = 'S02-C1'
  AND (sh.opened_at AT TIME ZONE 'America/Mexico_City')::date
      BETWEEN DATE '2026-08-03' AND DATE '2026-08-09'
ORDER BY sh.opened_at;
```

Nine rows, each `short_cents` −50000.

```sql
SELECT count(*)
FROM register_shifts sh
JOIN cash_registers r ON r.id = sh.register_id
WHERE abs(sh.counted_cash_cents - sh.expected_cash_cents) > 20000
  AND NOT (
      r.code = 'S02-C1'
      AND (sh.opened_at AT TIME ZONE 'America/Mexico_City')::date
          BETWEEN DATE '2026-08-03' AND DATE '2026-08-09'
  );
```

A count of 0 means every other shift is within 200 MXN of expected.

## Deploy order

The service never migrates and never embeds migration SQL. Run the separate `migrate` binary once per deploy against the `db/migrations/` files on disk, and start service instances only after it succeeds:

```bash
make build
DATABASE_URL=... bin/migrate -dir db/migrations up   # non-zero exit aborts the deploy
DATABASE_URL=... bin/counter                         # then start N instances
```

## Tests

```bash
make test               # unit tests, no database
make test-integration   # needs `make db-up`; uses the counter_test database
make cover              # coverage profile
```

CI runs on every pull request and on pushes to `main`. It runs `golangci-lint run ./...` (v2.15.0, config in `.golangci.yml`), `go mod tidy -diff`, `make sqlc-check`, and `make test-integration` against `pgvector/pgvector:pg18-trixie`. pgvector 0.8.7 is in the image, and no migration creates the extension.

## Generated code

`internal/store` is generated by sqlc from `db/migrations` and `db/queries`. Never edit it by hand: change the SQL, run `make sqlc`, and commit the result. `make sqlc-check` fails if it is stale. New migrations: `make migrate-new name=<name>`.
