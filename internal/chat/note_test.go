package chat

import (
	"errors"
	"testing"
)

func TestCheckNote(t *testing.T) {
	const add = `mutation($changeNote: String!) { addMaterialLot(input: [{id: "a", quantity: 1, changeNote: $changeNote}]) { numUids } }`
	const update = `mutation($changeNote: String!) { updateMaterialLot(input: {filter: {id: {eq: "a"}}, set: {quantity: 1, changeNote: $changeNote}}) { numUids } }`
	for name, tt := range map[string]struct {
		query  string
		vars   map[string]any
		needed bool
		err    error
	}{
		"query":              {query: `{ queryMaterialLot { id changeNote } }`},
		"add":                {query: add, needed: true},
		"update":             {query: update, needed: true},
		"one input object":   {query: `mutation($changeNote: String!) { addMaterialLot(input: {id: "a", changeNote: $changeNote}) { numUids } }`, needed: true},
		"other variables":    {query: add, vars: map[string]any{"q": 1.0}, needed: true},
		"delete":             {query: `mutation { deleteMaterialLot(filter: {id: {eq: "a"}}) { numUids } }`},
		"no note":            {query: `mutation { addMaterialLot(input: [{id: "a"}]) { numUids } }`, err: errNoNote},
		"input in variables": {query: `mutation($l: [AddMaterialLotInput!]!) { addMaterialLot(input: $l) { numUids } }`, vars: map[string]any{"l": []any{map[string]any{"id": "a"}}}, err: errNoNote},
		"second has none": {query: `mutation($changeNote: String!) { a: addMaterialLot(input: [{id: "a", changeNote: $changeNote}]) { numUids }
			b: addMaterialLot(input: [{id: "b"}]) { numUids } }`, err: errNoNote},
		"only removes it":  {query: `mutation($changeNote: String!) { updateMaterialLot(input: {filter: {}, remove: {changeNote: $changeNote}}) { numUids } }`, err: errNoNote},
		"only nested":      {query: `mutation($changeNote: String!) { addMaterialLot(input: [{id: "a", x: {changeNote: $changeNote}}]) { numUids } }`, err: errNoNote},
		"written out":      {query: `mutation { addMaterialLot(input: [{id: "a", changeNote: "hub"}]) { numUids } }`, err: errOwnNote},
		"written nested":   {query: `mutation($changeNote: String!) { addMaterialLot(input: [{id: "a", changeNote: $changeNote, x: [{changeNote: "hub"}]}]) { numUids } }`, err: errOwnNote},
		"set twice":        {query: `mutation($changeNote: String!) { addMaterialLot(input: [{changeNote: $changeNote, changeNote: "hub"}]) { numUids } }`, err: errOwnNote},
		"another variable": {query: `mutation($n: String!) { addMaterialLot(input: [{id: "a", changeNote: $n}]) { numUids } }`, vars: map[string]any{"n": "hub"}, err: errOwnNote},
		"value given":      {query: add, vars: map[string]any{"changeNote": "hub"}, err: errOwnNote},
		"value nested":     {query: add, vars: map[string]any{"l": []any{map[string]any{"changeNote": "hub"}}}, err: errOwnNote},
		"fragment":         {query: `mutation { ...f } fragment f on Mutation { addMaterialLot(input: [{id: "a"}]) { numUids } }`, err: errTooMixed},
		"inline fragment":  {query: `mutation { ... on Mutation { addMaterialLot(input: [{id: "a"}]) { numUids } } }`, err: errTooMixed},
		"two operations":   {query: `query a { x } ` + `mutation b { addMaterialLot(input: [{id: "a"}]) { numUids } }`, err: errTooMixed},
	} {
		t.Run(name, func(t *testing.T) {
			needed, err := checkNote(tt.query, tt.vars)
			if needed != tt.needed || !errors.Is(err, tt.err) {
				t.Errorf("got %v, %v; want %v, %v", needed, err, tt.needed, tt.err)
			}
		})
	}
	if _, err := checkNote(`mutation {`, nil); err == nil {
		t.Error("a query that can't be read was let through")
	}
}
