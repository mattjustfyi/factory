package audit

import (
	"bufio"
	"strings"

	graphfiles "github.com/mattjustfyi/factory/graph"
)

// recordTypes are the graph's types, such as JobOrder.
//
// mirrorLinks are the other side of a link that's shown already, so a history
// leaves them out: every list, such as WorkRequest.jobOrders, which mirrors
// JobOrder.workRequest, and a job's link to its response.
var recordTypes, mirrorLinks = readSchema(graphfiles.Schema)

func readSchema(schema string) (types, mirrors []string) {
	mirrors = []string{"JobOrder.jobResponse"}
	var current string
	for lines := bufio.NewScanner(strings.NewReader(schema)); lines.Scan(); {
		words := strings.Fields(lines.Text())
		switch {
		case len(words) == 3 && words[0] == "type":
			current = words[1]
			types = append(types, current)
		case len(words) > 0 && words[0] == "}":
			current = ""
		case len(words) > 1 && current != "" && strings.HasPrefix(words[1], "["):
			mirrors = append(mirrors, current+"."+strings.TrimSuffix(words[0], ":"))
		}
	}
	return types, mirrors
}
