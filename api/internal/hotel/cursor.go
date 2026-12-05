package hotel

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Keyset pagination (spec 003 R8–R11).
//
// Every sort order is one ascending number, sort_key (see searchSQL). The
// next page is "rows where (sort_key, id) > (last sort_key, last id)". The
// client gets that position as an opaque cursor: base64url-encoded JSON that
// it must send back unchanged and never build or parse itself.

const (
	cursorVersion   = 1
	maxCursorLength = 256
)

// sort_key as exact decimal text: up to 12 digits and 2 decimals, maybe negative.
var cursorKeyRe = regexp.MustCompile(`^-?[0-9]{1,12}(\.[0-9]{1,2})?$`)

// Cursor is the position after the last row of a page.
type Cursor struct {
	Key string // sort_key of the last row, as exact decimal text
	ID  int64  // id of the last row
}

type cursorJSON struct {
	V      *int    `json:"v"`  // format version
	Key    *string `json:"k"`  // sort_key of the last row
	ID     *int64  `json:"id"` // id of the last row
	Search *string `json:"f"`  // fingerprint of the search (R10)
}

// EncodeCursor returns the opaque cursor for the position after c in the
// search p.
func EncodeCursor(c Cursor, p SearchParams) string {
	v, fp := cursorVersion, fingerprint(p)
	b, _ := json.Marshal(cursorJSON{V: &v, Key: &c.Key, ID: &c.ID, Search: &fp}) // cannot fail
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeCursor checks everything about a cursor except which search it
// belongs to (R11). It returns the fingerprint so the caller can check that (R10).
func decodeCursor(s string) (Cursor, string, bool) {
	if len(s) > maxCursorLength {
		return Cursor{}, "", false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Cursor{}, "", false
	}
	var cj cursorJSON
	if err := json.Unmarshal(b, &cj); err != nil {
		return Cursor{}, "", false
	}
	if cj.V == nil || *cj.V != cursorVersion || cj.Key == nil || cj.ID == nil || cj.Search == nil {
		return Cursor{}, "", false
	}
	// Checked here so a hand-edited "k":"abc" or "NaN" never reaches Postgres.
	if !cursorKeyRe.MatchString(*cj.Key) || *cj.ID < 1 {
		return Cursor{}, "", false
	}
	return Cursor{Key: *cj.Key, ID: *cj.ID}, *cj.Search, true
}

// fingerprint identifies a search, so a cursor can't be replayed against a
// different one (R10). It hashes a JSON array of the validated, normalized
// fields with defaults filled in. JSON, not "a|b|c", so a city containing
// the separator can't make two searches look alike. Limit is left out: page
// size may change between pages.
func fingerprint(p SearchParams) string {
	b, _ := json.Marshal([]any{ // cannot fail: only strings, numbers and nil
		cursorVersion,
		strings.ToLower(p.City),
		p.CheckIn.Format(dateLayout),
		p.CheckOut.Format(dateLayout),
		p.Guests,
		p.MinPrice,
		p.MaxPrice,
		p.Stars,
		p.MinRating,
		string(p.Sort),
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

// Page trims a result set fetched with Limit+1 rows to Limit and returns the
// cursor for the next page, or nil on the last page (R8). It fails rather
// than hand out a cursor the API would itself reject: a row without a valid
// SortKey means the searcher didn't fill it in.
func Page(rows []Result, p SearchParams) ([]Result, *string, error) {
	limit := p.pageSize()
	if len(rows) <= limit {
		return rows, nil, nil
	}
	rows = rows[:limit]
	last := rows[len(rows)-1]
	if !cursorKeyRe.MatchString(last.SortKey) || last.ID < 1 {
		return nil, nil, errors.New("page: last row has no valid sort key for a cursor")
	}
	next := EncodeCursor(Cursor{Key: last.SortKey, ID: last.ID}, p)
	return rows, &next, nil
}
