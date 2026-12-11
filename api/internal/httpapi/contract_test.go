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
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		return fmt.Errorf("Content-Type = %q, want application/json", ct)
	}

	// Follow a $ref to components/responses, then point at the JSON schema.
	loc := "openapi.json#/paths/" + pointer(path) + "/" + strings.ToLower(method) + "/responses/" + code
	if ref, ok := resp["$ref"].(string); ok {
		loc = "openapi.json" + ref
	}
	schema, err := c.compiler.Compile(loc + "/content/application~1json/schema")
	if err != nil {
		return fmt.Errorf("compile schema at %s: %w", loc, err)
	}
	body, err := jsonschema.UnmarshalJSON(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		return fmt.Errorf("body is not JSON: %v: %s", err, rec.Body)
	}
	if err := schema.Validate(body); err != nil {
		return fmt.Errorf("body doesn't match openapi.yaml: %v\nbody: %s", err, rec.Body)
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
	cases := []struct {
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

	seen := map[string]bool{}
	ran := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ran++
			rec := getPath(newTestRouter(tc.hotels), tc.url)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body)
			}
			if err := c.check(tc.path, http.MethodGet, rec); err != nil {
				t.Fatal(err)
			}
			seen[tc.path+" "+fmt.Sprint(rec.Code)] = true
		})
	}

	// Every documented response of every operation is exercised above.
	// Skipped when -run picked only some of the cases.
	if ran < len(cases) {
		return
	}
	paths, _ := c.doc["paths"].(map[string]any)
	for path := range paths {
		for _, code := range c.statuses(path, http.MethodGet) {
			if !seen[path+" "+code] {
				t.Errorf("openapi.yaml documents %s for GET %s, but no case here produces it", code, path)
			}
		}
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
		{"not JSON", "/hotels", respond(500, `oops`), "not JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := c.check(tc.path, http.MethodGet, tc.rec)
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
