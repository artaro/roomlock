package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/experiment"
)

// These tests run the real router on real Postgres, with spec 009's fixture
// rules (holds_integration_test.go). Each uses its own experiment keys and
// visitors, because other tests' experiments are in the same tables.

// experimentKey returns a new key that starts with prefix. The experiment and
// its exposures are deleted when the test ends.
func (it *holdIntegration) experimentKey(prefix string) string {
	it.t.Helper()
	key := prefix + strings.ToLower(rand.Text())
	it.t.Cleanup(func() {
		if _, err := it.pool.Exec(context.Background(), `DELETE FROM experiments WHERE key = $1`, key); err != nil {
			it.t.Errorf("cleanup experiment: %v", err)
		}
	})
	return key
}

// newVisitor returns a random visitor ID.
func newVisitor() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func experimentJSONBody(key string) string {
	return strings.Replace(experimentBody, "price-display", key, 1)
}

func decodeExperiment(t *testing.T, b []byte) experimentJSON {
	t.Helper()
	var r struct{ Data experimentJSON }
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("body %s: %v", b, err)
	}
	return r.Data
}

// newExperiment creates a running experiment over HTTP and returns its key.
func (it *holdIntegration) newExperiment(admin string) string {
	it.t.Helper()
	key := it.experimentKey("t-")
	if rec := postExperiment(admin, experimentJSONBody(key)).do(it.h); rec.Code != http.StatusCreated {
		it.t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	return key
}

func (it *holdIntegration) stopExperiment(admin, key string) experimentJSON {
	it.t.Helper()
	rec := authed("POST", "/admin/experiments/"+key+"/stop", admin).do(it.h)
	if rec.Code != http.StatusOK {
		it.t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	return decodeExperiment(it.t, rec.Body.Bytes())
}

// exposures returns the experiment's rows as "visitor variant time", sorted.
func (it *holdIntegration) exposures(key string) []string {
	it.t.Helper()
	rows, err := it.pool.Query(context.Background(), `
		SELECT x.visitor_id::text, x.variant, x.exposed_at
		FROM experiment_exposures x JOIN experiments e ON e.id = x.experiment_id
		WHERE e.key = $1 ORDER BY x.visitor_id`, key)
	it.must(err)
	got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var visitor, variant string
		var at time.Time
		err := row.Scan(&visitor, &variant, &at)
		return visitor + " " + variant + " " + at.UTC().Format(time.RFC3339Nano), err
	})
	it.must(err)
	return got
}

// badVisitorIDs are X-Visitor-Id headers that name no visitor.
var badVisitorIDs = map[string][]string{
	"missing":        nil,
	"empty":          {""},
	"repeated":       {testVisitor, testVisitor},
	"uppercase":      {strings.ToUpper(testVisitor)},
	"too long":       {testVisitor + "0"},
	"space after it": {testVisitor + " "},
	"no dashes":      {strings.ReplaceAll(testVisitor, "-", "")},
	"version 1":      {"7f3c1e52-9a4b-1d6e-8c21-5b0f9e7a1d34"},
	"other variant":  {"7f3c1e52-9a4b-4d6e-cc21-5b0f9e7a1d34"},
	"two in one":     {testVisitor + "," + testVisitor},
}

// Spec 015 R4: the first exposure is stored with the assigned variant; a
// repeat, or 50 at once, changes nothing.
func TestExposure_R4_FirstOneCounts(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	at := time.Date(2030, 5, 1, 10, 0, 0, 700e6, time.UTC) // cut to the second
	it.setNow(at)
	key := it.newExperiment(admin)

	assigned := func(visitor string) string {
		t.Helper()
		rec := assignments(visitor).do(it.h)
		var body struct{ Data []assignmentJSON }
		it.must(json.Unmarshal(rec.Body.Bytes(), &body))
		for _, a := range body.Data {
			if a.ExperimentKey == key {
				return a.Variant
			}
		}
		t.Fatalf("no assignment for %s: %s", key, rec.Body)
		return ""
	}
	var want []string
	variants := map[string]bool{}
	for i := 0; i < 20 || len(variants) < 2; i++ { // until both variants have a visitor
		visitor := newVisitor()
		q := expose(key, visitor)
		q.body = "ignored"
		rec := q.do(it.h)
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("first exposure: %d %q, Cache-Control %q", rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
		}
		variant := assigned(visitor)
		variants[variant] = true
		want = append(want, visitor+" "+variant+" 2030-05-01T10:00:00Z")
	}
	slices.Sort(want)
	if got := it.exposures(key); !slices.Equal(got, want) {
		t.Fatalf("stored %v, want %v", got, want)
	}

	it.setNow(at.Add(time.Hour))
	visitor, _, _ := strings.Cut(want[0], " ")
	if rec := expose(key, visitor).do(it.h); rec.Code != http.StatusNoContent {
		t.Errorf("repeat: %d %s", rec.Code, rec.Body)
	}
	if got := it.exposures(key); !slices.Equal(got, want) {
		t.Errorf("after a repeat: %v, want %v", got, want)
	}

	visitor = newVisitor()
	if got := codes(raceHTTP(it.h, 50, func(int) req { return expose(key, visitor) })); got["204"] != 50 {
		t.Errorf("50 at once: %v, want 50 x 204", got)
	}
	if got := it.exposures(key); len(got) != len(want)+1 {
		t.Errorf("%d rows after 50 at once, want %d", len(got), len(want)+1)
	}
}

// meddlingDB runs a function before a chosen query of Expose, or fails it.
type meddlingDB struct {
	experiment.DB
	beforeInsert func() error
	reads        int // QueryRow calls so far
	failRead     int // the QueryRow call that fails, from 1
}

func (m *meddlingDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if m.beforeInsert != nil {
		if err := m.beforeInsert(); err != nil {
			return pgconn.CommandTag{}, err
		}
	}
	return m.DB.Exec(ctx, sql, args...)
}

type failedRow struct{}

func (failedRow) Scan(...any) error { return errDBDown }

func (m *meddlingDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if m.reads++; m.reads == m.failRead {
		return failedRow{}
	}
	return m.DB.QueryRow(ctx, sql, args...)
}

// Spec 015 R4: the checks run in order, an unknown experiment is a 404, and a
// stopped one a 409 that stores nothing, also when the stop comes between the
// handler's read and its insert.
func TestExposure_R4_UnknownAndStopped(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	key := it.newExperiment(admin)
	for name, ids := range badVisitorIDs {
		for _, q := range []req{expose("NOT A KEY", ids...), expose(key, ids...), assignments(ids...)} {
			q.path = strings.ReplaceAll(q.path, " ", "%20")
			rec := q.do(it.h)
			if e := decodeError(t, rec.Body); rec.Code != 400 || e.Details == nil || e.Details.Field != "X-Visitor-Id" {
				t.Errorf("%s %s with %s visitor: %d %s", q.method, q.path, name, rec.Code, rec.Body)
			}
		}
	}
	for _, bad := range []string{"ab", "Price", "1price", "a%3Ab", "price%0A", strings.Repeat("a", 51)} {
		rec := expose(bad, testVisitor).do(it.h)
		if e := decodeError(t, rec.Body); rec.Code != 400 || e.Details == nil || e.Details.Field != "key" {
			t.Errorf("key %s: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if rec := expose("t-unknown", testVisitor).do(it.h); rec.Code != 404 {
		t.Errorf("unknown key: %d %s", rec.Code, rec.Body)
	}
	if got := it.exposures(key); len(got) != 0 {
		t.Errorf("refused requests stored %v", got)
	}

	if rec := expose(key, testVisitor).do(it.h); rec.Code != 204 {
		t.Fatalf("exposure: %d %s", rec.Code, rec.Body)
	}
	before := it.exposures(key)
	it.stopExperiment(admin, key)
	for name, visitor := range map[string]string{"a repeat": testVisitor, "a new visitor": newVisitor()} {
		rec := expose(key, visitor).do(it.h)
		if rec.Code != 409 || decodeError(t, rec.Body).Error != "experiment_stopped" {
			t.Errorf("%s after the stop: %d %s", name, rec.Code, rec.Body)
		}
	}
	if got := it.exposures(key); !slices.Equal(got, before) {
		t.Errorf("a stopped experiment changed from %v to %v", before, got)
	}

	with := func(db *meddlingDB) http.Handler {
		db.DB = it.pool
		h, _, _ := experimentRouter(t, experiment.NewRepository(db))
		return h
	}
	key = it.newExperiment(admin)
	h := with(&meddlingDB{beforeInsert: func() error { it.stopExperiment(admin, key); return nil }})
	if rec := expose(key, testVisitor).do(h); rec.Code != 409 {
		t.Errorf("a stop between the read and the insert: %d %s", rec.Code, rec.Body)
	}
	if got := it.exposures(key); len(got) != 0 {
		t.Errorf("a stop between the read and the insert stored %v", got)
	}

	// Some of the queries fail and others work (P12): an error, and a retry works.
	key = it.newExperiment(admin)
	if rec := expose(key, testVisitor).do(with(&meddlingDB{beforeInsert: func() error { return errDBDown }})); rec.Code != 500 {
		t.Errorf("failed insert: %d %s", rec.Code, rec.Body)
	}
	if rec := expose(key, testVisitor).do(it.h); rec.Code != 204 {
		t.Errorf("retry: %d %s", rec.Code, rec.Body)
	}
	if rec := expose(key, testVisitor).do(with(&meddlingDB{failRead: 2})); rec.Code != 500 {
		t.Errorf("a repeat whose last read fails: %d %s", rec.Code, rec.Body)
	}
	if got := it.exposures(key); len(got) != 1 {
		t.Errorf("rows %v, want one", got)
	}
}

// Spec 015 R5: a booking keeps its first request's visitor, and a header that
// names none is stored as NULL and changes no answer.
func TestBooking_R5_StoresTheVisitor(t *testing.T) {
	it := newHoldIntegration(t, true) // the reconciler pass needs the pinned clock
	rt := it.roomType(2, 20, 3, "100.00")
	visitorOf := func(id int64) string {
		t.Helper()
		var visitor *string
		it.must(it.pool.QueryRow(context.Background(), `SELECT visitor_id::text FROM bookings WHERE id = $1`, id).Scan(&visitor))
		if visitor == nil {
			return "none"
		}
		return *visitor
	}
	_, token := it.user("guest")
	book := func(h http.Handler, hold int64, method, idem string, ids ...string) (int, bookingJSON) {
		t.Helper()
		header := visitorHeader(ids...)
		header.Set("Idempotency-Key", idem)
		rec := postBooking(token, bookJSON(hold, method), header).do(h)
		if rec.Code >= 300 {
			t.Fatalf("book with visitor %q: %d %s", ids, rec.Code, rec.Body)
		}
		return rec.Code, decodeBooking(t, rec.Body.Bytes())
	}

	first := newVisitor()
	hold := it.newHold(token, rt, 3)
	code, b := book(it.h, hold, "pm_card_ok", "first", first)
	if got := visitorOf(b.ID); code != 201 || got != first {
		t.Errorf("valid: %d, visitor %s, want %s", code, got, first)
	}
	for _, ids := range [][]string{{newVisitor()}, nil} {
		if code, _ := book(it.h, hold, "pm_card_ok", "first", ids...); code != 200 || visitorOf(b.ID) != first {
			t.Errorf("replay with visitor %q: %d, stored %s, want %s", ids, code, visitorOf(b.ID), first)
		}
	}

	n := 0
	for name, ids := range badVisitorIDs {
		if n++; n%5 == 0 {
			_, token = it.user("guest") // a guest has at most 10 bookings and 5 holds
		}
		code, b := book(it.h, it.newHold(token, rt, 3), "pm_card_ok", fmt.Sprint("bad-", n), ids...)
		if got := visitorOf(b.ID); code != 201 || got != "none" {
			t.Errorf("%s: %d, visitor %s, want 201 and none", name, code, got)
		}
	}

	_, token = it.user("guest")
	broken := booking.NewService(it.pool, failingProvider{}, 50*time.Millisecond)
	late := newVisitor()
	code, b = book(it.router(quietLogger(), broken), it.newHold(token, rt, 3), "pm_card_ok", "late", late)
	if code != 202 {
		t.Fatalf("payment without an answer: %d", code)
	}
	_, err := it.books.Reconcile(context.Background(), pinnedNow.Add(time.Hour), 0)
	it.must(err)
	if rec := authed("GET", fmt.Sprint("/bookings/", b.ID), token).do(it.h); decodeBooking(t, rec.Body.Bytes()).Status != "confirmed" {
		t.Fatalf("after the reconciler: %s", rec.Body)
	}
	if got := visitorOf(b.ID); got != late {
		t.Errorf("confirmed by the reconciler: visitor %s, want %s", got, late)
	}
}

type experimentFields map[string]any

// experimentBodyWith is a valid body with some fields replaced; "absent"
// leaves one out.
func experimentBodyWith(t *testing.T, key string, change experimentFields) string {
	t.Helper()
	m := experimentFields{"key": key, "description": "Total first", "treatmentPercent": 10, "baselineBps": 1000, "minimumEffectBps": 200}
	for k, v := range change {
		if m[k] = v; v == "absent" {
			delete(m, k)
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type badExperimentBody struct{ name, body, field string }

// badExperimentBodies are the bodies that a create and a plan refuse, with the
// field that the answer names.
func badExperimentBodies(t *testing.T, key string) []badExperimentBody {
	t.Helper()
	bad := []badExperimentBody{
		{"no body", "", "body"},
		{"array", "[]", "body"},
		{"unknown field", experimentBodyWith(t, key, experimentFields{"plannedControl": 1}), "body"},
		{"number as text", experimentBodyWith(t, key, experimentFields{"treatmentPercent": "50"}), "body"},
		{"key as a number", experimentBodyWith(t, key, experimentFields{"key": 5}), "body"},
		{"over 4096 bytes", experimentBodyWith(t, key, experimentFields{"description": strings.Repeat("d", 4096)}), "body"},
		{"invalid UTF-8", strings.Replace(experimentBodyWith(t, key, nil), "Total", "\xff", 1), "body"},
		{"key of 2", experimentBodyWith(t, key, experimentFields{"key": "ab"}), "key"},
		{"key of 51", experimentBodyWith(t, key, experimentFields{"key": strings.Repeat("a", 51)}), "key"},
		{"key with a colon", experimentBodyWith(t, key, experimentFields{"key": "price:display"}), "key"},
		{"key with a newline", experimentBodyWith(t, key, experimentFields{"key": key + "\n"}), "key"},
		{"key with a capital", experimentBodyWith(t, key, experimentFields{"key": "Price"}), "key"},
		{"key that starts with a digit", experimentBodyWith(t, key, experimentFields{"key": "1price"}), "key"},
		{"simulated key", experimentBodyWith(t, key, experimentFields{"key": "sim-price"}), "key"},
		{"blank description", experimentBodyWith(t, key, experimentFields{"description": " \n "}), "description"},
		{"description of 201", experimentBodyWith(t, key, experimentFields{"description": strings.Repeat("ก", 201)}), "description"},
		{"description with a NUL", experimentBodyWith(t, key, experimentFields{"description": "a\x00b"}), "description"},
		{"description of two lines", experimentBodyWith(t, key, experimentFields{"description": "a\nb"}), "description"},
		{"9 percent", experimentBodyWith(t, key, experimentFields{"treatmentPercent": 9}), "treatmentPercent"},
		{"91 percent", experimentBodyWith(t, key, experimentFields{"treatmentPercent": 91}), "treatmentPercent"},
		{"half a percent", experimentBodyWith(t, key, experimentFields{"treatmentPercent": 50.5}), "treatmentPercent"},
		{"baseline of 9", experimentBodyWith(t, key, experimentFields{"baselineBps": 9}), "baselineBps"},
		{"baseline of 9001", experimentBodyWith(t, key, experimentFields{"baselineBps": 9001}), "baselineBps"},
		{"baseline past int64", experimentBodyWith(t, key, experimentFields{"baselineBps": 1e30}), "baselineBps"},
		{"effect of 9", experimentBodyWith(t, key, experimentFields{"minimumEffectBps": 9}), "minimumEffectBps"},
		{"effect of 5001", experimentBodyWith(t, key, experimentFields{"minimumEffectBps": 5001}), "minimumEffectBps"},
		{"sum of 9901", experimentBodyWith(t, key, experimentFields{"baselineBps": 9000, "minimumEffectBps": 901}), "minimumEffectBps"},
	}
	// Every field missing or null; and with all from one field on bad, the
	// first is named.
	order := []string{"key", "description", "treatmentPercent", "baselineBps", "minimumEffectBps"}
	for i, field := range order {
		allBad := experimentFields{}
		for _, f := range order[i:] {
			allBad[f] = nil
		}
		for name, change := range map[string]experimentFields{"missing": {field: "absent"}, "null": {field: nil}, "first of the bad ones": allBad} {
			bad = append(bad, badExperimentBody{field + " " + name, experimentBodyWith(t, key, change), field})
		}
	}
	return bad
}

// goodExperimentChanges are at the limits of what a create and a plan accept.
var goodExperimentChanges = []experimentFields{
	{"treatmentPercent": 10, "baselineBps": 10, "minimumEffectBps": 10},
	{"treatmentPercent": 90, "baselineBps": 9000, "minimumEffectBps": 900},
	{"baselineBps": 4900, "minimumEffectBps": 5000},
	{"treatmentPercent": 10, "baselineBps": 5000, "minimumEffectBps": 10}, // the largest plan
	{"description": strings.Repeat("ก", 200)},
}

// Spec 015 R7: the body is checked in section 6.3's order, both sides of each
// limit, and a key is used once.
func TestExperiments_R7_CreateChecksItsBody(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	it.setNow(time.Date(2030, 5, 1, 10, 0, 0, 700e6, time.UTC))
	refused := it.experimentKey("t-")
	for _, tc := range badExperimentBodies(t, refused) {
		rec := postExperiment(admin, tc.body).do(it.h)
		if e := decodeError(t, rec.Body); rec.Code != 400 || e.Error != "invalid_request" || e.Details == nil || e.Details.Field != tc.field {
			t.Errorf("%s: %d %s, want 400 naming %s", tc.name, rec.Code, rec.Body, tc.field)
		}
	}
	if n := it.count(`SELECT count(*) FROM experiments WHERE key = $1`, refused); n != 0 {
		t.Errorf("a refused body stored %d experiments", n)
	}

	long := it.experimentKey("t-")
	long += strings.Repeat("z", 50-len(long))
	t.Cleanup(func() { _, _ = it.pool.Exec(context.Background(), `DELETE FROM experiments WHERE key = $1`, long) })
	accepted := map[string]experimentFields{it.experimentKey("simple-"): nil, long: nil} // only sim- is reserved
	for _, change := range goodExperimentChanges {
		accepted[it.experimentKey("t-")] = change
	}
	for key, change := range accepted {
		if rec := postExperiment(admin, experimentBodyWith(t, key, change)).do(it.h); rec.Code != 201 {
			t.Errorf("%s %v: %d %s, want 201", key, change, rec.Code, rec.Body)
		}
	}

	key := it.experimentKey("t-")
	rec := postExperiment(admin, experimentBodyWith(t, key, experimentFields{"description": "  Total first\n"})).do(it.h)
	want := experimentJSON{
		Key: key, Description: "Total first", TreatmentPercent: 10, BaselineBps: 1000, MinimumEffectBps: 200,
		PlannedVisitors: variantCountsJSON{Control: 18691, Treatment: 2077}, StartedAt: "2030-05-01T10:00:00Z",
	}
	if got := decodeExperiment(t, rec.Body.Bytes()); rec.Code != 201 || got != want {
		t.Errorf("created %d %+v, want %+v", rec.Code, got, want)
	}
	// Used once, forever: also after the stop, and with another plan.
	for _, state := range []string{"running", "stopped"} {
		rec := postExperiment(admin, experimentBodyWith(t, key, experimentFields{"treatmentPercent": 50})).do(it.h)
		if e := decodeError(t, rec.Body); rec.Code != 409 || e.Error != "conflict" || e.Details == nil || e.Details.Field != "key" {
			t.Errorf("key of a %s experiment: %d %s", state, rec.Code, rec.Body)
		}
		stopped := it.stopExperiment(admin, key)
		if stopped.TreatmentPercent != 10 {
			t.Errorf("a refused create changed the experiment: %+v", stopped)
		}
	}
	if got := codes(raceHTTP(it.h, 10, func(int) req { return postExperiment(admin, experimentJSONBody(refused)) })); got["201"] != 1 || got["409 conflict"] != 9 {
		t.Errorf("one key 10 times at once: %v, want 1 x 201 and 9 x 409", got)
	}
}

// Spec 016 R12: the plan endpoint refuses what a create refuses, answers with
// the numbers that a create would store, and stores nothing. A used key is fine.
func TestPlan_R12_SameChecksAsCreate(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	plan := func(body string) *httptest.ResponseRecorder { return postPlan(admin, body).do(it.h) }

	key := it.experimentKey("t-")
	for _, tc := range badExperimentBodies(t, key) {
		planned, created := plan(tc.body), postExperiment(admin, tc.body).do(it.h)
		if planned.Code != 400 || created.Code != 400 || planned.Body.String() != created.Body.String() {
			t.Errorf("%s: plan %d %s, create %d %s, want the same 400", tc.name, planned.Code, planned.Body, created.Code, created.Body)
		}
	}

	for _, change := range append(goodExperimentChanges, nil) {
		key := it.experimentKey("t-")
		body := experimentBodyWith(t, key, change)
		before := plan(body)
		if n := it.count(`SELECT count(*) FROM experiments WHERE key = $1`, key); n != 0 {
			t.Fatalf("%v: the plan stored an experiment", change)
		}
		created := postExperiment(admin, body).do(it.h)
		if created.Code != 201 {
			t.Fatalf("%v: create %d %s", change, created.Code, created.Body)
		}
		stored := decodeExperiment(t, created.Body.Bytes()).PlannedVisitors
		want := fmt.Sprintf(`{"data":{"plannedVisitors":{"control":%d,"treatment":%d}}}`+"\n", stored.Control, stored.Treatment)
		for name, rec := range map[string]*httptest.ResponseRecorder{"unused key": before, "used key": plan(body)} {
			if rec.Code != 200 || rec.Body.String() != want {
				t.Errorf("%v, %s: %d %s, want 200 %s", change, name, rec.Code, rec.Body, want)
			}
		}
	}
}

// Spec 015 R9: the last created comes first, also within one second, and a
// second stop changes nothing.
func TestExperiments_R9_ListAndStop(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	start := time.Date(2030, 5, 1, 10, 0, 0, 0, time.UTC)
	it.setNow(start.Add(300 * time.Millisecond))
	older, newer := it.newExperiment(admin), it.newExperiment(admin)
	list := func() []experimentJSON {
		t.Helper()
		rec := authed("GET", "/admin/experiments", admin).do(it.h)
		var body struct{ Data []experimentJSON }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		return slices.DeleteFunc(body.Data, func(e experimentJSON) bool { return e.Key != older && e.Key != newer })
	}
	got := list()
	if len(got) != 2 || got[0].Key != newer || got[1].Key != older || got[0].StoppedAt != nil || got[1].StoppedAt != nil {
		t.Fatalf("list = %+v, want %s then %s, both running", got, newer, older)
	}

	it.setNow(start.Add(90*time.Minute + 700*time.Millisecond))
	want := got[1]
	stoppedAt := "2030-05-01T11:30:00Z"
	want.StoppedAt = &stoppedAt
	same := func(name string, got experimentJSON) {
		t.Helper()
		if got.StoppedAt == nil || *got.StoppedAt != stoppedAt {
			t.Errorf("%s: %+v, want it stopped at %s", name, got, stoppedAt)
		}
		if got.StoppedAt = want.StoppedAt; got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	same("stop", it.stopExperiment(admin, older))
	it.setNow(start.Add(3 * time.Hour))
	same("second stop", it.stopExperiment(admin, older))
	got = list()
	same("list after the stop", got[1])
	if n := it.count(`SELECT count(*) FROM experiments WHERE key = $1
		AND started_at = date_trunc('second', started_at) AND stopped_at = date_trunc('second', stopped_at)`, older); n != 1 {
		t.Error("a stored time isn't cut to the second")
	}
	if got[0].StoppedAt != nil {
		t.Errorf("stopping one experiment stopped another: %+v", got[0])
	}

	// A pod whose clock is behind can't stop an experiment before its start.
	it.setNow(start.Add(-time.Second))
	if e := it.stopExperiment(admin, newer); e.StoppedAt == nil || *e.StoppedAt != e.StartedAt {
		t.Errorf("stopped by a slow clock: %+v, want the start", e)
	}
	for path, want := range map[string]int{"t-unknown": 404, "AB": 400} {
		if rec := authed("POST", "/admin/experiments/"+path+"/stop", admin).do(it.h); rec.Code != want {
			t.Errorf("stop %s: %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
}

// Spec 015 R10: no session is a 401 and a guest a 403, before the body, the
// key or the experiment is looked at, and neither changes anything.
func TestExperiments_R10_AdminOnly(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	_, guest := it.user("guest")
	key, unused := it.newExperiment(admin), it.experimentKey("t-")
	for name, request := range map[string]func(token string) req{
		"create":                func(token string) req { return postExperiment(token, experimentJSONBody(unused)) },
		"create, bad body":      func(token string) req { return postExperiment(token, "nope") },
		"plan":                  func(token string) req { return postPlan(token, experimentJSONBody(unused)) },
		"plan, bad body":        func(token string) req { return postPlan(token, "nope") },
		"list":                  func(token string) req { return authed("GET", "/admin/experiments", token) },
		"stop":                  func(token string) req { return authed("POST", "/admin/experiments/"+key+"/stop", token) },
		"stop, bad key":         func(token string) req { return authed("POST", "/admin/experiments/AB/stop", token) },
		"stop, unknown key":     func(token string) req { return authed("POST", "/admin/experiments/t-unknown/stop", token) },
		"results":               func(token string) req { return authed("GET", "/admin/experiments/"+key+"/results", token) },
		"results, bad key":      func(token string) req { return authed("GET", "/admin/experiments/AB/results", token) },
		"results, unknown key":  func(token string) req { return authed("GET", "/admin/experiments/t-unknown/results", token) },
		"create, body too long": func(token string) req { return postExperiment(token, strings.Repeat("x", 5000)) },
	} {
		if rec := request("").do(it.h); rec.Code != 401 {
			t.Errorf("%s without a session: %d %s", name, rec.Code, rec.Body)
		}
		if rec := request(guest).do(it.h); rec.Code != 403 {
			t.Errorf("%s as a guest: %d %s", name, rec.Code, rec.Body)
		}
	}
	if n := it.count(`SELECT count(*) FROM experiments WHERE key = $1 OR key = $2 AND stopped_at IS NOT NULL`, unused, key); n != 0 {
		t.Errorf("a refused request created or stopped an experiment")
	}
}

// Spec 015 R17: only simulate may use sim- keys, every answer with an
// experiment says whether it is simulated, and visitors never enter one.
func TestSimulated_R17_KeptApart(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	real, simulated := it.newExperiment(admin), it.experimentKey("sim-")
	rec := postExperiment(admin, experimentJSONBody(simulated)).do(it.h)
	if e := decodeError(t, rec.Body); rec.Code != 400 || e.Details == nil || e.Details.Field != "key" {
		t.Errorf("create %s: %d %s", simulated, rec.Code, rec.Body)
	}
	// Like simulate's: stopped from the start.
	_, err := it.pool.Exec(context.Background(), `
		INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		                         planned_control, planned_treatment, started_at, stopped_at)
		VALUES ($1, 'Simulated visitors.', 50, 1000, 200, 3841, 3841, '2030-01-01', '2030-01-30')`, simulated)
	it.must(err)

	rec = expose(simulated, testVisitor).do(it.h)
	if rec.Code != 409 || decodeError(t, rec.Body).Error != "experiment_stopped" || len(it.exposures(simulated)) != 0 {
		t.Errorf("exposure to a simulated experiment: %d %s", rec.Code, rec.Body)
	}
	if rec := assignments(testVisitor).do(it.h); !strings.Contains(rec.Body.String(), real) || strings.Contains(rec.Body.String(), simulated) {
		t.Errorf("assignments: %s, want %s without %s", rec.Body, real, simulated)
	}

	for key, want := range map[string]bool{real: false, simulated: true} {
		if e := it.stopExperiment(admin, key); e.Simulated != want {
			t.Errorf("stop %s: simulated %v", key, e.Simulated)
		}
		rec := authed("GET", "/admin/experiments/"+key+"/results", admin).do(it.h)
		var result struct{ Data experimentResultJSON }
		it.must(json.Unmarshal(rec.Body.Bytes(), &result))
		if got := result.Data.Experiment; got.Key != key || got.Simulated != want {
			t.Errorf("results of %s: %d %s", key, rec.Code, rec.Body)
		}
		// simulate prints the same body, only indented.
		res, err := experiment.NewRepository(it.pool).Results(context.Background(), key, time.Now())
		it.must(err)
		var printed, compact bytes.Buffer
		it.must(PrintExperimentResult(&printed, res))
		it.must(json.Compact(&compact, printed.Bytes()))
		if got, want := compact.String(), strings.TrimSpace(rec.Body.String()); got != want {
			t.Errorf("printed %s, answered %s", got, want)
		}
		rec = authed("GET", "/admin/experiments", admin).do(it.h)
		var body struct{ Data []experimentJSON }
		it.must(json.Unmarshal(rec.Body.Bytes(), &body))
		i := slices.IndexFunc(body.Data, func(e experimentJSON) bool { return e.Key == key })
		if i < 0 || body.Data[i].Simulated != want {
			t.Errorf("list: %s missing, or simulated isn't %v", key, want)
		}
	}
}

// Spec 015 R11: until the verdict, the answer says how many visitors each
// variant has, but only how many booked in both together. An experiment that
// was stopped by then never gets a verdict. The whole body is compared, so no
// other field can tell.
func TestResults_R11_NothingToPeekAt(t *testing.T) {
	it := newHoldIntegration(t, false)
	_, admin := it.user("admin")
	now := time.Date(2030, 5, 20, 12, 0, 0, 700e6, time.UTC)
	it.setNow(now)
	full := now.Truncate(time.Second).Add(-7*24*time.Hour - time.Hour) // the last exposure whose verdict is due now

	for _, tc := range []struct {
		name               string
		control, treatment int       // visitors, of 5 and 3 planned
		last               time.Time // of the exposures
		stopped            bool
		want               string // after the experiment
	}{
		{"filling", 4, 3, full, false,
			`"verdict":"collecting","visitors":{"control":4,"treatment":3},"booked":4,"resultAt":null,"splitPValue":%s,"test":null`},
		{"full, a second too early", 5, 3, full.Add(time.Second), false,
			`"verdict":"collecting","visitors":{"control":5,"treatment":3},"booked":4,"resultAt":"2030-05-20T12:00:01Z","splitPValue":%s,"test":null`},
		{"stopped while filling", 4, 3, full, true,
			`"verdict":"stopped_early","visitors":{"control":4,"treatment":3},"booked":4,"resultAt":null,"splitPValue":%s,"test":null`},
		{"stopped when full, too early", 5, 3, full.Add(time.Second), true,
			`"verdict":"stopped_early","visitors":{"control":5,"treatment":3},"booked":4,"resultAt":null,"splitPValue":%s,"test":null`},
		{"due", 5, 3, full, false,
			`"verdict":"treatment_better","visitors":{"control":5,"treatment":3},"booked":4,"resultAt":"2030-05-20T12:00:00Z","splitPValue":%s,` +
				`"test":{"control":{"visitors":5,"booked":1,"rate":0.2},"treatment":{"visitors":3,"booked":3,"rate":1},"difference":0.8,%s}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := it.experimentKey("t-")
			_, err := it.pool.Exec(context.Background(), `
				INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
				                         planned_control, planned_treatment, started_at)
				VALUES ($1, 'd', 40, 1000, 200, 5, 3, '2030-05-01')`, key)
			it.must(err)
			t.Cleanup(func() {
				_, err := it.pool.Exec(context.Background(), `DELETE FROM visitor_bookings WHERE visitor_id IN (
					SELECT x.visitor_id FROM experiment_exposures x JOIN experiments e ON e.id = x.experiment_id WHERE e.key = $1)`, key)
				it.must(err)
			})
			for i := range tc.control + tc.treatment {
				variant, booked := experiment.Control, i == 0 // one of the control books, and all of the treatment
				if i >= tc.control {
					variant, booked = experiment.Treatment, true
				}
				_, err := it.pool.Exec(context.Background(), `
					WITH x AS (
						INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
						SELECT id, gen_random_uuid(), $2, $3 FROM experiments WHERE key = $1 RETURNING visitor_id, exposed_at)
					INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at)
					SELECT gen_random_uuid(), visitor_id, exposed_at + interval '1 hour' FROM x WHERE $4`, key, variant, tc.last, booked)
				it.must(err)
			}
			if tc.stopped {
				it.stopExperiment(admin, key)
			}

			rec := authed("GET", "/admin/experiments/"+key+"/results", admin).do(it.h)
			var body struct {
				Data map[string]json.RawMessage
			}
			it.must(json.Unmarshal(rec.Body.Bytes(), &body))
			number := func(v any) string {
				b, err := json.Marshal(v)
				it.must(err)
				return string(b)
			}
			args := []any{number(experiment.SplitPValue(experiment.Counts{Control: tc.control, Treatment: tc.treatment}, 40))}
			if strings.Count(tc.want, "%s") == 2 {
				z := experiment.ZTest(experiment.Counts{Control: 5, Treatment: 3}, experiment.Counts{Control: 1, Treatment: 3})
				args = append(args, fmt.Sprintf(`"low":%s,"high":%s,"pValue":%s`, number(z.Low), number(z.High), number(z.PValue)))
			}
			want := `{"data":{"experiment":` + string(body.Data["experiment"]) + `,` + fmt.Sprintf(tc.want, args...) + "}}\n"
			if rec.Code != 200 || rec.Body.String() != want {
				t.Errorf("%d %swant %s", rec.Code, rec.Body, want)
			}
			if e := decodeExperiment(t, []byte(`{"data":`+string(body.Data["experiment"])+`}`)); e.Key != key || (e.StoppedAt != nil) != tc.stopped {
				t.Errorf("experiment %+v", e)
			}
		})
	}
	for path, want := range map[string]int{"t-unknown": 404, "AB": 400} {
		if rec := authed("GET", "/admin/experiments/"+path+"/results", admin).do(it.h); rec.Code != want {
			t.Errorf("results of %s: %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
}
