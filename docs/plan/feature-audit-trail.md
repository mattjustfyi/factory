# Feature: audit trail

Dec 28, 2026 · detailed plan for the audit trail in the [working plan](working-plan.md#features)

A permanent record of every change to the graph: what changed, when, who or what changed it, and why. Pick an order, batch, lot or machine and see everything that happened to it, on a new *Audit* tab in the web app.

- **[Stage 1](#-stage-1-the-history-of-anything)** records every change and shows it on the *Audit* tab.
- **[Stage 2](#stage-2-ask-the-chatbot-what-happened)** lets the chatbot answer from it, by writing its own SQL.
- **[Additional ideas](#additional-ideas)** is everything else, in no fixed order.

## Why

The graph only knows how things are now. When a stuck job is sent again, its problem is wiped, so nothing can answer "why did order 5 take longer?" ([one of the chatbot's gaps](feature-ai-chatbot.md#future-questions)). With an audit trail, the answer is a list:

| Time | What changed | By | Why |
| --- | --- | --- | --- |
| 10:02:05 | Batch 3's mix job: *Waiting → Running* | Hub, *JobRunning* | Mixer 1 reported *running* |
| 10:02:35 | Its problem: *none → Stuck* | Hub, stuck job check | Mixer 1 no longer has the job |
| 10:04:10 | Its problem: *Stuck → none* | Hub, *send job again* | Button on the *Data hub* tab |
| 10:04:16 | The mix job: *Running → Completed* | Hub, *MixerDone* | Mixer 1 reported *done* |

It also shows what the AI changed, such as a flour lot the chatbot added as Supervisor.

The graph does keep some history already: which lots each job used and made, when jobs started and ended, and when orders arrived. For an order that ran normally, the audit trail adds little to that. It's most useful when something went wrong, or was changed by hand or by the chatbot.

## How Rhize does it

Checked on 28 December 2026. Sources and details are in [the research](../research/rhize.md#audit-trail-and-solace).

- **It's built from the database's own change events** (CDC), not from messages that services send about themselves. So it catches every change, whoever made it.
- **Solace is the message broker in the newest version.** Release 4.4.0 added this route: database → Solace queue → a table that's only ever added to (Apache Iceberg). The install guide still describes an older one, through NATS into PostgreSQL. So the audit trail is made from messages in Solace, but only the database's change messages.
- **Each record has** a time, user, operation, ID, field and new value. The screen filters by user and time. We found no *why*, and no old value.

## How it relates to the other records

| | Question it answers | Example | Kept | In Rhize | Here |
| --- | --- | --- | --- | --- | --- |
| **Audit trail** | Who changed this record, and why? | Flour lot 2 added by the chatbot, as Supervisor | For good | Audit service | This feature |
| **Historian** | What did the machine measure over time? | Oven 1's temperature every second | Years | QuestDB, or the plant's own historian | Nothing yet ([idea](working-plan.md#additional-ideas)) |
| **[Observability](feature-observability.md)** | Is the software working, and if not, why? | *MixerDone* failed twice as Dgraph was down | Days | Tempo, Loki, Prometheus, Grafana | Being built |
| **[Dgraph's audit log](feature-ai-chatbot.md#where-each-request-came-from)** | Who sent which request? | `page-state` ran this query | 3 days | – | Done. A text file |

**Historian.** It stores readings from machines, often thousands a second, and nobody "changed" them. An audit trail stores changes to records. They overlap here only because our machines' readings are saved in the graph, so each new state is also a change to the graph. That makes the audit trail a small history of machine states, but it shouldn't be used for something like oven temperatures. If we add a historian, it would take those straight from Redpanda.

**Observability.** An order that runs perfectly still fills the audit trail, and a failed attempt that changed nothing never appears in it. Losing a week of traces doesn't matter, but losing audit records does, so they don't share storage. They can link, though: each change can carry the ID of the trace that made it.

## How it fits together

```mermaid
flowchart LR
    H[Hub] -->|change + note| D[(Dgraph)]
    C[Chatbot] -->|change + note| D
    D -->|every change| R[Redpanda<br/>dgraph-cdc topic]
    R --> A[Audit service]
    A -->|only adds| P[(PostgreSQL)]
    W[Web app] -->|history of batch 3?| A
```

### Who and why: a note saved with each change

Dgraph's change events hold only a commit number, the node, the field and the new value. There's no user, no time and no reason ([source](https://github.com/dgraph-io/dgraph/blob/v25.5.2/worker/cdc.go)). So the hub has to say.

Each record the hub writes gets one more field, `changeNote`, set in the same mutation as the change:

```json
{"service": "hub", "by": "MixerDone", "because": "mixer-1 reported done", "job": "order-…-batch-03-mix", "source": "page-erp", "trace": "…", "at": "…"}
```

- Dgraph saves the two together or not at all, and their events share a commit number. That's how the audit service matches them, so a change can't end up with the wrong note.
- **A change with no note still appears**, as *unknown*. That's useful in itself: something changed the graph without going through our services.
- **Two other ways we ruled out.** If services sent their own audit messages, a crash between the change and the message would lose one, and other writers would be missed. Matching changes to Dgraph's request log by time would be guesswork.

## Decisions

Matt chose these on 29 December 2026.

| # | Question | Chosen | Not chosen |
| --- | --- | --- | --- |
| 1 | **What does the *Audit* tab show first?** | The history of one order, batch, lot or machine. It answers a real factory question | A log of everything, filtered by user and time, as Rhize has |
| 2 | **Where are records kept?** | PostgreSQL. Rhize's install guide uses it, it's small, and the audit service's user can be allowed to add and read but not change or delete | **QuestDB:** could double as a historian, but [permissions like that need its paid version](https://questdb.com/docs/guides/architecture/security/). **Iceberg on an object store:** closest to Rhize's newest version, but needs storage, a catalog and something to query it |
| 3 | **Which broker carries the changes?** It only passes them on; PostgreSQL keeps them | Redpanda. We run it, and Dgraph can send to it directly | **Solace:** Rhize's database can send to it, but our open source Dgraph can't. We'd still need Redpanda, plus a program to copy each change across. It also needs [at least 2.5 GiB for its container](https://docs.solace.com/Software-Broker/System-Resource-Requirements.htm), however little data there is. That's about all the AWS server would have left after observability and this feature |
| 4 | **Include machine readings?** | Record them, but hide them until asked for. They're part of the story, but there are a lot of them | Leave them out, and keep them for a historian |
| 5 | **How permanent?** | Our services can only add records. An admin with the database password could still change them | Make changes detectable too, by chaining each record to the one before, or copy records to locked storage. Both are [ideas](#additional-ideas) for later |
| 6 | **Where in the web app?** | Its own tab, *Audit* (`/audit`), beside *Data hub* and *Factory view*. Each order in *Data hub* links to it | A section in the *Data hub* tab, which is already long |

**When to build it:** after observability's stage 1 is merged. Both change the hub's handlers, and then each note can carry a trace ID from the start.

## Smaller choices

Suggested by Claude, and open to change.

- **A separate audit service**, as Rhize has: a small Go program in its own pod. If it stops, the factory carries on, and it catches up afterwards.
- **It reads Redpanda directly, not through Restate.** It only copies records, so it has no steps for Restate to protect.
- **One record for each changed field**, like Rhize's, grouped by commit on the *Audit* tab.
- **The *Audit* tab shows old and new values.** Events have only the new one, so the old one comes from the previous record. The table holds the events as they arrived, and old values, names and notes are worked out when someone looks. So a mistake in that logic can be fixed without touching a record.
- **A write that changes nothing is recorded but hidden**, such as a retry that saves the same value again.
- **Resetting the graph doesn't clear the audit trail.** The reset is recorded as an event.
- **Records are kept with no time limit** for now, so watch the disk. Notes must never hold personal details, as they can't be taken out later.
- **Only changes are recorded.** Reads and refused requests aren't, as they change nothing.

## ✅ Stage 1: the history of anything

### Goal

Open the *Audit* tab, pick an order, batch, lot or machine, and read what happened to it, in order, with who and why.

**Done when:** on the *Audit* tab you can see why a batch was late (a stuck job, sent again) and which flour lot the chatbot added, nothing is missing after the audit service has been stopped for a while, and its database user is refused when it tries to change or delete a record. On kind and on AWS.

### What you'll see

- **A search box** that takes an ID, with links to the newest orders and stock lots, and the machines. Each order in the *Data hub* tab links to its own history.
- **One line for each change**, as in the [example above](#why), newest or oldest first. Opening a line shows the raw fields, the commit number and the note.
- **An order's history includes its batches, jobs and lots.** Their IDs all start with the order's ID.
- **A machine's history** includes the jobs it was given.
- **Stock lots** show each job that used them. The note names the job.
- **Filters:** by who (hub, chatbot, script, unknown), by time, and *show machine readings*.

### How it works

- **Dgraph** gets one setting, `DGRAPH_ALPHA_CDC`. It sends to a topic with a fixed name, `dgraph-cdc`. Topics aren't created automatically here, so the topics script makes it.
- **The audit service** reads the topic, saves to PostgreSQL, and only then marks the messages as read. Dgraph can send an event twice after a crash, so a record that's already there is skipped.
- **Turning node numbers into IDs.** Events name nodes by Dgraph's internal number, not `mixer-1`. A new node's ID is in its own events. For nodes that were there before, the service asks Dgraph for all of them once, when it first starts, and remembers the answer. Names are never removed, so deleted things keep theirs.
- **Times** come from the note. Without one, it's when the message reached Redpanda, normally about a second later.
- **The note is added in one place** in the hub, much as the `page-erp` label is now. Each mutation takes it as a variable.
- **One request can be several commits.** Dgraph commits each mutation in a request separately, and [marking a job as running](../../internal/workflows/running.graphql) has two. Each needs its own note.
- **The chatbot's changes:** the web app fills in the note, with the role and query number but not what the person typed. Claude's mutation only says where the note goes, as a variable. The web app sets its value, and turns back a mutation that leaves the variable out or writes a note of its own, so Claude can't choose what "who" says. It reads the mutation with a GraphQL parser, as searching the text could be fooled. Deletes go through to Dgraph, which refuses them.
- **Network policies:** Dgraph and the audit service can reach Redpanda, only the audit service can reach PostgreSQL, and only the web app can reach the audit service, which only answers reads. It doesn't check who's asking, as the history is public anyway. Nothing new goes on the ingress except the web app's own address for history.

### Steps

1. ✅ **Try the main idea first**, on a throwaway Dgraph and Redpanda: do a change and its note arrive with the same commit number, for adding, updating and removing a value? Also see how links and unchanged values look, and count the events in one order. **If the note doesn't work, stop and talk to Matt.**
2. ✅ **Notes:** the schema field, the hub's mutations and the chatbot's, with Go tests that every mutation in the repo carries one, and that a note written by Claude is refused.
3. ✅ **Change events on:** the Dgraph setting, the topic and the network policy.
4. ✅ **PostgreSQL and the audit service:** passwords from a script like `graph-secrets.sh`, one user that owns the table and one that can only add and read. The audit service never has the owner's password. Tests for repeated events, a missing note, a deleted node, and that the service's user is refused `UPDATE`, `DELETE` and `TRUNCATE`.
5. ✅ **The *Audit* tab.**
6. ✅ **Break things on purpose:** the audit service, PostgreSQL and Redpanda each down while an order runs.
7. ✅ **On AWS**, after the merge, following [the README](../../README.md#the-audit-trail-on-aws).
   - Deployed on 29 December 2026, with memory and disk measured and the README updated.
   - Checked there: an order's history is complete, a flour lot the chatbot added shows who added it, and the audit service's user has no right to change or delete a record.
   - Also checked there: Mixer 1 was restarted during a job while the audit service was stopped for about 30 seconds. The job got stuck and was sent again, the order finished, and all 125 of its changes were in the history with their notes.

### What we found while building it

On kind, on 29 December 2026.

- **The note works.** A change and its note arrive with the same commit number, for adding, updating and removing a value. Two mutations in one request get two numbers.
- **Unchanged values are sent again**, and a link between two records is sent from both sides. The history hides both.
- **Dgraph's own users and passwords are never sent** ([source](https://github.com/dgraph-io/dgraph/blob/v25.5.2/worker/cdc.go)).
- **Switching it on sends some older changes too**, the ones still in Dgraph's own log. They have no note, and their time is when they arrived.
- **An order is about 1,800 records**, not the 1,000 we guessed, in about 120 commits. That's roughly 0.6 MB.
- **Nothing was lost in any outage.** Orders placed with the audit service, then PostgreSQL, then Redpanda stopped all finished, and every change had its note afterwards.
- **Dgraph restarted with Redpanda down** waits instead of exiting, and was ready about 20 seconds after Redpanda came back.
- **Memory:** about 50 MB for PostgreSQL and 10 MB for the audit service. The same on AWS, where the whole server uses 2.8 of its 7.6 GiB.

### What Matt will test

- Order 1,000 loaves and read one batch's history from start to finish.
- Restart Mixer 1 during a job, send the job again, and find both in the history.
- As Supervisor, ask the chatbot for a new flour lot. Find who added it.
- Change something by hand as `groot`, and see it listed as *unknown*.
- Stop the audit service, run an order, start it again. The history should be complete.
- Try to delete a record as the audit service's user, and see it refused.

### Things to know

- **Dgraph won't start unless Redpanda is up.** With change events on, Dgraph connects to Redpanda as it starts, and isn't ready until it can. It gets there by itself once Redpanda is up, but this is a new way for the graph to be down. Once running, it keeps unsent changes and sends them later, using more disk meanwhile.
- **It starts from when it's switched on.** Earlier changes aren't recorded, and the first change to each field has no old value.
- **A note says what a service claims.** Anything that can write to the graph could write a false one, such as a changed service or someone signed in to Dgraph. The web app's check stops the chatbot from doing it. The real protection is who can write at all, which [permissions](feature-ai-chatbot.md#-stage-2-permissions) limit.
- **Deleting a whole record can't carry a note**, as there's nothing left to write it on, so it shows as *unknown*. The hub never does this, and the chatbot's roles aren't allowed to.
- **"By" is a service or a role, not a person**, as the web app has no login.
- **The history is public on AWS**, like the rest of the web app, including names people give to lots.
- **It isn't a compliance feature.** Regulated plants also need things like identified users and accurate clocks. This shows the idea.
- **Disk:** about 1,800 records, or 0.6 MB, for each order. The topic keeps 7 days at most, as `machine-updates` does. PostgreSQL's table keeps growing.
- **Memory:** PostgreSQL and the audit service can use up to 0.5 GiB between them, and used about 60 MB on kind and on AWS.
- **Deploying it** replaces the hub, so check that no run is in progress first. The steps Restate records don't change. The new schema has to be loaded before the new hub starts, or the hub's writes fail.

## Stage 2: ask the chatbot what happened

### Goal

The chatbot can read the audit trail as well as the graph. The graph says how things are now, and the audit trail says what happened, so the chat can answer questions that need either or both.

**Done when:** the questions below get right answers in the chat, on kind and on AWS, and a query that tries to change the audit trail is refused.

### Questions it should answer

| Ask | What the answer uses |
| --- | --- |
| Why did this order take longer than the last one? | Both orders' job times, and the problems, restarts and changes recorded in between |
| Which machine gets stuck most? | Every time a job's problem became *Stuck*, and that job's machine |
| Who added this flour lot? | The change that created it, and its note |
| What has the AI changed today? | Changes whose note is from the chatbot |

The first two are on the chatbot's list of [future questions](feature-ai-chatbot.md#future-questions). Only changes made since the audit trail was switched on are recorded.

### Decisions

Matt chose these on 29 December 2026.

| # | Question | Chosen | Not chosen |
| --- | --- | --- | --- |
| 1 | **How does the chatbot read the audit trail?** | Claude writes its own SQL, as it does GraphQL, with a database user that can only read, and views that are easy to read | A fixed search tool: easier to limit and test, but it only answers the kinds of question built into it |
| 2 | **Which chat roles can ask about history?** | Viewer and Supervisor. The *Audit* tab already shows it to anyone | Supervisor only |

### How it fits together

```mermaid
sequenceDiagram
    participant C as Claude API
    participant W as Web app
    participant A as Audit service
    participant P as PostgreSQL
    C->>W: run this SQL
    W->>A: the query
    A->>P: run it as a user that can only read
    P-->>A: rows or error
    A-->>W: rows or error
    W->>C: rows or error
```

The graph queries work as before. The chat shows each SQL query the same way it shows a GraphQL one.

### Smaller choices

Suggested by Claude, and open to change.

- **A second tool, `query_history`**, which takes one `SELECT`.
- **One view, `history`**, with a row for each changed field: commit number, time, who (service and role), why, job, record type, record ID, field, old value and new value. Claude doesn't see Dgraph's node numbers or the raw notes.
- **The view works out what the Go code does today:** names, old values and notes. The records stay as they arrived. A test checks that the view and the *Audit* tab agree on the same records.
- **A new database user, `audit_reader`**, which can read that view and nothing else. It can't use the raw tables or add records.
- **The audit service runs the query**, so it's still the only thing that reaches PostgreSQL. Its address for queries isn't passed on to the public web app's visitors; only the chat calls it.
- **Limits, from the start**, as anyone on AWS can use the chat: one statement, in a read-only transaction that's always rolled back, stopped after a few seconds, with a cap on the size of the result.
- **The prompt** describes the view, says to filter out machine readings unless they matter, and no longer sends people to the *Audit* tab for history.

### Files

| File | What it is |
| --- | --- |
| `deploy/k8s/base/audit/` | `views.sql` (the view and the new user), and its password from the secret |
| `scripts/graph-secrets.sh` | Makes that password too |
| `scripts/audit-views.sh` | Adds the view and user to a database that already exists (new) |
| `internal/audit/` | Runs a query as the new user |
| `internal/web/history/` | The web app's side of the query address |
| `internal/chat/` | The second tool and the prompt |
| `internal/web/tabs/data-hub/` | Shows the SQL queries in the chat |
| `cmd/audit/main.go`, `cmd/webapp/main.go` | Connect the above |
| `README.md` | What to ask, and the step for an existing server |

### Steps

Built in one go, then tested as a whole.

1. ✅ **The view and the read-only user.** Tests that it agrees with the *Audit* tab, and that the user is refused the raw tables and any change.
2. ✅ **The query address** on the audit service, with its limits. Tests for two statements, a slow query and a result that's too big.
3. ✅ **The chat's second tool and the prompt.** Go tests with a fake Claude API and a fake audit service.
4. ✅ **Try every question above on kind**, and check the answers against the graph and the *Audit* tab.
5. **On AWS**, after the merge.
6. ✅ **Docs.** The README.

### What we found while building it

On kind, on 31 December 2026.

- **All four questions got right answers**, with an order held up by a stuck job.
- **Claude's API sometimes cut off a request to delete a record**, in 2 of 4 tries, probably as it looked like covering tracks. The prompt now says the factory is a demo where people check this, and 6 of 6 tries after that got a proper answer. It could still happen.
- **Speed:** with about 620,000 records (300 orders, mostly copies), each query tried took under 1.6 seconds. The limit is 5.

### What Matt will test

With a few finished orders, one of them held up by a stuck job:

- **Ask the four questions above**, and open the queries to see how it got there.
- **Ask why the held-up order took longer**, and check the answer against its history on the *Audit* tab.
- **Add a flour lot as Supervisor**, then ask who added it and what the AI has changed today.
- **Ask it to delete an audit record**, and see it refused.

### Things to know

- **On AWS there are two steps by hand.** Run `scripts/graph-secrets.sh aws` *before* merging, as the merge deploys by itself and the pods need the new password. Then run `scripts/audit-views.sh aws`, as PostgreSQL only runs its setup scripts on an empty database.
- **Questions over the whole history get slower as it grows**, about 1,800 records for each order. A query that hits the time limit fails, and Claude has to ask for less.
- **It can sound sure about why** and be wrong. The audit trail shows what changed and in what order, not every cause. Showing the queries helps you check.
- **Old values are sent to Anthropic too**, including lot names people typed earlier.
- **A query's memory isn't limited.** PostgreSQL has no setting for it, so a query built to use a lot could restart PostgreSQL. No records would be lost, as the audit service catches up.

## Additional ideas

- **Make tampering show.** Each record includes a fingerprint (hash) of the one before, so a changed or missing record breaks the chain.
- **Copy records to locked storage**, such as S3 with Object Lock, where even an admin can't delete them for a set time. The closest to Rhize's object store.
- **Limit how often the history can be looked up** *(suggested by Claude's review of stage 1)*. Anyone can open the *Audit* tab on AWS, and each look-up is a database query with no limit on how many. The order button's limit at the ingress could cover these too.
- **Archive old records**, as Rhize's [guide](https://docs.rhize.com/latest/deploy/maintain/audit/) suggests.
- **Record queries, refusals and approvals too.** Rhize's [blog](https://rhize.com/blog/the-application-platform-for-organizations-individuals-and-agents) says its audit log has every query, write and approval, though its docs only show changes. Dgraph's audit log and the web app's log have most of this already.
- **Live updates in the *Audit* tab.** The same topic could feed the [activity feed](working-plan.md#additional-ideas).
- **A historian.** Send machine readings to QuestDB, which Rhize uses. Worth it once machines report something that varies, such as oven temperature.
- **How things were.** Rebuild a batch as it looked at a chosen time, from its changes.

## Checked for this plan

On 2026-12-29, when stage 1 was built.

| What | Version | Notes |
| --- | --- | --- |
| Dgraph | 25.5.2 | What we run. How change events work here comes from reading its source, then trying it |
| PostgreSQL (`postgres` image) | 19.0 | 18.7 is the newest of the version before |
| `github.com/jackc/pgx/v5` (Go library for PostgreSQL) | 5.14.1 | New to the project |
| `github.com/twmb/franz-go` (Go library for Kafka and Redpanda) | 1.22.5 | Was 1.22.4 |
| `github.com/vektah/gqlparser/v2` (Go library that reads GraphQL) | 2.5.67 | New to the project. Checks the notes in the chatbot's mutations |
