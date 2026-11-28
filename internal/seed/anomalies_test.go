package seed

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestMarginDip(t *testing.T) {
	a := mustGenerate(t, Default())
	b := mustGenerate(t, Default())
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two Default() runs planted different datasets")
	}
	ds := a

	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC)
	planted := saleLines(ds, "S01", "Centro", from, to)
	if len(planted) == 0 {
		t.Fatal("Centro has no lines in the planted week")
	}
	for _, l := range planted {
		gross := int64(l.Quantity) * l.UnitPriceCents
		if l.DiscountCents != divRoundHalfUp(gross*20, 100) {
			t.Fatalf("Centro line discount %d, want 20%% of %d", l.DiscountCents, gross)
		}
	}

	for _, day := range []time.Time{
		time.Date(2026, 5, 31, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 6, 8, 0, 0, 0, 0, time.UTC),
	} {
		lines := saleLines(ds, "S01", "Centro", day, day)
		if len(lines) == 0 {
			t.Fatalf("Centro has no lines on %s", day.Format(time.DateOnly))
		}
		if allDiscountedAt(lines, 20) {
			t.Fatalf("Centro lines on %s are all discounted 20%%", day.Format(time.DateOnly))
		}
	}
	polanco := saleLines(ds, "S02", "Polanco", from, to)
	if len(polanco) == 0 {
		t.Fatal("Polanco has no lines in the Centro window")
	}
	if allDiscountedAt(polanco, 20) {
		t.Fatal("Polanco lines in the Centro window are all discounted 20%")
	}

	week := completedWeek(ds, "S01", "Centro", from)
	if week.lines != 426 {
		t.Fatalf("completed lines %d, want 426", week.lines)
	}
	if week.net != 660_858_400 {
		t.Fatalf("net sales %d, want 660858400", week.net)
	}
	if bp := week.marginBP(); bp != 4551 {
		t.Fatalf("margin %d bp, want 4551", bp)
	}
	if bp := week.undiscountedBP(); bp != 5640 {
		t.Fatalf("undiscounted margin %d bp, want 5640", bp)
	}

	weeks := fullWeeks(ds, "S01", "Centro")
	if len(weeks) != 25 {
		t.Fatalf("%d full weeks, want 25", len(weeks))
	}
	var next weekStats
	for _, w := range weeks {
		if w.start.Equal(from) {
			continue
		}
		if next.start.IsZero() || w.marginBP() < next.marginBP() {
			next = w
		}
	}
	if got := next.start.Format(time.DateOnly); got != "2026-07-20" || next.marginBP() != 5544 {
		t.Fatalf("next-lowest week %s at %d bp, want 2026-07-20 at 5544", got, next.marginBP())
	}
	if gap := next.marginBP() - week.marginBP(); gap != 993 {
		t.Fatalf("gap %d bp, want 993", gap)
	}
	if week.undiscountedBP() <= next.marginBP() {
		t.Fatalf("discount-ignored margin %d is not above the other weeks", week.undiscountedBP())
	}

	// With every week's discount ignored, 5640 bp is 4th lowest of the 25,
	// so the planted week is no longer the dip.
	undiscounted := make([]int64, len(weeks))
	for i, w := range weeks {
		undiscounted[i] = w.undiscountedBP()
	}
	slices.Sort(undiscounted)
	rank := 1
	for _, bp := range undiscounted {
		if bp >= week.undiscountedBP() {
			break
		}
		rank++
	}
	if rank != 4 || undiscounted[0] == week.undiscountedBP() {
		t.Fatalf("undiscounted week is %d lowest, want 4th; margins %v", rank, undiscounted)
	}

	var lines, discounted int
	for _, s := range ds.Sales {
		for _, l := range s.Lines {
			lines++
			if l.DiscountCents > 0 {
				discounted++
			}
		}
	}
	if lines != 112878 || discounted != 11663 || discounted*100/lines != 10 {
		t.Fatalf("%d of %d lines discounted, want 11663 of 112878 (10%%)", discounted, lines)
	}
}

func TestPlantedAnomalies(t *testing.T) {
	db := openMigratedDB(t)
	if err := Write(context.Background(), db, mustGenerate(t, Default())); err != nil {
		t.Fatal(err)
	}
	zeroViolations(t, db, []struct{ name, query string }{
		{"Centro week discount is 20 percent", `
			SELECT count(*)
			FROM sale_lines l
			JOIN sales s ON s.id = l.sale_id
			JOIN branches b ON b.id = s.branch_id
			WHERE b.code = 'S01' AND b.name = 'Centro'
			  AND (s.sold_at AT TIME ZONE 'America/Mexico_City')::date
			      BETWEEN DATE '2026-06-01' AND DATE '2026-06-07'
			  AND l.discount_cents <> ((2 * l.quantity::bigint * l.unit_price_cents * 20 + 100) / 200)`},
	})

	// sum() is numeric. Cast before dividing so the basis points are the
	// integer division the margin formula uses; casting the quotient rounds.
	rows, err := db.Query(`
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
		ORDER BY week_start`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var weeks int
	var otherMin int64
	var plantedMargin, plantedUndiscounted int64
	var sawPlanted bool
	for rows.Next() {
		var week time.Time
		var margin, undiscounted int64
		if err := rows.Scan(&week, &margin, &undiscounted); err != nil {
			t.Fatal(err)
		}
		weeks++
		if week.Format(time.DateOnly) == "2026-06-01" {
			sawPlanted = true
			plantedMargin, plantedUndiscounted = margin, undiscounted
			continue
		}
		if margin < 5544 {
			t.Fatalf("week %s margin %d bp, want at least 5544", week.Format(time.DateOnly), margin)
		}
		if otherMin == 0 || margin < otherMin {
			otherMin = margin
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if weeks != 25 || !sawPlanted {
		t.Fatalf("%d full weeks, planted seen %v, want 25 and the 2026-06-01 row", weeks, sawPlanted)
	}
	if plantedMargin != 4551 || plantedUndiscounted != 5640 {
		t.Fatalf("2026-06-01 margin %d bp, undiscounted %d bp, want 4551 and 5640", plantedMargin, plantedUndiscounted)
	}
	if plantedUndiscounted <= otherMin {
		t.Fatalf("discount-ignored margin %d is not above the other weeks' minimum %d", plantedUndiscounted, otherMin)
	}
}

func saleLines(ds Dataset, code, name string, from, to time.Time) []SaleLine {
	var out []SaleLine
	for _, s := range ds.Sales {
		b := ds.Branches[s.Branch]
		if b.Code != code || b.Name != name {
			continue
		}
		sold := dateOf(s.SoldAt)
		if sold.Before(from) || sold.After(to) {
			continue
		}
		out = append(out, s.Lines...)
	}
	return out
}

func allDiscountedAt(lines []SaleLine, pct int) bool {
	if len(lines) == 0 {
		return false
	}
	for _, l := range lines {
		gross := int64(l.Quantity) * l.UnitPriceCents
		if l.DiscountCents != divRoundHalfUp(gross*int64(pct), 100) {
			return false
		}
	}
	return true
}

type weekStats struct {
	start            time.Time
	lines            int
	net, cost, gross int64
}

func (w weekStats) marginBP() int64 {
	return (w.net - w.cost) * 10000 / w.net
}

func (w weekStats) undiscountedBP() int64 {
	return (w.gross - w.cost) * 10000 / w.gross
}

func completedWeek(ds Dataset, code, name string, weekStart time.Time) weekStats {
	w := weekStats{start: weekStart}
	for _, s := range ds.Sales {
		if s.Status != "completed" {
			continue
		}
		b := ds.Branches[s.Branch]
		if b.Code != code || b.Name != name || !mondayOf(s.SoldAt).Equal(weekStart) {
			continue
		}
		for _, l := range s.Lines {
			w.lines++
			w.net += l.TotalCents
			w.cost += l.UnitCostCents * int64(l.Quantity)
			w.gross += int64(l.Quantity) * l.UnitPriceCents
		}
	}
	return w
}

func fullWeeks(ds Dataset, code, name string) []weekStats {
	first := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC)
	last := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
	byStart := map[time.Time]*weekStats{}
	var order []time.Time
	for _, s := range ds.Sales {
		if s.Status != "completed" {
			continue
		}
		b := ds.Branches[s.Branch]
		if b.Code != code || b.Name != name {
			continue
		}
		start := mondayOf(s.SoldAt)
		if start.Before(first) || start.After(last) {
			continue
		}
		w := byStart[start]
		if w == nil {
			w = &weekStats{start: start}
			byStart[start] = w
			order = append(order, start)
		}
		for _, l := range s.Lines {
			w.lines++
			w.net += l.TotalCents
			w.cost += l.UnitCostCents * int64(l.Quantity)
			w.gross += int64(l.Quantity) * l.UnitPriceCents
		}
	}
	out := make([]weekStats, 0, len(order))
	for _, start := range order {
		out = append(out, *byStart[start])
	}
	return out
}

func mondayOf(t time.Time) time.Time {
	d := dateOf(t)
	wd := int(d.Weekday())
	if wd == 0 {
		wd = 7
	}
	return d.AddDate(0, 0, 1-wd)
}
