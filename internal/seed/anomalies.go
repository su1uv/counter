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

// Polanco's register short: each S02-C1 shift from Monday 2026-08-03
// through Sunday 2026-08-09 counts 500 MXN under expected cash. Expected
// cash stays on the cash-flow formula. The overwrite draws no random numbers.
const (
	registerShortBranch = "Polanco"
	registerShortCode   = "S02-C1"
	registerShortCents  = 50_000
)

var (
	marginDipFrom = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	marginDipTo   = time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC)

	registerShortFrom = time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
	registerShortTo   = time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)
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

// registerShortPlanted reports whether shift i is one of the nine Polanco
// shifts counted 500 MXN under expected.
func registerShortPlanted(ds Dataset, i int) bool {
	sh := ds.Shifts[i]
	if sh.Register < 0 || sh.Register >= len(ds.Registers) {
		return false
	}
	reg := ds.Registers[sh.Register]
	if reg.Branch < 0 || reg.Branch >= len(ds.Branches) {
		return false
	}
	branch := ds.Branches[reg.Branch]
	return branch.Name == registerShortBranch && reg.Code == registerShortCode &&
		inWindow(sh.OpenedAt, registerShortFrom, registerShortTo)
}

// plantRegisterShort overwrites the counted cash of a planted shift. The
// caller has already stored expected cash on the slice element.
func plantRegisterShort(s *simulation, i int) {
	if !registerShortPlanted(*s.ds, i) {
		return
	}
	s.ds.Shifts[i].CountedCashCents = s.ds.Shifts[i].ExpectedCashCents - registerShortCents
}

func inWindow(day, from, to time.Time) bool {
	d := dateOf(day)
	return !d.Before(from) && !d.After(to)
}
