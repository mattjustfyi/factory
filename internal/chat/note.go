package chat

import (
	"errors"
	"fmt"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

// noteField is the graph's field that says who made a change and why, and also
// the variable that Claude has to set it from.
const noteField = "changeNote"

// A mutation that these turn back never reaches the graph. Claude reads them,
// so they say what to do instead.
var (
	errNoNote   = errors.New("not run: every add or update must set changeNote to the variable $changeNote, in the mutation's own text: in one of an add's input objects, or in an update's set. Declare it as $changeNote: String!, and leave it out of the variables, as its value is filled in for you")
	errOwnNote  = errors.New("not run: changeNote can only be set to the variable $changeNote, whose value is filled in for you")
	errTooMixed = errors.New("not run: a mutation must be the document's only operation, with no fragments")
)

// checkNote makes sure a change that Claude writes carries the web app's note
// and no other, so Claude can't choose what the audit trail says about it. It
// reports whether the query needs the note's value.
//
// Dgraph commits each of a mutation's fields separately, so each needs the
// note. Deletes can't carry one: there's nothing left to write it on. They're
// let through for Dgraph to refuse, as neither role is allowed to delete.
func checkNote(query string, vars map[string]any) (bool, error) {
	doc, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil {
		return false, fmt.Errorf("not run: %w", err)
	}
	mutation := false
	for _, op := range doc.Operations {
		mutation = mutation || op.Operation == ast.Mutation
	}
	if !mutation {
		return false, nil
	}
	if len(doc.Operations) != 1 || len(doc.Fragments) > 0 {
		return false, errTooMixed
	}
	if hasNote(vars) {
		return false, errOwnNote
	}
	needed := false
	for _, s := range doc.Operations[0].SelectionSet {
		field, ok := s.(*ast.Field)
		if !ok {
			return false, errTooMixed
		}
		input := field.Arguments.ForName("input")
		if input == nil {
			continue // a delete
		}
		if ownNote(input.Value) {
			return false, errOwnNote
		}
		where := input.Value
		if strings.HasPrefix(field.Name, "update") {
			where = where.Children.ForName("set")
		}
		if !setsNote(where) {
			return false, errNoNote
		}
		needed = true
	}
	return needed, nil
}

// hasNote reports whether a changeNote is anywhere in a variable's value.
func hasNote(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for name, child := range v {
			if name == noteField || hasNote(child) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if hasNote(child) {
				return true
			}
		}
	}
	return false
}

// ownNote reports whether a changeNote anywhere in v is anything but the
// variable.
func ownNote(v *ast.Value) bool {
	for _, child := range v.Children {
		if child.Name == noteField && !isNote(child.Value) || ownNote(child.Value) {
			return true
		}
	}
	return false
}

func isNote(v *ast.Value) bool { return v.Kind == ast.Variable && v.Raw == noteField }

// setsNote reports whether v, an input object or a list of them, sets
// changeNote itself, not only on something nested in it.
func setsNote(v *ast.Value) bool {
	if v == nil {
		return false
	}
	for _, child := range v.Children {
		if v.Kind == ast.ListValue && setsNote(child.Value) || child.Name == noteField && isNote(child.Value) {
			return true
		}
	}
	return false
}
