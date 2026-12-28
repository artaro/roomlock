// Package experiment runs A/B tests: which variant a visitor gets, how many
// visitors an experiment needs, and what its result says (spec 015).
package experiment

import (
	"crypto/sha256"
	"encoding/binary"
)

// The two variants. Control is the page as it is today.
const (
	Control   = "control"
	Treatment = "treatment"
)

// Assign puts a visitor in Control or Treatment. It reads no database: the
// same key, percentage and visitor always give the same variant. The key is
// part of the hash, so each experiment shuffles the visitors anew (R2).
func Assign(key string, treatmentPercent int, visitorID string) string {
	sum := sha256.Sum256([]byte(key + ":" + visitorID))
	if int(binary.BigEndian.Uint64(sum[:8])%100) < treatmentPercent {
		return Treatment
	}
	return Control
}
