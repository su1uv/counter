package seed

import "time"

// Planted anomalies are catalogued in the README seed section.

// Centro's margin dip is every sale line from Monday 2026-06-01 through
// Sunday 2026-06-07, discounted exactly 20%. The overwrite draws no random
// numbers, so later draws stay on the seed's stream.
const (
	marginDipBranch  = "Centro"
	marginDipPercent = 20
)

var (
	marginDipFrom = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	marginDipTo   = time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC)
)

// plantMarginDip overwrites lines sold at branch on a day inside the window.
func plantMarginDip(branch Branch, day time.Time, lines []SaleLine) {
	if branch.Name != marginDipBranch || !inWindow(day, marginDipFrom, marginDipTo) {
		return
	}
	for i, l := range lines {
		gross := int64(l.Quantity) * l.UnitPriceCents
		discount := divRoundHalfUp(gross*int64(marginDipPercent), 100)
		lines[i].DiscountCents = discount
		lines[i].TotalCents = gross - discount
	}
}

func inWindow(day, from, to time.Time) bool {
	d := dateOf(day)
	return !d.Before(from) && !d.After(to)
}
