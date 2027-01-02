// Package chat is the chatbot: it answers questions about the factory by
// letting Claude write and run its own GraphQL, and SQL on the audit trail.
// Claude never reaches either database itself: the web app has each query run
// and sends back the result.
package chat

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/toolrunner"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/telemetry"
)

// DefaultModel answers questions unless CHAT_MODEL says otherwise.
const DefaultModel = "claude-opus-5-6"

// idleLimit is how long a chat is kept after its last question.
const idleLimit = 30 * time.Minute

// maxTokens caps one reply from Claude, thinking included. Answers are short,
// so it's only there to stop a runaway one.
const maxTokens = 32_000

// maxResult is the largest query result, in bytes, to give Claude: about half
// the 1 million tokens it can read. A larger one would end the question, so
// Claude gets an error instead and can ask for less.
const maxResult = 1_000_000

// maxBody is the most the page can send for one question.
const maxBody = 1 << 20

// What the page is told when a question fails. The detail goes to the log.
const (
	msgNotSetUp = "The chat isn't set up: the web app has no Claude API key."
	msgEnded    = "This chat has ended, because it wasn't used for 30 minutes or the web app restarted. Ask again to start a new one."
	msgBusy     = "This chat is still answering the last question."
	msgEmpty    = "Ask a question first."
	msgNoRole   = "Pick Viewer or Supervisor first."
	msgFailed   = "Something went wrong while answering. Try asking again."
	msgKey      = "Claude didn't accept the web app's API key."
	msgLimit    = "Claude is busy or the chat has reached its usage limit. Try again in a minute."
	msgRejected = "Claude didn't accept the request. Either the chat is too long, which New chat fixes, or its API credit has run out."
	msgRefused  = "Claude declined to answer that. Try asking something else."
	msgCutOff   = "The answer was too long and got cut off. Try asking for less."
)

const toolDescription = `Runs one GraphQL query or mutation against the factory's graph (Dgraph) and returns its data as JSON, or the error if it fails. Use it to look up anything about the factory's machines, stock, recipe, orders, batches, jobs and lots, and to make changes someone has asked for. Nothing is remembered between calls. Put several lookups in one query when you can, using aliases.`

const toolSchema = `{
  "type": "object",
  "properties": {
    "query": {"type": "string", "description": "The GraphQL document, holding one operation."},
    "variables": {"type": "object", "description": "Values for the operation's variables, if it has any."}
  },
  "required": ["query"]
}`

// Querier runs a GraphQL query or mutation as one of Dgraph's users.
// *graph.Client is one.
type Querier interface {
	User() string
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

const historyDescription = `Runs one PostgreSQL SELECT on the audit trail, the record of every change to the graph, and returns its rows as JSON, or the error if it fails. Its one table is the view history. Use it for what happened: why something took longer, what was stuck, who changed a record and when.`

const historySchema = `{
  "type": "object",
  "properties": {
    "sql": {"type": "string", "description": "One SELECT statement on the view history."}
  },
  "required": ["sql"]
}`

// History runs one SELECT on the audit trail and returns its rows as JSON. Its
// error has a Refused method if the query tried to do more than read.
// *history.Querier is one.
type History interface {
	Query(ctx context.Context, sql string) (json.RawMessage, error)
}

// Chats holds the chats people are having. They're only in memory, so
// restarting the web app ends them all.
type Chats struct {
	roles   map[string]Querier
	history History
	claude  anthropic.Client
	model   string
	ready   bool // there's an API key
	system  string
	now     func() time.Time

	mu    sync.Mutex
	chats map[string]*conversation
}

// conversation is one chat.
type conversation struct {
	// busy is held while a question is being answered.
	busy sync.Mutex
	// messages is every finished question and answer, with the queries between.
	messages []anthropic.BetaMessageParam

	// lastUsed is guarded by Chats.mu.
	lastUsed time.Time
}

// New returns Chats that ask model, using apiKey. roles are the roles a person
// can pick, each with the graph as the Dgraph user that role's queries run as.
// What a role can do is up to Dgraph, not the chat. Every role can read history,
// the audit trail.
// With no key every question is answered with 503. opts are for tests.
func New(roles map[string]Querier, history History, apiKey, model string, opts ...option.RequestOption) *Chats {
	if model == "" {
		model = DefaultModel
	}
	opts = append([]option.RequestOption{
		option.WithAPIKey(apiKey),
		// The client adds spans of its own to a question's trace, with the
		// model, timing and tokens. This is its default, set here so that no
		// environment variable can add what people type.
		option.WithOpenTelemetryTracesContentMode(option.OpenTelemetryContentModeMetadataOnly),
	}, opts...)
	return &Chats{
		roles:   roles,
		history: history,
		claude:  anthropic.NewClient(opts...),
		model:   model,
		ready:   apiKey != "",
		system:  systemPrompt(),
		now:     time.Now,
		chats:   map[string]*conversation{},
	}
}

// find returns the chat called id, or a new one if id is empty. It's nil if
// there's no such chat. It also drops the chats that nobody has used lately.
func (c *Chats) find(id string) (string, *conversation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for key, chat := range c.chats {
		if now.Sub(chat.lastUsed) > idleLimit {
			delete(c.chats, key)
		}
	}
	if id == "" {
		id = rand.Text()
		c.chats[id] = &conversation{}
	}
	chat := c.chats[id]
	if chat != nil {
		chat.lastUsed = now
	}
	return id, chat
}

// question is what the page sends.
type question struct {
	// Chat is the chat's ID, from the first answer. Empty starts a new one.
	Chat     string `json:"chat"`
	Question string `json:"question"`
	// Role is who's asking, which can change during a chat.
	Role     string `json:"role"`
	TimeZone string `json:"timeZone"`
}

// event is one line of the answer, which is sent as newline-separated JSON.
type event struct {
	// Type is one of:
	//   chat   the chat's ID, always first
	//   text   the next piece of the answer
	//   query  Claude is running a query, on the graph, or on the audit trail
	//          if History is true
	//   result that query finished, with Error if it failed, and Refused if
	//          that's because the role isn't allowed to do it
	//   done   the answer is complete, always last if nothing went wrong
	//   error  it failed, and Text says why, always last
	Type      string         `json:"type"`
	Chat      string         `json:"chat,omitempty"`
	Text      string         `json:"text,omitempty"`
	N         int            `json:"n,omitempty"` // which query
	Query     string         `json:"query,omitempty"`
	History   bool           `json:"history,omitempty"`
	Variables map[string]any `json:"variables,omitempty"`
	Error     string         `json:"error,omitempty"`
	Refused   bool           `json:"refused,omitempty"`
}

// Handler serves POST /api/chat: one question, answered as a stream of events.
// Problems found before the answer starts come back as a status and plain text.
func (c *Chats) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !c.ready {
			http.Error(w, msgNotSetUp, http.StatusServiceUnavailable)
			return
		}
		var q question
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&q); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		q.Question = strings.TrimSpace(q.Question)
		if q.Question == "" {
			http.Error(w, msgEmpty, http.StatusBadRequest)
			return
		}
		role, ok := c.roles[q.Role]
		if !ok {
			http.Error(w, msgNoRole, http.StatusBadRequest)
			return
		}
		id, chat := c.find(q.Chat)
		if chat == nil {
			http.Error(w, msgEnded, http.StatusNotFound)
			return
		}
		if !chat.busy.TryLock() {
			http.Error(w, msgBusy, http.StatusConflict)
			return
		}
		defer chat.busy.Unlock()

		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Cache-Control", "no-store")
		send := sender(w)
		send(event{Type: "chat", Chat: id})

		// Enough of the ID to tell chats apart, but not to join one.
		name := id[:min(8, len(id))]
		log := slog.With("chat", name, "role", q.Role, "user", role.User())
		// What people type stays in the pod's own log.
		log.InfoContext(telemetry.PodOnly(r.Context()), "chat question", "question", q.Question)
		start := c.now()
		if err := c.answer(r.Context(), log, name, chat, role, q, send); err != nil {
			log.ErrorContext(r.Context(), "chat answer failed", "err", err)
			send(event{Type: "error", Text: pageMessage(err)})
			return
		}
		log.InfoContext(r.Context(), "chat answered", "seconds", c.now().Sub(start).Seconds())
		send(event{Type: "done"})
	})
}

// sender returns a func that writes events to w, each sent straight away.
// Claude can run several queries at once, so it takes a lock.
func sender(w http.ResponseWriter) func(event) {
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	flush := http.NewResponseController(w)
	return func(e event) {
		mu.Lock()
		defer mu.Unlock()
		// If the browser has gone, the request's context ends the answer.
		_ = enc.Encode(e)
		_ = flush.Flush()
	}
}

// stopError is an answer that ended without finishing.
type stopError anthropic.BetaStopReason

func (e stopError) Error() string { return "stopped early: " + string(e) }

// answer asks Claude the question, running the queries it asks for until it
// has an answer. The chat remembers the question only if that works, so one
// that fails can be asked again.
func (c *Chats) answer(ctx context.Context, log *slog.Logger, name string, chat *conversation, role Querier, q question, send func(event)) error {
	count := &counter{}
	graphTool, err := queryTool(log, name, q.Role, role, count, send)
	if err != nil {
		return err
	}
	auditTool, err := historyTool(log, c.history, count, send)
	if err != nil {
		return err
	}
	// The role and the time go with the question, not in the system prompt,
	// where they would stop caching from working.
	asked := anthropic.NewBetaUserMessage(
		anthropic.NewBetaTextBlock(q.Question),
		anthropic.NewBetaTextBlock("(Asked as "+q.Role+". "+timeNote(c.now(), q.TimeZone)+")"),
	)
	runner := c.claude.Beta.Messages.NewToolRunnerStreaming([]anthropic.BetaTool{graphTool, auditTool}, anthropic.BetaToolRunnerParams{
		BetaMessageNewParams: anthropic.BetaMessageNewParams{
			Model:     anthropic.Model(c.model),
			MaxTokens: maxTokens,
			// Two cache points: this one is shared by every chat, and the one
			// below moves along with the conversation.
			System: []anthropic.BetaTextBlockParam{{
				Text:         c.system,
				CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
			}},
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
			OutputConfig: anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortMedium},
			Messages:     append(chat.messages[:len(chat.messages):len(chat.messages)], asked),
		},
		// The chat keeps its own history, so there's no need for the API to.
		DisableThread: true,
	})

	var logged *anthropic.BetaMessage
	wrote := false // some text has been sent, so the next block needs a gap
	for events, err := range runner.AllStreaming(ctx) {
		if err != nil {
			return err
		}
		for e, err := range events {
			if err != nil {
				return err
			}
			switch {
			case e.Type == "content_block_start" && e.ContentBlock.Type == "text" && wrote:
				send(event{Type: "text", Text: "\n\n"})
			case e.Type == "content_block_delta" && e.Delta.Type == "text_delta":
				send(event{Type: "text", Text: e.Delta.Text})
				wrote = true
			}
		}
		// The runner's last round only finds there's nothing left to do.
		if m := runner.LastMessage(); m != logged {
			logged = m
			log.InfoContext(ctx, "chat tokens", "model", string(m.Model), "in", m.Usage.InputTokens, "cacheRead", m.Usage.CacheReadInputTokens,
				"cacheWrite", m.Usage.CacheCreationInputTokens, "out", m.Usage.OutputTokens)
		}
	}
	last := runner.LastMessage()
	if last == nil {
		return errors.New("no answer")
	}
	if last.StopReason != anthropic.BetaStopReasonEndTurn {
		return stopError(last.StopReason)
	}
	chat.messages = runner.Messages()
	return nil
}

// counter numbers one answer's queries, of both kinds.
type counter struct {
	mu sync.Mutex
	n  int
}

func (c *counter) next() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return c.n
}

// queryTool is query_graph. A failed query goes back to
// Claude as an error, so it can fix the query and try again. Each is labelled
// with the chat's name and the query's number, for Dgraph's audit log. A change
// also carries a note for the audit trail, which says the role that asked but
// not what the person typed.
func queryTool(log *slog.Logger, name, roleName string, role Querier, count *counter, send func(event)) (anthropic.BetaTool, error) {
	type input struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	return toolrunner.NewBetaToolFromBytes("query_graph", toolDescription, []byte(toolSchema),
		func(ctx context.Context, in input) (anthropic.BetaToolResultBlockParamContentUnion, error) {
			n := count.next()

			logged, _ := json.Marshal(in.Variables)
			// The variables can hold what the person typed. The query itself is in
			// the graph's span.
			log.InfoContext(telemetry.PodOnly(ctx), "chat query", "n", n, "query", in.Query, "variables", string(logged))
			send(event{Type: "query", N: n, Query: in.Query, Variables: in.Variables})
			var data json.RawMessage
			vars := in.Variables
			ctx = graph.WithSource(ctx, fmt.Sprintf("chat/%s/query-%d", name, n))
			noted, err := checkNote(in.Query, in.Variables)
			if noted {
				note := graph.Note{Service: "chatbot", By: roleName, Because: fmt.Sprintf("asked in the chat (query %d)", n)}
				vars = maps.Clone(in.Variables)
				if vars == nil {
					vars = map[string]any{}
				}
				vars[noteField] = graph.ChangeNote(graph.WithNote(ctx, note))
			}
			if err == nil {
				err = role.Do(ctx, in.Query, vars, &data)
			}
			if err == nil && len(data) > maxResult {
				err = fmt.Errorf("the query ran, but its result is too big to read (%d bytes). Ask for fewer fields or rows, or use aggregates", len(data))
			}
			if err != nil {
				refused := graph.Refused(err)
				log.WarnContext(ctx, "chat query failed", "n", n, "refused", refused, "err", err)
				send(event{Type: "result", N: n, Error: err.Error(), Refused: refused})
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}
			send(event{Type: "result", N: n})
			return anthropic.BetaToolResultBlockParamContentUnion{
				OfText: &anthropic.BetaTextBlockParam{Text: string(data)},
			}, nil
		})
}

// historyTool is query_history, which reads the audit trail. Like query_graph,
// a failed query goes back to Claude as an error.
func historyTool(log *slog.Logger, history History, count *counter, send func(event)) (anthropic.BetaTool, error) {
	type input struct {
		SQL string `json:"sql"`
	}
	return toolrunner.NewBetaToolFromBytes("query_history", historyDescription, []byte(historySchema),
		func(ctx context.Context, in input) (anthropic.BetaToolResultBlockParamContentUnion, error) {
			n := count.next()
			// Both can hold what the person typed, so they stay in the pod's log.
			log.InfoContext(telemetry.PodOnly(ctx), "chat history query", "n", n, "sql", in.SQL)
			send(event{Type: "query", N: n, Query: in.SQL, History: true})
			data, err := history.Query(ctx, in.SQL)
			if err != nil {
				var r interface{ Refused() bool }
				refused := errors.As(err, &r) && r.Refused()
				log.WarnContext(telemetry.PodOnly(ctx), "chat history query failed", "n", n, "refused", refused, "err", err)
				send(event{Type: "result", N: n, Error: err.Error(), Refused: refused})
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}
			send(event{Type: "result", N: n})
			return anthropic.BetaToolResultBlockParamContentUnion{
				OfText: &anthropic.BetaTextBlockParam{Text: string(data)},
			}, nil
		})
}

// pageMessage is what to tell the page about a failed answer.
func pageMessage(err error) string {
	var stopped stopError
	if errors.As(err, &stopped) {
		switch anthropic.BetaStopReason(stopped) {
		case anthropic.BetaStopReasonRefusal:
			return msgRefused
		case anthropic.BetaStopReasonMaxTokens:
			return msgCutOff
		case anthropic.BetaStopReasonModelContextWindowExceeded:
			return msgRejected
		}
		return msgFailed
	}
	var api *anthropic.Error
	if errors.As(err, &api) {
		switch api.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return msgKey
		case http.StatusTooManyRequests, 529: // 529 is Claude being overloaded
			return msgLimit
		case http.StatusBadRequest, http.StatusPaymentRequired, http.StatusRequestEntityTooLarge:
			return msgRejected
		}
	}
	return msgFailed
}
