package experiment

import (
	"math"
	"math/rand/v2"
	"sync"
	"testing"
)

// Spec 015 R8: the table in 6.4.
func TestPlan_R8_KnownSizes(t *testing.T) {
	for _, tc := range []struct {
		percent, baseline, effect int
		want                      Counts
	}{
		{50, 1000, 200, Counts{3841, 3841}},
		{50, 250, 50, Counts{16792, 16792}},
		{10, 1000, 200, Counts{18691, 2077}},
		{50, 10, 5000, Counts{10000, 10000}},      // 10 expected bookings decide
		{50, 4900, 5000, Counts{1000, 1000}},      // 10 expected non-bookings decide
		{50, 30, 5000, Counts{3334, 3334}},        // the minimum, rounded up from 3,333.3
		{10, 5000, 10, Counts{19622178, 2180242}}, // about the largest plan
	} {
		if got := Plan(tc.percent, tc.baseline, tc.effect); got != tc.want {
			t.Errorf("Plan(%d, %d, %d) = %+v, want %+v", tc.percent, tc.baseline, tc.effect, got, tc.want)
		}
	}
}

// near reports whether two numbers agree to 9 decimal places (R13).
func near(got, want float64) bool { return math.Abs(got-want) < 5e-10 }

// Spec 015 R13: reference values from statsmodels 0.15.0, proportions_ztest
// and confint_proportions_2indep(method="wald", compare="diff"). For nobody
// and everybody statsmodels gives NaN; the spec asks for p = 1, no interval.
func TestZTest_R13_KnownValues(t *testing.T) {
	for _, tc := range []struct {
		name             string
		visitors, booked Counts
		diff, low, high  float64
		p                float64
		noInterval       bool
		verdict          Verdict
	}{
		{name: "rise", visitors: Counts{3841, 3841}, booked: Counts{262, 353},
			diff: 0.023691746941, low: 0.011566025088, high: 0.035817468794, p: 0.000130342598, verdict: TreatmentBetter},
		{name: "fall", visitors: Counts{3841, 3841}, booked: Counts{430, 360},
			diff: -0.018224420724, low: -0.031803092805, high: -0.004645748643, p: 0.008554733208, verdict: TreatmentWorse},
		{name: "same", visitors: Counts{3841, 3841}, booked: Counts{400, 400},
			low: -0.013660574373, high: 0.013660574373, p: 1, verdict: NoClearDifference},
		{name: "small rise", visitors: Counts{3841, 3841}, booked: Counts{384, 420},
			diff: 0.009372559229, low: -0.004316539179, high: 0.023061657638, p: 0.179668112543, verdict: NoClearDifference},
		{name: "just under the limit", visitors: Counts{3841, 3841}, booked: Counts{384, 438},
			diff: 0.014058838844, low: 0.000237431115, high: 0.027880246573, p: 0.046248560919, verdict: TreatmentBetter},
		{name: "just over the limit", visitors: Counts{3841, 3841}, booked: Counts{384, 437},
			diff: 0.013798489977, low: -0.000015642192, high: 0.027612622145, p: 0.050317324999, verdict: NoClearDifference},
		{name: "0 against 5", visitors: Counts{3841, 3841}, booked: Counts{0, 5},
			diff: 0.001301744337, low: 0.000161478976, high: 0.002442009699, p: 0.025299674138, verdict: TreatmentBetter},
		// The p-value decides although the interval includes 0 (6.4).
		{name: "unequal split", visitors: Counts{18691, 2077}, booked: Counts{1869, 237},
			diff: 0.014112235099, low: -0.000221575244, high: 0.028446045442, p: 0.043254205889, verdict: TreatmentBetter},
		{name: "nobody", visitors: Counts{3841, 3841}, p: 1, noInterval: true, verdict: NoClearDifference},
		{name: "everybody", visitors: Counts{1000, 1000}, booked: Counts{1000, 1000}, p: 1, noInterval: true, verdict: NoClearDifference},
	} {
		t.Run(tc.name, func(t *testing.T) {
			percent := 50
			if tc.visitors.Control != tc.visitors.Treatment {
				percent = 10
			}
			verdict, got := Judge(percent, tc.visitors, tc.visitors, tc.booked)
			if verdict != tc.verdict {
				t.Errorf("verdict %s, want %s", verdict, tc.verdict)
			}
			if got == nil {
				t.Fatal("no test")
			}
			if !near(got.Difference, tc.diff) || !near(got.PValue, tc.p) {
				t.Errorf("difference %.12f, p %.12f; want %.12f, %.12f", got.Difference, got.PValue, tc.diff, tc.p)
			}
			wantControl := Group{tc.visitors.Control, tc.booked.Control, float64(tc.booked.Control) / float64(tc.visitors.Control)}
			wantTreatment := Group{tc.visitors.Treatment, tc.booked.Treatment, float64(tc.booked.Treatment) / float64(tc.visitors.Treatment)}
			if got.Control != wantControl || got.Treatment != wantTreatment {
				t.Errorf("groups %+v and %+v, want %+v and %+v", got.Control, got.Treatment, wantControl, wantTreatment)
			}
			if tc.noInterval {
				if got.Low != nil || got.High != nil {
					t.Errorf("interval %v to %v, want none", got.Low, got.High)
				}
				return
			}
			if got.Low == nil || got.High == nil {
				t.Fatal("no interval")
			}
			if !near(*got.Low, tc.low) || !near(*got.High, tc.high) {
				t.Errorf("interval %.12f to %.12f, want %.12f to %.12f", *got.Low, *got.High, tc.low, tc.high)
			}
		})
	}
}

// Spec 015 R14: reference values from scipy 1.18.1's chisquare, and the
// limit of 0.001 from both sides.
func TestSplit_R14_KnownValues(t *testing.T) {
	for _, tc := range []struct {
		arrived Counts
		percent int
		p       float64
		invalid bool
	}{
		{arrived: Counts{3841, 3847}, percent: 50, p: 0.945443589207},
		{arrived: Counts{1000, 1000}, percent: 50, p: 1},
		{arrived: Counts{5850, 650}, percent: 10, p: 1},
		{arrived: Counts{500, 4500}, percent: 90, p: 1},
		{arrived: Counts{5000, 5334}, percent: 50, p: 0.001017721125},
		{arrived: Counts{5000, 5335}, percent: 50, p: 0.000983309750, invalid: true},
		{arrived: Counts{3841, 3457}, percent: 50, p: 0.000006957130, invalid: true}, // 10% of treatment lost
		{arrived: Counts{6000, 500}, percent: 10, p: 0.000000000558, invalid: true},
	} {
		p := SplitPValue(tc.arrived, tc.percent)
		if p == nil || !near(*p, tc.p) {
			t.Errorf("%+v at %d%%: p %v, want %.12f", tc.arrived, tc.percent, p, tc.p)
		}
		// The sample itself has a clear difference, which must not be shown.
		verdict, test := Judge(tc.percent, tc.arrived, Counts{100, 100}, Counts{10, 90})
		if tc.invalid && (verdict != InvalidSplit || test != nil) {
			t.Errorf("%+v at %d%%: %s with test %v, want invalid_split without one", tc.arrived, tc.percent, verdict, test)
		}
		if !tc.invalid && verdict != TreatmentBetter {
			t.Errorf("%+v at %d%%: %s, want treatment_better", tc.arrived, tc.percent, verdict)
		}
	}
	if p := SplitPValue(Counts{}, 50); p != nil {
		t.Errorf("no visitors: p %v, want nil", *p)
	}
}

// simulateVerdicts runs whole experiments at the given true booking rates:
// visitors arrive at random until both variants have their planned number,
// then Judge decides.
func simulateVerdicts(runs int, seed uint64, controlRate, treatmentRate float64) map[Verdict]int {
	const workers = 4
	plan := Plan(50, 1000, 200)
	results := make([]map[Verdict]int, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(seed, uint64(w)))
			verdicts := map[Verdict]int{}
			for range runs / workers {
				var arrived, booked Counts
				for arrived.Control < plan.Control || arrived.Treatment < plan.Treatment {
					treated, books := r.Uint64()&1 == 1, r.Float64()
					if treated {
						arrived.Treatment++
						if arrived.Treatment <= plan.Treatment && books < treatmentRate {
							booked.Treatment++
						}
					} else {
						arrived.Control++
						if arrived.Control <= plan.Control && books < controlRate {
							booked.Control++
						}
					}
				}
				verdict, _ := Judge(50, arrived, plan, booked)
				verdicts[verdict]++
			}
			results[w] = verdicts
		})
	}
	wg.Wait()
	sum := map[Verdict]int{}
	for _, verdicts := range results {
		for verdict, n := range verdicts {
			sum[verdict] += n
		}
	}
	return sum
}

// Spec 015 R15: over 10,000 experiments, about 5% find a difference that
// isn't there, and about 80% find the one the plan was made for.
func TestVerdict_R15_ErrorRates(t *testing.T) {
	const runs = 10_000
	percent := func(n int) float64 { return 100 * float64(n) / runs }

	same := simulateVerdicts(runs, 1, 0.10, 0.10)
	if got := percent(same[TreatmentBetter] + same[TreatmentWorse]); got < 4 || got > 6 {
		t.Errorf("no true difference: %.2f%% found one, want 4%% to 6%% (%v)", got, same)
	}
	rise := simulateVerdicts(runs, 2, 0.10, 0.12)
	if got := percent(rise[TreatmentBetter]); got < 78 || got > 82 {
		t.Errorf("a true rise of 2 points: %.2f%% found it, want 78%% to 82%% (%v)", got, rise)
	}
	t.Logf("no difference: %v; a rise of 2 points: %v", same, rise)
}
