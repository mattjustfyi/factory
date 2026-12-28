package chat

import (
	_ "embed"
	"io/fs"
	"strings"
	"time"

	graphfiles "github.com/mattjustfyi/factory/graph"
)

//go:embed prompt.md
var instructions string

// systemPrompt is the instructions, the graph's schema and the example
// queries. It's the same for every question, so that it can be cached: nothing
// that changes, such as the time, belongs in it.
func systemPrompt() string {
	var b strings.Builder
	b.WriteString(instructions)
	b.WriteString("\n# The schema\n\n")
	b.WriteString(graphfiles.Schema)
	b.WriteString("\n# Example queries\n")
	// The files are embedded and Glob sorts them, so neither call can fail and
	// the order never changes.
	files, _ := fs.Glob(graphfiles.Queries, "queries/*.graphql")
	for _, file := range files {
		query, _ := fs.ReadFile(graphfiles.Queries, file)
		b.WriteString("\n")
		b.Write(query)
	}
	return b.String()
}

// timeNote tells Claude the time a question was asked, in the visitor's time
// zone. zone is a name such as Europe/London, from the browser; one that isn't
// known counts as UTC.
func timeNote(now time.Time, zone string) string {
	loc, err := time.LoadLocation(zone)
	// "Local" would be the server's own zone.
	if err != nil || zone == "Local" {
		loc = time.UTC
	}
	return "The time now is " + now.In(loc).Format("Monday 2 January 2006, 15:04:05 -07:00") +
		" (" + loc.String() + "), or " + now.UTC().Format(time.RFC3339) + " in UTC."
}
