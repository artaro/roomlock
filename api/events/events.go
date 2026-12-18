// Package events holds the contract of the messages Roomlock publishes
// (spec 012 section 6.3): the JSON Schema of a booking event, embedded so
// every binary carries it, and a validator compiled from it.
//
// Producer tests and the consumers validate against the same file, as the
// HTTP contract test does with api/openapi.yaml.
package events

import (
	"bytes"
	_ "embed"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Topic is where booking events are published.
const Topic = "booking-events"

// Event types (outbox_events.event_type and the message's "type").
const (
	TypeConfirmed = "booking.confirmed"
	TypeCancelled = "booking.cancelled"
)

// Version is the only message version this code writes and reads.
const Version = 1

//go:embed booking-event.v1.schema.json
var schemaJSON []byte

const schemaURL = "https://roomlock.dev/events/booking-event.v1.schema.json"

var (
	once      sync.Once
	schema    *jsonschema.Schema
	schemaErr error
)

func compiled() (*jsonschema.Schema, error) {
	once.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
		if err != nil {
			schemaErr = fmt.Errorf("events: schema: %w", err)
			return
		}
		c := jsonschema.NewCompiler()
		c.DefaultDraft(jsonschema.Draft2020)
		// format is only an annotation in 2020-12 unless asserted (spec 012 section 6.3).
		c.AssertFormat()
		if err := c.AddResource(schemaURL, doc); err != nil {
			schemaErr = fmt.Errorf("events: schema: %w", err)
			return
		}
		schema, schemaErr = c.Compile(schemaURL)
	})
	return schema, schemaErr
}

// Validate checks one message value against the booking event schema.
// Numbers are decoded with UseNumber (jsonschema.UnmarshalJSON), so an ID of
// 2^63-1 is not rounded up past the schema's maximum by a float64.
func Validate(value []byte) error {
	s, err := compiled()
	if err != nil {
		return err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(value))
	if err != nil {
		return fmt.Errorf("not valid JSON: %w", err)
	}
	return s.Validate(doc)
}
