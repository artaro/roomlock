package experiment

import "math"

// Quantiles of the standard normal distribution.
const (
	z975 = 1.959963984540054  // 5% two-sided level, and the 95% interval
	z80  = 0.8416212335729143 // 80% power
)

const (
	significance      = 0.05  // R13
	splitSignificance = 0.001 // R14
)

// Counts holds one number per variant.
type Counts struct {
	Control, Treatment int
}

// Plan returns how many visitors each variant needs to find a rise of
// minimumEffectBps over baselineBps with 80% power at a 5% two-sided level
// (R8). It expects the ranges of the experiments table's CHECKs. A rate in
// basis points is in hundredths of a percent, so 250 is 2.5%.
func Plan(treatmentPercent, baselineBps, minimumEffectBps int) Counts {
	p1 := float64(baselineBps) / 10000
	p2 := float64(baselineBps+minimumEffectBps) / 10000
	effect := float64(minimumEffectBps) / 10000
	treatment := float64(treatmentPercent) / 100
	control := float64(100-treatmentPercent) / 100

	mean := control*p1 + treatment*p2
	root := z975*math.Sqrt(mean*(1-mean)*(1/control+1/treatment)) +
		z80*math.Sqrt(p1*(1-p1)/control+p2*(1-p2)/treatment)
	total := root * root / (effect * effect)

	// The z-test needs at least 10 expected bookings and 10 expected
	// non-bookings: 10 / (rarest / 10000), rounded up in whole numbers.
	rarest := min(baselineBps, 10000-baselineBps-minimumEffectBps)
	least := (100000 + rarest - 1) / rarest
	return Counts{
		Control:   max(int(math.Ceil(control*total)), least),
		Treatment: max(int(math.Ceil(treatment*total)), least),
	}
}

// Group is one variant's part of a Test.
type Group struct {
	Visitors, Booked int
	Rate             float64
}

// Test is a two-proportion z-test. Difference is the treatment's rate minus
// the control's; Low and High are its 95% interval, nil when nobody booked
// or everybody did.
type Test struct {
	Control, Treatment Group
	Difference         float64
	Low, High          *float64
	PValue             float64
}

// ZTest compares the two booking rates (R13). Both variants must have
// visitors, which a full sample always does.
//
// The p-value uses the pooled standard error and the interval the unpooled
// one, like statsmodels' proportions_ztest and confint_proportions_2indep
// (method "wald"), so near 0.05 the two can disagree. The p-value decides.
func ZTest(visitors, booked Counts) Test {
	nc, nt := float64(visitors.Control), float64(visitors.Treatment)
	pc, pt := float64(booked.Control)/nc, float64(booked.Treatment)/nt
	test := Test{
		Control:    Group{Visitors: visitors.Control, Booked: booked.Control, Rate: pc},
		Treatment:  Group{Visitors: visitors.Treatment, Booked: booked.Treatment, Rate: pt},
		Difference: pt - pc,
		PValue:     1,
	}
	total := booked.Control + booked.Treatment
	if total == 0 || total == visitors.Control+visitors.Treatment {
		return test // no variation, so nothing to divide by
	}
	pooled := float64(total) / (nc + nt)
	z := test.Difference / math.Sqrt(pooled*(1-pooled)*(1/nc+1/nt))
	test.PValue = twoSided(z)

	margin := z975 * math.Sqrt(pc*(1-pc)/nc+pt*(1-pt)/nt)
	low, high := test.Difference-margin, test.Difference+margin
	test.Low, test.High = &low, &high
	return test
}

// SplitPValue is the chi-square test of whether the visitors were divided as
// treatmentPercent says (R14). A tiny value means that a bug loses visitors
// of one variant. It is nil when there are no visitors.
func SplitPValue(visitors Counts, treatmentPercent int) *float64 {
	total := float64(visitors.Control + visitors.Treatment)
	if total == 0 {
		return nil
	}
	wantTreatment := total * float64(treatmentPercent) / 100
	wantControl := total - wantTreatment
	off := float64(visitors.Treatment) - wantTreatment // the control is off by as much
	p := twoSided(math.Sqrt(off*off/wantControl + off*off/wantTreatment))
	return &p
}

// twoSided is the chance of a standard normal value at least as far from 0
// as z. A chi-square value with one degree of freedom is such a z, squared.
func twoSided(z float64) float64 { return math.Erfc(math.Abs(z) / math.Sqrt2) }

// Verdict is the one answer of an experiment.
type Verdict string

// The verdicts of an experiment whose sample is complete.
const (
	InvalidSplit      Verdict = "invalid_split"
	TreatmentBetter   Verdict = "treatment_better"
	TreatmentWorse    Verdict = "treatment_worse"
	NoClearDifference Verdict = "no_clear_difference"
)

// Judge gives the verdict on a complete sample (R13, R14). arrived counts
// the visitors up to the sample's last exposure; sample and booked count the
// planned ones. After a broken split there is no test, because its rates
// would mislead.
func Judge(treatmentPercent int, arrived, sample, booked Counts) (Verdict, *Test) {
	if p := SplitPValue(arrived, treatmentPercent); p != nil && *p < splitSignificance {
		return InvalidSplit, nil
	}
	test := ZTest(sample, booked)
	switch {
	case test.PValue >= significance:
		return NoClearDifference, &test
	case test.Difference > 0:
		return TreatmentBetter, &test
	default:
		return TreatmentWorse, &test
	}
}
