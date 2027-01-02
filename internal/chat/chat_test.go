package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/mattjustfyi/factory/internal/graph"
)

// reply is one scripted reply from the fake Claude: text, a query to run on the
// graph or the audit trail, or a failure with just a status.
type reply struct {
	text   string
	query  string
	sql    string
	stop   string // instead of the usual stop reason
	status int
}

// fakeClaude answers each request with the next reply, as a stream, and keeps
// the requests' bodies.
type fakeClaude struct {
	*httptest.Server
	replies  []reply
	requests []request
}

type request struct {
	Model    string           `json:"model"`
	System   []map[string]any `json:"system"`
	Messages []struct {
		Role    string           `json:"role"`
		Content []map[string]any `json:"content"`
	} `json:"messages"`
	CacheControl map[string]any `json:"cache_control"`
}

func newFakeClaude(t *testing.T, replies ...reply) *fakeClaude {
	f := &fakeClaude{replies: replies}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req request
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("request body: %v", err)
		}
		f.requests = append(f.requests, req)
		if len(f.replies) == 0 {
			t.Error("one request too many")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		next := f.replies[0]
		f.replies = f.replies[1:]
		if next.status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(next.status)
			io.WriteString(w, `{"type":"error","error":{"type":"some_error","message":"secret detail"}}`)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		send := func(kind, data string) {
			fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, data)
		}
		send("message_start", `"message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":1}}`)
		stop := "end_turn"
		if next.query != "" {
			stop = "tool_use"
			in, _ := json.Marshal(map[string]any{"query": next.query, "variables": map[string]any{"n": 1}})
			partial, _ := json.Marshal(string(in))
			send("content_block_start", fmt.Sprintf(`"index":0,"content_block":{"type":"tool_use","id":"toolu_%d","name":"query_graph","input":{}}`, len(f.requests)))
			send("content_block_delta", fmt.Sprintf(`"index":0,"delta":{"type":"input_json_delta","partial_json":%s}`, partial))
		} else if next.sql != "" {
			stop = "tool_use"
			in, _ := json.Marshal(map[string]any{"sql": next.sql})
			partial, _ := json.Marshal(string(in))
			send("content_block_start", fmt.Sprintf(`"index":0,"content_block":{"type":"tool_use","id":"toolu_%d","name":"query_history","input":{}}`, len(f.requests)))
			send("content_block_delta", fmt.Sprintf(`"index":0,"delta":{"type":"input_json_delta","partial_json":%s}`, partial))
		} else {
			send("content_block_start", `"index":0,"content_block":{"type":"text","text":""}`)
			for _, word := range strings.SplitAfter(next.text, " ") {
				send("content_block_delta", fmt.Sprintf(`"index":0,"delta":{"type":"text_delta","text":%q}`, word))
			}
		}
		send("content_block_stop", `"index":0`)
		if next.stop != "" {
			stop = next.stop
		}
		send("message_delta", fmt.Sprintf(`"delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":5}`, stop))
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	t.Cleanup(f.Close)
	return f
}

// lastContent is the content of the last message in the n-th request.
func (f *fakeClaude) lastContent(n int) []map[string]any {
	messages := f.requests[n].Messages
	return messages[len(messages)-1].Content
}

// fakeGraph fails any query containing "bad", gives far too much for one
// containing "huge", refuses "{ change }", and answers the rest.
type fakeGraph struct {
	user    string
	queries []string
	vars    []map[string]any
}

func (f *fakeGraph) User() string { return f.user }

func (f *fakeGraph) Do(_ context.Context, query string, vars map[string]any, out any) error {
	f.queries = append(f.queries, query)
	f.vars = append(f.vars, vars)
	if strings.Contains(query, "bad") {
		return errors.New("graphql: no such field")
	}
	if strings.Contains(query, "{ change }") {
		return graph.Errors{{Message: "code = PermissionDenied desc = unauthorized to mutate following predicates: MaterialLot.quantity"}}
	}
	if strings.Contains(query, "huge") {
		return json.Unmarshal([]byte(`"`+strings.Repeat("x", maxResult)+`"`), out)
	}
	return json.Unmarshal([]byte(`{"flour":500}`), out)
}

// fakeHistory refuses a query containing "DELETE", and answers the rest.
type fakeHistory struct{ queries []string }

func (f *fakeHistory) Query(_ context.Context, sql string) (json.RawMessage, error) {
	f.queries = append(f.queries, sql)
	if strings.Contains(sql, "DELETE") {
		return nil, refusal{}
	}
	return json.RawMessage(`{"rows":[{"record_id":"flour-lot-0002"}]}`), nil
}

type refusal struct{}

func (refusal) Error() string { return "refused: only a SELECT is run" }
func (refusal) Refused() bool { return true }

func newChats(f *fakeClaude, g Querier) *Chats {
	return newRoleChats(f, map[string]Querier{"Viewer": g})
}

func newRoleChats(f *fakeClaude, roles map[string]Querier) *Chats {
	return New(roles, &fakeHistory{}, "test-key", "", option.WithBaseURL(f.URL), option.WithMaxRetries(0))
}

// ask sends a question and returns the status and, for a stream, its events.
func ask(t *testing.T, c *Chats, chat, text string) (int, []event) {
	t.Helper()
	return askAs(t, c, "Viewer", chat, text)
}

func askAs(t *testing.T, c *Chats, role, chat, text string) (int, []event) {
	t.Helper()
	body, _ := json.Marshal(question{Chat: chat, Question: text, Role: role, TimeZone: "Europe/London"})
	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(string(body))))
	if strings.Contains(rec.Body.String(), "secret detail") {
		t.Errorf("the page was sent Claude's own error: %s", rec.Body)
	}
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var events []event
	dec := json.NewDecoder(rec.Body)
	for dec.More() {
		var e event
		if err := dec.Decode(&e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	return rec.Code, events
}

// types is the events' types in order, with runs of text as one.
func types(events []event) string {
	var got []string
	for _, e := range events {
		if e.Type != "text" || len(got) == 0 || got[len(got)-1] != "text" {
			got = append(got, e.Type)
		}
	}
	return strings.Join(got, " ")
}

func text(events []event) string {
	var b strings.Builder
	for _, e := range events {
		if e.Type == "text" {
			b.WriteString(e.Text)
		}
	}
	return b.String()
}

func TestAnswer(t *testing.T) {
	claude := newFakeClaude(t, reply{query: "{ flour }"}, reply{text: "There is 500 kg left."})
	graph := &fakeGraph{}
	_, events := ask(t, newChats(claude, graph), "", "How much flour is left?")

	if got, want := types(events), "chat query result text done"; got != want {
		t.Errorf("events = %q, want %q", got, want)
	}
	if got := text(events); got != "There is 500 kg left." {
		t.Errorf("answer = %q", got)
	}
	if q := events[1]; q.Query != "{ flour }" || q.Variables["n"] != 1.0 {
		t.Errorf("query event = %+v", q)
	}
	if len(graph.queries) != 1 || graph.queries[0] != "{ flour }" {
		t.Errorf("queries run = %q", graph.queries)
	}

	first := claude.requests[0]
	if first.Model != DefaultModel {
		t.Errorf("model = %q", first.Model)
	}
	if first.System[0]["cache_control"] == nil || first.CacheControl == nil {
		t.Error("prompt caching is off")
	}
	if got := fmt.Sprint(claude.lastContent(0)); !strings.Contains(got, "How much flour") || !strings.Contains(got, "Europe/London") {
		t.Errorf("question sent = %s, want it with the time", got)
	}
	if got := fmt.Sprint(claude.lastContent(1)); !strings.Contains(got, `{"flour":500}`) {
		t.Errorf("result sent = %s", got)
	}
}

func TestFailedQueryIsRetried(t *testing.T) {
	claude := newFakeClaude(t, reply{query: "{ bad }"}, reply{query: "{ good }"}, reply{text: "Fixed."})
	graph := &fakeGraph{}
	_, events := ask(t, newChats(claude, graph), "", "Flour?")

	if got, want := types(events), "chat query result query result text done"; got != want {
		t.Errorf("events = %q, want %q", got, want)
	}
	if events[2].Error == "" || events[2].Refused || events[4].Error != "" {
		t.Errorf("results = %+v, %+v", events[2], events[4])
	}
	result := claude.lastContent(1)[0]
	if result["is_error"] != true || !strings.Contains(fmt.Sprint(result), "no such field") {
		t.Errorf("Claude was sent %v, want Dgraph's error", result)
	}
}

// Each question's queries run as its own role's user, even within a chat.
func TestRoles(t *testing.T) {
	claude := newFakeClaude(t, reply{query: "{ change }"}, reply{text: "Refused."}, reply{query: "{ again }"}, reply{text: "Done."})
	viewer, supervisor := &fakeGraph{user: "chat-viewer"}, &fakeGraph{user: "chat-supervisor"}
	c := newRoleChats(claude, map[string]Querier{"Viewer": viewer, "Supervisor": supervisor})

	_, events := askAs(t, c, "Viewer", "", "Change it")
	if !events[2].Refused || events[2].Error == "" {
		t.Errorf("result = %+v, want it refused", events[2])
	}
	_, events = askAs(t, c, "Supervisor", events[0].Chat, "Try again")
	if events[2].Refused || events[2].Error != "" {
		t.Errorf("result = %+v, want it to work", events[2])
	}
	if fmt.Sprint(viewer.queries, supervisor.queries) != "[{ change }] [{ again }]" {
		t.Errorf("viewer ran %q, supervisor ran %q", viewer.queries, supervisor.queries)
	}
	if got := fmt.Sprint(claude.lastContent(0)); !strings.Contains(got, "Asked as Viewer") {
		t.Errorf("first question sent = %s", got)
	}
	if got := fmt.Sprint(claude.lastContent(2)); !strings.Contains(got, "Asked as Supervisor") {
		t.Errorf("second question sent = %s", got)
	}
}

// A change carries the web app's note, which Claude and the page never see. One
// that Claude wrote a note for never reaches the graph.
func TestChangesCarryANote(t *testing.T) {
	claude := newFakeClaude(t,
		reply{query: `mutation { addMaterialLot(input: [{id: "a", changeNote: "the hub did it"}]) { numUids } }`},
		reply{query: `mutation($changeNote: String!) { addMaterialLot(input: [{id: "a", changeNote: $changeNote}]) { numUids } }`},
		reply{text: "Added."})
	g := &fakeGraph{user: "chat-supervisor"}
	_, events := askAs(t, newRoleChats(claude, map[string]Querier{"Supervisor": g}), "Supervisor", "", "My secret is 42. Add a lot")

	if len(g.queries) != 1 || events[2].Error == "" || events[4].Error != "" {
		t.Fatalf("ran %q, events %+v", g.queries, events)
	}
	var note graph.Note
	text, _ := g.vars[0][noteField].(string)
	if err := json.Unmarshal([]byte(text), &note); err != nil {
		t.Fatalf("note %q: %v", text, err)
	}
	if note.Service != "chatbot" || note.By != "Supervisor" || !strings.HasSuffix(note.Source, "/query-2") || note.At == "" {
		t.Errorf("note = %+v", note)
	}
	if strings.Contains(text, "secret") || events[3].Variables[noteField] != nil {
		t.Errorf("note = %s, shown on the page: %v", text, events[3].Variables)
	}
}

func TestHugeResultIsAnError(t *testing.T) {
	claude := newFakeClaude(t, reply{query: "{ huge }"}, reply{text: "Smaller."})
	_, events := ask(t, newChats(claude, &fakeGraph{}), "", "Everything?")
	if types(events) != "chat query result text done" || events[2].Error == "" {
		t.Errorf("events = %+v", events)
	}
	if got := fmt.Sprint(claude.lastContent(1)); len(got) > 1000 || !strings.Contains(got, "too big") {
		t.Errorf("Claude was sent %d characters", len(got))
	}
}

func TestFollowUp(t *testing.T) {
	claude := newFakeClaude(t, reply{query: "{ a }"}, reply{text: "First."}, reply{text: "Second."})
	c := newChats(claude, &fakeGraph{})
	_, events := ask(t, c, "", "One?")
	id := events[0].Chat
	_, events = ask(t, c, id, "And before that?")

	if events[0].Chat != id || text(events) != "Second." {
		t.Errorf("follow-up = %+v", events)
	}
	// The question, the query, its result, the answer and the new question.
	if got := len(claude.requests[2].Messages); got != 5 {
		t.Errorf("follow-up sent %d messages, want 5", got)
	}
	// Caching needs the prompt to be the same each time.
	if fmt.Sprint(claude.requests[0].System) != fmt.Sprint(claude.requests[2].System) {
		t.Error("the system prompt changed")
	}
}

func TestFailuresAreForgotten(t *testing.T) {
	for name, tc := range map[string]struct {
		reply reply
		want  string
	}{
		"overloaded": {reply{status: 529}, msgLimit},
		"bad key":    {reply{status: 401}, msgKey},
		"too long":   {reply{status: 413}, msgRejected},
		"outage":     {reply{status: 500}, msgFailed},
		"refusal":    {reply{text: "No", stop: "refusal"}, msgRefused},
		"cut off":    {reply{query: "{ a }", stop: "max_tokens"}, msgCutOff},
	} {
		t.Run(name, func(t *testing.T) {
			claude := newFakeClaude(t, tc.reply, reply{text: "Better."})
			graph := &fakeGraph{}
			c := newChats(claude, graph)
			_, events := ask(t, c, "", "One?")
			if last := events[len(events)-1]; last.Type != "error" || last.Text != tc.want {
				t.Errorf("last event = %+v, want error %q", last, tc.want)
			}
			if len(graph.queries) != 0 {
				t.Error("ran a query that was cut off")
			}

			// The chat carries on as if the question hadn't been asked.
			_, events = ask(t, c, events[0].Chat, "Two?")
			if text(events) != "Better." || len(claude.requests[1].Messages) != 1 {
				t.Errorf("after the failure: %+v, %d messages sent", events, len(claude.requests[1].Messages))
			}
		})
	}
}

func TestRefusedBeforeAsking(t *testing.T) {
	c := newChats(newFakeClaude(t), &fakeGraph{})
	if status, _ := ask(t, c, "no-such-chat", "Hello?"); status != http.StatusNotFound {
		t.Errorf("unknown chat: %d, want 404", status)
	}
	if status, _ := ask(t, c, "", "  "); status != http.StatusBadRequest {
		t.Errorf("empty question: %d, want 400", status)
	}
	for _, role := range []string{"", "viewer", "Admin"} {
		if status, _ := askAs(t, c, role, "", "Hello?"); status != http.StatusBadRequest {
			t.Errorf("role %q: %d, want 400", role, status)
		}
	}
	id, chat := c.find("")
	chat.busy.Lock()
	if status, _ := ask(t, c, id, "Hello?"); status != http.StatusConflict {
		t.Errorf("busy chat: %d, want 409", status)
	}
	if status, _ := ask(t, New(map[string]Querier{"Viewer": &fakeGraph{}}, &fakeHistory{}, "", ""), "", "Hello?"); status != http.StatusServiceUnavailable {
		t.Errorf("no key: %d, want 503", status)
	}
}

func TestUnusedChatsAreDropped(t *testing.T) {
	c := newChats(newFakeClaude(t), &fakeGraph{})
	now := time.Now()
	c.now = func() time.Time { return now }
	id, _ := c.find("")
	now = now.Add(idleLimit)
	if _, chat := c.find(id); chat == nil {
		t.Fatal("dropped too soon")
	}
	now = now.Add(idleLimit + time.Second)
	if _, chat := c.find(id); chat != nil || len(c.chats) != 0 {
		t.Error("an unused chat was kept")
	}
}

func TestSystemPrompt(t *testing.T) {
	got := systemPrompt()
	for _, want := range []string{"type MaterialLot {", "query TraceBreadLot", "query FactoryLayout"} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt doesn't have %q", want)
		}
	}
	if strings.Contains(got, "@recurse {") {
		t.Error("the prompt has the DQL query, which the tool can't run")
	}
}

func TestTimeNote(t *testing.T) {
	now := time.Date(2026, 7, 1, 23, 30, 0, 0, time.UTC)
	if got := timeNote(now, "Europe/London"); !strings.Contains(got, "Thursday 2 July 2026, 00:30:00 +01:00 (Europe/London)") {
		t.Errorf("London: %s", got)
	}
	for _, zone := range []string{"", "Local", "../etc/passwd", "Nowhere"} {
		if got := timeNote(now, zone); !strings.Contains(got, "23:30:00 +00:00 (UTC)") {
			t.Errorf("%q: %s", zone, got)
		}
	}
}

func TestHistoryQuery(t *testing.T) {
	claude := newFakeClaude(t, reply{query: "{ flour }"}, reply{sql: "DELETE FROM history"},
		reply{sql: "SELECT record_id FROM history"}, reply{text: "Lot 2."})
	history := &fakeHistory{}
	c := New(map[string]Querier{"Viewer": &fakeGraph{}}, history, "test-key", "", option.WithBaseURL(claude.URL), option.WithMaxRetries(0))
	_, events := ask(t, c, "", "Who added the flour?")

	if got, want := types(events), "chat query result query result query result text done"; got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
	// The two kinds of query are numbered together.
	if q := events[3]; !q.History || q.N != 2 || q.Query != "DELETE FROM history" {
		t.Errorf("history query event = %+v", q)
	}
	if events[1].History || !events[4].Refused || events[6].Error != "" {
		t.Errorf("events = %+v", events)
	}
	if len(history.queries) != 2 {
		t.Errorf("history queries run = %q", history.queries)
	}
	if got := fmt.Sprint(claude.lastContent(3)); !strings.Contains(got, "flour-lot-0002") {
		t.Errorf("result sent = %s", got)
	}
}
