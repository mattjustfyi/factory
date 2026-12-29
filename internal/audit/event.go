// Package audit is the audit trail: it copies every change event from Dgraph
// into a PostgreSQL table that's only ever added to, and reads back what
// happened to an order, batch, lot or machine.
package audit

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// change is one of Dgraph's change events: one field of one node.
type change struct {
	commit    int64
	uid       int64
	field     string
	operation string
	value     string // JSON, as Dgraph sent it
	valueType string
	sentAt    time.Time
}

// parse reads an event from Dgraph's topic
// (https://github.com/dgraph-io/dgraph/blob/v25.5.2/worker/cdc.go).
func parse(message []byte, sentAt time.Time) (change, error) {
	var m struct {
		Meta struct {
			CommitTS int64 `json:"commit_ts"`
		} `json:"meta"`
		Type  string `json:"type"`
		Event struct {
			Operation string          `json:"operation"`
			UID       int64           `json:"uid"`
			Attr      string          `json:"attr"`
			Value     json.RawMessage `json:"value"`
			ValueType string          `json:"value_type"`
			Pred      string          `json:"pred"`
		} `json:"event"`
	}
	if err := json.Unmarshal(message, &m); err != nil {
		return change{}, fmt.Errorf("change event: %w", err)
	}
	c := change{commit: m.Meta.CommitTS, sentAt: sentAt, operation: m.Event.Operation}
	switch m.Type {
	case "mutation":
		if m.Event.UID == 0 || m.Event.Attr == "" || c.operation == "" {
			return change{}, errors.New("change event: no node, field or operation")
		}
		c.uid, c.field = m.Event.UID, m.Event.Attr
		c.value, c.valueType = string(m.Event.Value), m.Event.ValueType
	case "drop":
		c.operation, c.field, c.value = "drop-"+c.operation, m.Event.Pred, "null"
	default:
		return change{}, fmt.Errorf("change event: unknown type %q", m.Type)
	}
	if c.value == "" {
		c.value = "null"
	}
	// PostgreSQL can't store these. JSON's own text never has any, so only a
	// field's name could.
	c.field = clean(c.field)
	return c, nil
}

func clean(s string) string { return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "") }

// maxID is the longest ID kept for finding a record by. An index can't hold a
// very long one, and the chat's supervisor can choose a lot's ID.
const maxID = 500

func cutID(id string) string {
	id = clean(id)
	if len(id) > maxID {
		id = strings.ToValidUTF8(id[:maxID], "")
	}
	return id
}

// name returns the type and ID that c gives its node, if it sets the node's ID.
func (c change) name() (recordType, id string, ok bool) {
	recordType, field, _ := strings.Cut(c.field, ".")
	if field != "id" || c.operation != "set" || json.Unmarshal([]byte(c.value), &id) != nil {
		return "", "", false
	}
	return recordType, cutID(id), true
}
