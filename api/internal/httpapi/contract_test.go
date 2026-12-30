package httpapi

// Contract test: every response the handlers send must match api/openapi.yaml.
//
// The review log's `api-contract` findings (docs/review-log.md) were status
// codes, error bodies and nullable fields that drifted from the OpenAPI file.
// This test makes that drift a CI failure instead of a review finding
// (prevention rule P6 in CONTRIBUTING.md). It is the Go twin of the web's
// Ajv fixture check (spec 005 R10).
//
// For each case it checks that:
//   - the status code is documented for the operation;
//   - the body is JSON and validates against that status's schema, read
//     straight from openapi.yaml (OpenAPI 3.1 schemas are JSON Schema 2020-12);
//   - the body has no field the schema doesn't declare (objects are made
//     strict here, so a new field must be added to the contract first).
//
// It also fails when a documented status of an operation is never exercised,
// so a new response in the contract needs a case here.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"

	"github.com/artaro/roomlock/api/internal/hotel"
)

const openAPIPath = "../../openapi.yaml"

// contract is openapi.yaml decoded into plain JSON values.
type contract struct {
	doc      map[string]any
	compiler *jsonschema.Compiler
}

func loadContract(t *testing.T) *contract {
	t.Helper()
	raw, err := os.ReadFile(openAPIPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("openapi.yaml: %v", err)
	}
	strictObjects(doc)
	// Round-trip through JSON so numbers and maps have the types jsonschema expects.
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var asJSON any
	if err := json.Unmarshal(b, &asJSON); err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	if err := c.AddResource("openapi.json", asJSON); err != nil {
		t.Fatal(err)
	}
	return &contract{doc: asJSON.(map[string]any), compiler: c}
}

// strictObjects sets additionalProperties: false on every schema that lists
// properties and doesn't say otherwise, so an undocumented field fails.
// Only this test's copy changes; openapi.yaml itself stays open for clients.
func strictObjects(v any) {
	switch n := v.(type) {
	case map[string]any:
		if _, ok := n["properties"].(map[string]any); ok {
			if _, set := n["additionalProperties"]; !set {
				n["additionalProperties"] = false
			}
		}
		for _, child := range n {
			strictObjects(child)
		}
	case []any:
		for _, child := range n {
			strictObjects(child)
		}
	}
}

// pointer escapes one JSON Pointer token (RFC 6901).
func pointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}

func (c *contract) operation(path, method string) map[string]any {
	paths, _ := c.doc["paths"].(map[string]any)
	item, _ := paths[path].(map[string]any)
	op, _ := item[strings.ToLower(method)].(map[string]any)
	return op
}

// methods lists the HTTP methods the contract documents for a path.
func (c *contract) methods(path string) []string {
	paths, _ := c.doc["paths"].(map[string]any)
	item, _ := paths[path].(map[string]any)
	var out []string
	for _, m := range []string{"get", "post", "put", "patch", "delete"} {
		if _, ok := item[m]; ok {
			out = append(out, strings.ToUpper(m))
		}
	}
	return out
}

// statuses lists the response codes the contract documents for an operation.
func (c *contract) statuses(path, method string) []string {
	responses, _ := c.operation(path, method)["responses"].(map[string]any)
	out := make([]string, 0, len(responses))
	for code := range responses {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// check validates one recorded response against the contract.
func (c *contract) check(path, method string, rec *httptest.ResponseRecorder) error {
	op := c.operation(path, method)
	if op == nil {
		return fmt.Errorf("%s %s is not in openapi.yaml", method, path)
	}
	code := fmt.Sprint(rec.Code)
	responses, _ := op["responses"].(map[string]any)
	resp, ok := responses[code].(map[string]any)
	if !ok {
		return fmt.Errorf("status %s is not documented for %s %s (documented: %v); body %s",
			code, method, path, c.statuses(path, method), rec.Body)
	}
	// A response documented with no content (204) must have no body.
	if _, hasRef := resp["$ref"]; !hasRef && resp["content"] == nil {
		if rec.Body.Len() != 0 {
			return fmt.Errorf("status %s of %s %s documents no body, got %q", code, method, path, rec.Body)
		}
		return nil
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return fmt.Errorf("Content-Type = %q, want application/json", ct)
	}

	// Follow a $ref to components/responses, then point at the JSON schema.
	loc := "openapi.json#/paths/" + pointer(path) + "/" + strings.ToLower(method) + "/responses/" + code
	if ref, ok := resp["$ref"].(string); ok {
		loc = "openapi.json" + ref
	}
	if err := c.checkHeaders(loc, rec.Header()); err != nil {
		return err
	}
	schema, err := c.compiler.Compile(loc + "/content/application~1json/schema")
	if err != nil {
		return fmt.Errorf("compile schema at %s: %w", loc, err)
	}
	body, err := jsonschema.UnmarshalJSON(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		return fmt.Errorf("body is not JSON: %w: %s", err, rec.Body)
	}
	if err := schema.Validate(body); err != nil {
		return fmt.Errorf("body doesn't match openapi.yaml: %w\nbody: %s", err, rec.Body)
	}
	return nil
}

// checkHeaders validates the headers that the response at loc documents as
// required. Their values are read as JSON, which is enough for numbers.
func (c *contract) checkHeaders(loc string, got http.Header) error {
	var node any = c.doc
	for _, token := range strings.Split(strings.TrimPrefix(loc, "openapi.json#/"), "/") {
		m, _ := node.(map[string]any)
		node = m[strings.NewReplacer("~1", "/", "~0", "~").Replace(token)]
	}
	resp, _ := node.(map[string]any)
	headers, _ := resp["headers"].(map[string]any)
	for name, h := range headers {
		if spec, _ := h.(map[string]any); spec["required"] != true {
			continue
		}
		schema, err := c.compiler.Compile(loc + "/headers/" + pointer(name) + "/schema")
		if err != nil {
			return fmt.Errorf("compile schema of header %s: %w", name, err)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(got.Get(name)))
		if err != nil {
			return fmt.Errorf("header %s = %q, want a JSON value: %w", name, got.Get(name), err)
		}
		if err := schema.Validate(v); err != nil {
			return fmt.Errorf("header %s doesn't match openapi.yaml: %w", name, err)
		}
	}
	return nil
}

func TestContract_ResponsesMatchOpenAPI(t *testing.T) {
	c := loadContract(t)

	rating, lat, total := 8.7, 13.75, "4800.00"
	summaries := []hotel.Result{
		{ID: 1, Name: "Riverside", City: "Bangkok", Stars: 4, Rating: &rating, FromPrice: "2400.00", SortKey: "-8.7"},
		{ID: 2, Name: "New place", City: "Bangkok", Stars: 3, FromPrice: "1800.50", SortKey: "-0"}, // rating null
		{ID: 3, Name: "Extra row", City: "Bangkok", Stars: 5, FromPrice: "9000.00", SortKey: "-0"},
	}
	detail := hotel.HotelDetail{ID: 42, Name: "Riverside", City: "Bangkok", Stars: 4, Rating: &rating,
		Description: "By the river", Lat: &lat, Lng: &lat, RoomTypes: []hotel.RoomType{
			{ID: 7, Name: "Deluxe", Capacity: 2, BasePrice: "2400.00",
				Availability: &hotel.Availability{Available: true, RoomsLeft: 3, TotalPrice: &total}},
			{ID: 8, Name: "Suite", Capacity: 4, BasePrice: "6000.00",
				Availability: &hotel.Availability{Available: false, RoomsLeft: 0}}, // totalPrice null
		}}
	noDates := hotel.HotelDetail{ID: 43, Name: "Unknown spot", City: "Phuket", Stars: 2, // rating, lat, lng null
		RoomTypes: []hotel.RoomType{{ID: 9, Name: "Standard", Capacity: 2, BasePrice: "900.00"}}} // availability null
	dbDown := errors.New("pq: connection refused")

	const search = "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12"
	hotelCases := []struct {
		name, path, url string
		hotels          *fakeSearcher
		want            int
	}{
		{"search: page with a next cursor and a null rating", "/hotels", search + "&limit=2", &fakeSearcher{results: summaries}, 200},
		{"search: last page", "/hotels", search, &fakeSearcher{results: summaries[:1]}, 200},
		{"search: no results", "/hotels", search, &fakeSearcher{}, 200},
		{"search: missing city", "/hotels", "/hotels?checkIn=2027-01-10&checkOut=2027-01-12", &fakeSearcher{}, 400},
		{"search: bad filter", "/hotels", search + "&stars=6", &fakeSearcher{}, 400},
		{"search: repeated parameter", "/hotels", search + "&sort=rating&sort=price_asc", &fakeSearcher{}, 400},
		{"search: forged cursor", "/hotels", search + "&cursor=nope", &fakeSearcher{}, 400},
		{"search: database error", "/hotels", search, &fakeSearcher{err: dbDown}, 500},

		{"detail: with dates", "/hotels/{id}", "/hotels/42?checkIn=2027-01-10&checkOut=2027-01-12&guests=2", &fakeSearcher{detail: detail}, 200},
		{"detail: without dates", "/hotels/{id}", "/hotels/43", &fakeSearcher{detail: noDates}, 200},
		{"detail: no room types", "/hotels/{id}", "/hotels/44", &fakeSearcher{detail: hotel.HotelDetail{ID: 44, Name: "Empty", City: "Krabi", Stars: 1}}, 200},
		{"detail: bad id", "/hotels/{id}", "/hotels/abc", &fakeSearcher{}, 400},
		{"detail: only checkIn", "/hotels/{id}", "/hotels/42?checkIn=2027-01-10", &fakeSearcher{}, 400},
		{"detail: unknown hotel", "/hotels/{id}", "/hotels/999999", &fakeSearcher{err: hotel.ErrNotFound}, 404},
		{"detail: database error", "/hotels/{id}", "/hotels/42", &fakeSearcher{err: dbDown}, 500},
	}

	cases := append(authContractCases(t), holdContractCases(t)...)
	cases = append(cases, bookingContractCases(t)...)
	cases = append(cases, experimentContractCases(t)...)
	for _, tc := range hotelCases {
		cases = append(cases, contractCase{tc.name, tc.path, newTestRouter(tc.hotels), req{method: http.MethodGet, path: tc.url}, tc.want})
	}

	seen := map[string]bool{}
	ran := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ran++
			runContractCase(t, c, tc)
			seen[tc.q.method+" "+tc.path+" "+fmt.Sprint(tc.want)] = true
		})
	}

	// Every documented response of every operation, for every method, is
	// exercised above. Skipped when -run picked only some of the cases.
	if ran < len(cases) {
		return
	}
	paths, _ := c.doc["paths"].(map[string]any)
	for path := range paths {
		for _, method := range c.methods(path) {
			for _, code := range c.statuses(path, method) {
				if !seen[method+" "+path+" "+code] {
					t.Errorf("openapi.yaml documents %s for %s %s, but no case here produces it", code, method, path)
				}
			}
		}
	}
}

// contractCase is one request whose response is checked against the contract.
type contractCase struct {
	name, path string // path as written in openapi.yaml
	h          http.Handler
	q          req
	want       int
}

func runContractCase(t *testing.T, c *contract, tc contractCase) {
	t.Helper()
	rec := tc.q.do(tc.h)
	if rec.Code != tc.want {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body)
	}
	if err := c.check(tc.path, tc.q.method, rec); err != nil {
		t.Fatal(err)
	}
}

// authContractCases produce every documented status of the spec 008 endpoints.
func authContractCases(t *testing.T) []contractCase {
	t.Helper()
	svc := newFakeAuth()
	svc.addUser("guest@example.com", "validpassword12", "guest")
	svc.addUser("admin@example.com", "validpassword12", "admin")
	guest, admin := svc.addSession(t, "guest@example.com"), svc.addSession(t, "admin@example.com")
	h := authRouter(svc, nil, true)
	down := newFakeAuth()
	down.err = errDBDown
	hDown := authRouter(down, nil, true)
	creds := credsBody("new@example.com", "validpassword12")
	limited := func(q req) http.Handler { // spec 021: q's bucket is already empty
		h := limitedRouter(svc, func() time.Time { return authNow })
		for range 10 {
			q.do(h)
		}
		return h
	}
	bad := req{method: "POST", path: "/auth/signup", body: "{}"}
	badLogin := req{method: "POST", path: "/auth/login", body: "{}"}

	return []contractCase{
		{"signup: created", "/auth/signup", h, req{method: "POST", path: "/auth/signup", body: creds}, 201},
		{"signup: bad email", "/auth/signup", h, req{method: "POST", path: "/auth/signup", body: credsBody("nope", "validpassword12")}, 400},
		{"signup: taken", "/auth/signup", h, req{method: "POST", path: "/auth/signup", body: credsBody("guest@example.com", "validpassword12")}, 409},
		{"signup: too many", "/auth/signup", limited(bad), bad, 429},
		{"signup: database error", "/auth/signup", hDown, req{method: "POST", path: "/auth/signup", body: creds}, 500},
		{"login: ok", "/auth/login", h, req{method: "POST", path: "/auth/login", body: credsBody("guest@example.com", "validpassword12")}, 200},
		{"login: unknown field", "/auth/login", h, req{method: "POST", path: "/auth/login", body: `{"email":"a@b.co","password":"x","role":"admin"}`}, 400},
		{"login: wrong password", "/auth/login", h, req{method: "POST", path: "/auth/login", body: credsBody("guest@example.com", "wrong")}, 401},
		{"login: too many", "/auth/login", limited(badLogin), badLogin, 429},
		{"login: database error", "/auth/login", hDown, req{method: "POST", path: "/auth/login", body: creds}, 500},
		{"logout: no cookie", "/auth/logout", h, req{method: "POST", path: "/auth/logout"}, 204},
		{"logout: database error", "/auth/logout", hDown, req{method: "POST", path: "/auth/logout", cookies: cookie(guest)}, 500},
		{"me: ok", "/auth/me", h, req{method: "GET", path: "/auth/me", cookies: cookie(admin)}, 200},
		{"me: no cookie", "/auth/me", h, req{method: "GET", path: "/auth/me"}, 401},
		{"me: database error", "/auth/me", hDown, req{method: "GET", path: "/auth/me", cookies: cookie(guest)}, 500},
		{"admin summary: ok", "/admin/summary", h, req{method: "GET", path: "/admin/summary", cookies: cookie(admin)}, 200},
		{"admin summary: no cookie", "/admin/summary", h, req{method: "GET", path: "/admin/summary"}, 401},
		{"admin summary: guest", "/admin/summary", h, req{method: "GET", path: "/admin/summary", cookies: cookie(guest)}, 403},
		{"admin summary: database error", "/admin/summary", hDown, req{method: "GET", path: "/admin/summary", cookies: cookie(guest)}, 500},
	}
}

// Spec 008 R15: the auth and admin endpoints match the contract, and the
// checker catches drift in them, including a body on a 204.
func TestContract_R15_AuthAndAdminEndpoints(t *testing.T) {
	c := loadContract(t)
	// Spec 009 R13: the version is checked by the newest spec's contract
	// test only, so a version bump doesn't break this one.
	comps, _ := c.doc["components"].(map[string]any)
	schemes, _ := comps["securitySchemes"].(map[string]any)
	if sc, _ := schemes["sessionCookie"].(map[string]any); sc["type"] != "apiKey" || sc["in"] != "cookie" || sc["name"] != "roomlock_session" {
		t.Errorf("securitySchemes.sessionCookie = %v", schemes["sessionCookie"])
	}
	for _, tc := range authContractCases(t) {
		t.Run(tc.name, func(t *testing.T) { runContractCase(t, c, tc) })
	}

	respond := func(status int, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		if body != "" {
			rec.Header().Set("Content-Type", "application/json")
		}
		rec.WriteHeader(status)
		_, _ = rec.WriteString(body)
		return rec
	}
	const user = `"id":1,"email":"a@b.co","role":"guest"`
	for _, tc := range []struct {
		name, method, path string
		rec                *httptest.ResponseRecorder
	}{
		{"body on a 204", "POST", "/auth/logout", respond(204, `{}`)},
		{"401 on logout", "POST", "/auth/logout", respond(401, `{"error":"unauthorized"}`)},
		{"user without createdAt", "GET", "/auth/me", respond(200, `{"data":{`+user+`}}`)},
		{"unknown role", "GET", "/auth/me", respond(200, `{"data":{"id":1,"email":"a@b.co","role":"owner","createdAt":"2027-01-01T00:00:00Z"}}`)},
		{"password hash in the user", "POST", "/auth/login", respond(200, `{"data":{`+user+`,"createdAt":"2027-01-01T00:00:00Z","passwordHash":"x"}}`)},
		{"unknown error code", "POST", "/auth/login", respond(401, `{"error":"wrong_password"}`)},
		{"negative count", "GET", "/admin/summary", respond(200, `{"data":{"users":-1,"admins":0,"activeSessions":0}}`)},
		{"404 on admin summary", "GET", "/admin/summary", respond(404, `{"error":"not_found"}`)},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			if err := c.check(tc.path, tc.method, tc.rec); err == nil {
				t.Fatal("the contract accepted it")
			}
		})
	}
}

// The checker itself must catch drift, or the test above proves nothing.
func TestContract_CatchesDrift(t *testing.T) {
	c := loadContract(t)
	respond := func(status int, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(status)
		_, _ = rec.WriteString(body)
		return rec
	}
	for _, tc := range []struct {
		name, path string
		rec        *httptest.ResponseRecorder
		want       string
	}{
		{"undocumented status", "/hotels", respond(404, `{"error":"not_found"}`), "not documented"},
		{"unknown error code", "/hotels", respond(400, `{"error":"bad_input"}`), "match"},
		{"undocumented field", "/hotels/{id}", respond(404, `{"error":"not_found","trace":"x"}`), "match"},
		{"null where the contract forbids it", "/hotels", respond(200, `{"data":null,"meta":{"count":0,"nights":2,"nextCursor":null}}`), "match"},
		{"price as a number", "/hotels", respond(200, `{"data":[{"id":1,"name":"a","city":"b","stars":3,"rating":null,"fromPrice":10}],"meta":{"count":1,"nights":2,"nextCursor":null}}`), "match"},
		{"missing meta.nights", "/hotels/{id}", respond(200, `{"data":{"id":1,"name":"a","city":"b","stars":3,"rating":null,"description":"","lat":null,"lng":null,"roomTypes":[]},"meta":{}}`), "match"},
		{"missing Retry-After", "/auth/login", respond(429, `{"error":"too_many_requests"}`), "Retry-After"},
		{"not JSON", "/hotels", respond(500, `oops`), "not JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := http.MethodGet
			if tc.path == "/auth/login" {
				method = http.MethodPost
			}
			err := c.check(tc.path, method, tc.rec)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// Spec 020 R6: photo is a Photo object or null, and the new fields are required.
func TestContract_R6_PhotoNullAndObject(t *testing.T) {
	c := loadContract(t)
	photo := &hotel.Photo{URL: "/photos/hotel-07-1280.webp", SmallURL: "/photos/hotel-07-640.webp"}
	total := "4800.00"

	// Both shapes, from the real handlers.
	results := []hotel.Result{
		{ID: 1, Name: "With photo", City: "Bangkok", Stars: 4, FromPrice: "2400.00", Photo: photo, FreeCancellation: true, SortKey: "-0"},
		{ID: 2, Name: "No photo", City: "Bangkok", Stars: 3, FromPrice: "1800.00", BreakfastIncluded: true, SortKey: "-0"},
	}
	detail := hotel.HotelDetail{ID: 42, Name: "Riverside", City: "Bangkok", Stars: 4, Photo: photo,
		RoomTypes: []hotel.RoomType{
			{ID: 7, Name: "Deluxe", Capacity: 2, BasePrice: "2400.00", Photo: photo, FreeCancellation: true, BreakfastIncluded: true,
				Availability: &hotel.Availability{Available: true, RoomsLeft: 3, TotalPrice: &total}},
			{ID: 8, Name: "Suite", Capacity: 4, BasePrice: "6000.00"}, // photo and availability null
		}}
	for _, tc := range []struct{ name, path, url string }{
		{"search", "/hotels", "/hotels?city=Bangkok&checkIn=2027-01-10&checkOut=2027-01-12"},
		{"detail", "/hotels/{id}", "/hotels/42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := getPath(newTestRouter(&fakeSearcher{results: results, detail: detail}), tc.url)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d; body %s", rec.Code, rec.Body)
			}
			if err := c.check(tc.path, http.MethodGet, rec); err != nil {
				t.Fatal(err)
			}
			body := rec.Body.String()
			for _, want := range []string{`"photo":null`, `"smallUrl":"/photos/hotel-07-640.webp"`, `"freeCancellation":true`} {
				if !strings.Contains(body, want) {
					t.Errorf("body has no %s: %s", want, body)
				}
			}
		})
	}

	// And the contract rejects what it should.
	respond := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(http.StatusOK)
		_, _ = rec.WriteString(body)
		return rec
	}
	const meta = `"meta":{"count":1,"nights":2,"nextCursor":null}`
	for _, tc := range []struct{ name, summary string }{
		{"photo missing", `{"id":1,"name":"a","city":"b","stars":3,"rating":null,"fromPrice":"10.00","freeCancellation":false,"breakfastIncluded":false}`},
		{"perk missing", `{"id":1,"name":"a","city":"b","stars":3,"rating":null,"fromPrice":"10.00","photo":null,"freeCancellation":false}`},
		{"perk null", `{"id":1,"name":"a","city":"b","stars":3,"rating":null,"fromPrice":"10.00","photo":null,"freeCancellation":null,"breakfastIncluded":false}`},
		{"photo url off the photos path", `{"id":1,"name":"a","city":"b","stars":3,"rating":null,"fromPrice":"10.00","photo":{"url":"https://cdn.example/x.webp","smallUrl":"/photos/x-640.webp"},"freeCancellation":false,"breakfastIncluded":false}`},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			if err := c.check("/hotels", http.MethodGet, respond(`{"data":[`+tc.summary+`],`+meta+`}`)); err == nil {
				t.Fatal("the contract accepted it")
			}
		})
	}
}
