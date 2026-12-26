# Stage 6: one line runs a whole order

Dec 26, 2026 · detailed plan for stage 6 of the [working plan](working-plan.md)

## Goal

Line 1 makes a whole order by itself. When a machine reports in, the hub checks its rules, records what the job did, and sends the next job. When the last batch is baked, the order is complete and the next waiting order starts.

No program runs an order from start to finish. Each machine message triggers one short piece of work, and the graph holds the plan.

**Done when:** one press of the button takes an order from *waiting* to *completed* with nobody touching it, on kind and on AWS. A second order placed meanwhile waits, then runs. Any bread lot can be traced back to its flour, water and yeast.

## Decisions

### Decided

From the working plan and earlier stages:

- **A change in a reading triggers a rule, and a rule starts a workflow.** Rules belong to the machine type, so they apply to every mixer or oven.
- **A new job counts as a change, even if the state is the same.** If a *running* message is lost, the machine goes from *done* to *done*, and a rule watching only the state would miss it.
- **A rule marks a job as running** when its machine says so. Otherwise a batch would jump from *waiting* to *mixed*.
- **The queue is in the graph, not in the machines.** The next job is the first waiting one that hasn't been sent, in batch order. A bake job also needs its batch to be mixed.
- **Orders queue.** One runs at a time, at most 3 wait, and after that the button is refused with "queue full".
- **Ingredients come off stock at recipe amounts** when the mix is done (backflush).
- **The hub makes the lots and the job response.** The machine says only what state it's in and which job it has.
- **Every step is safe to run twice.**
- **Kind first, then AWS**, with the graph on AWS reset before this goes live.

### Open: for Matt to decide

The rest of this plan assumes the recommended options. Update it if you choose differently.

1. **What makes sure two things don't pick the same job?** "Start what's next" can be triggered from several places at once, so Restate has to run it one at a time for each *something*.
   - **Each line (recommended).** A new virtual object, `Line`, keyed by line ID. Everything that picks or finishes a job on Line 1 goes through it, whichever order it belongs to.
   - **Each order.** This is what the working plan says now. But two orders arriving together have different keys, so both could decide they're next. It would need another check to stop that.

   The catch with a line: if the mixer is down, Restate keeps retrying the send, and the oven's reports on that line wait behind it.
2. **Where is "queue full" checked?**
   - **In the web app, before sending (recommended).** It counts unfinished orders in the graph, so the button can say "queue full" straight away. A real ERP isn't refused because the factory is busy, so the limit belongs with the public button, like the rate limit. The count isn't exact: several presses in the same moment could each get in. If the graph is down it can't count, so it lets the order through and the rate limit still applies.
   - **In the hub.** The count is exact, but the button has already said "sent" by then. The refusal would have to be shown some other way.
3. **How do runs in progress survive a new version of the hub?** Read the data hub's guide to [managing old workflow versions](https://docs.rhize.com/latest/deploy/maintain/manage-workflow-versions/) first. The working plan asks us both to.
   - **Replace the code in place, after a check (recommended).** A script stops the deploy if anything is unfinished in Restate. Our runs last moments, so waiting a few seconds is normally enough. Something could still start between the check and the new pod, so this lowers the risk rather than removing it. A broken run is ended by hand and its step started again.
   - **One address per version, by hand.** Each hub version gets its own Deployment and Service, and the old one stays until its runs finish. This is how Rhize has done it since 4.6.1. It removes the risk, but it's more files to manage on every deploy.
   - **The [Restate operator](https://github.com/restatedev/restate-operator)** (v3.4.2, checked 2026-12-26) does the same automatically. It's another program in the cluster, with permission to create Deployments and Services. We'd first have to check it works with a Restate it didn't install.
4. **What happens when a machine forgets its job?** A simulator that restarts mid-job never reports *done*. Before this stage that cost one job. Now it stops the line, the queue fills, and the public button stays refused until someone steps in. Stopping the AWS server mid-order does the same.
   - **Do stage 11 (stall check) straight after this stage (recommended)**, and until then restart the job by hand with a documented command. Sending the same job again works, because the restarted simulator has forgotten it.
   - **Keep the order of stages**, and rely on the command until stage 11.

## How it fits together

```mermaid
flowchart TB
    B["Order button"] --> OS["Order / Start<br/>check stock, split"]
    M["Machine message"] --> EU["Equipment / Update<br/>save readings, check rules"]
    EU -->|running| JR["Line / JobRunning"]
    EU -->|mixer done| MD["Line / MixerDone"]
    EU -->|oven done| OD["Line / OvenDone"]
    OS --> SN["Line / StartNext"]
    MD -->|"then, in the same run"| SN
    OD -->|"then, in the same run"| SN
    OD --> OC["Order / Complete"]
    OC -->|"if every batch is done"| SN
    SN -->|HTTP| X["Mixer 1 or Oven 1"]
```

- Each box is a handler in the hub: `Equipment`, `Order` and `Line` are Restate virtual objects, keyed by machine, order and line.
- Calls between objects are **one-way sends**. Restate keeps the message and delivers it, and the sender doesn't wait. Two objects waiting for each other [can lock up for good](https://docs.restate.dev/develop/go/service-communication), and with sends that can't happen.
- Restate runs calls to one key [in the order they arrive](https://docs.restate.dev/foundations/services).

## What a rule sends

The rules and the line's handlers are built separately against this, so agree it first. `Equipment/Update` sends this to `Line/<line ID>/<handler>`:

```json
{"equipment": "mixer-1", "jobOrder": "order-…-batch-01-mix", "time": "2026-12-26T10:02:05.000Z"}
```

| Rule: machine type | When the state or the job changed, and the state is now | Handler |
| --- | --- | --- |
| Mixer, Oven | `running` | `JobRunning` |
| Mixer | `done` | `MixerDone` |
| Oven | `done` | `OvenDone` |

`StartNext` takes no input. `Order/<order ID>/Complete` takes none either.

## Smaller choices (made here; easy to change)

- **Versions:** Restate v1.8.2, Go SDK v1.2.1 and Dgraph v25.5.2 are still the latest (checked 2026-12-26). No new dependencies.
- **Rules are a short table in Go**, not in the graph. Rhize keeps them on the equipment class with an [expression to evaluate](../research/rhize.md#one-event-end-to-end). Three rules don't justify an expression language, and a table keeps them as data.
- **Start what's next**, for each machine on the line:
  1. Find the current order: the running one, or else the oldest waiting one by `receivedAt`. Held orders are skipped.
  2. If that machine already has a sent job that isn't completed, do nothing.
  3. Otherwise claim the first job that's ready, send it, and clear the claim if the machine answers "busy". This is stage 5's code, moved out of start order.
- **Finishing a job is several writes, in this order:** take ingredients off stock, write the job response with its lots, then mark the job completed. Dgraph runs several mutations in one request [one after the other, and carries on if one fails](https://docs.dgraph.io/graphql/mutations/mutations-overview), so they can't be treated as all-or-nothing. Each is its own recorded step instead.
- **Stock is written as the new amount, not "minus 50".** The amount is worked out in the recorded read step, so a repeated write gives the same answer. Dgraph's GraphQL docs show no way to subtract anyway.
- **Oldest lot first**, moving to the next if one runs out. A lot at zero becomes `Consumed`. If stock runs short, take what's there and log a warning: the dough has already been made.
- **IDs come from the job**, such as `<job>-response` and `<batch>-dough`, so writing twice can't make two.
- **Times come from the machine's messages**, not the hub's clock. If the *running* message was lost, the start time stays empty.
- **A job's status only moves forward.** A late *running* message can't undo *completed*.
- **A job the graph doesn't know** (one started with curl) records nothing, but still runs start what's next. Otherwise a job typed by hand on Mixer 1 would leave the line stopped.
- **An order becomes *Running*** when its first job does. `Order/Complete` checks that every batch is done, and does nothing if one isn't or if it's already complete. It logs "1,000 loaves done", where an ERP would hear it.
- **The page shows the order being made**, not the newest, with waiting orders listed below it. With a queue, the newest order is usually one where nothing is happening. If nothing is running or waiting, it shows the last one finished.
- **"Queue full" means 4 unfinished orders**, one running and 3 waiting. Held orders don't count, or a shortage would block the button for good. The web app answers 409, so it isn't confused with the rate limit's 429.
- **Mixing ahead of the oven is allowed.** Both jobs take 5 seconds, so it hardly happens.
- **No new network policies.** The new handlers are in the hub.

## Files

| File | What it is |
| --- | --- |
| `internal/isa95/` | The rule table, and the machine's type and line in the read query |
| `cmd/hub/equipment.go` | Sends to the line when a rule matches |
| `internal/workflows/` | Start what's next, job running, mixer done, oven done, complete order. Still no Restate in it |
| `cmd/hub/line.go` | The `Line` virtual object |
| `cmd/hub/order.go` | `Start` sends to the line instead of the mixer. New `Complete` handler |
| `internal/web/hub/`, `internal/web/static/` | The order being made, and the waiting orders |
| `internal/web/erp/` | "Queue full" |
| `scripts/` | The check before a deploy (decision 3) |
| `graph/queries/` | An example query tracing a bread lot to its ingredients |
| `README.md` | Following an order, restarting a stuck job, deploying the hub safely |

The schema already has everything this needs.

## Steps and tracks

```mermaid
flowchart LR
    D["Decisions and<br/>message agreed"]
    subgraph R["Rules track"]
        S1["1. Rule list"]
    end
    subgraph L["Line track (longest)"]
        S2["2. Start<br/>what's next"] --> S3["3. Record a<br/>finished job"] --> S4["4. Complete<br/>order"]
    end
    subgraph W["Page track"]
        S5["5. Current order<br/>and queue"]
    end
    subgraph P["Deploy track"]
        S6["6. Safe hub<br/>deploys"]
    end
    D --> S1 & S2 & S5 & S6
    S1 & S4 & S5 & S6 --> S7["7. Join up<br/>on kind"]
    S7 --> S8["8. Break it<br/>on purpose"] --> S9["9. AWS"] --> S10["10. Docs"]
```

Steps 1, 2, 5 and 6 can start together, because they touch different files. Steps 2 to 4 share the same code, so they go one after another. If steps run in parallel:

- Each gets its own session, branch and PR. `/next-step` picks the first step without a ✅, so name the step you want.
- **Only the line track uses the kind cluster** until step 7. The rules and page tracks are checked with Go tests. The deploy track needs a Restate to try its script on, so give it a throwaway one in Docker.
- **Leave the image pin PR until step 9.** Until step 7, orders never finish, so the button would refuse everything after the fourth.

1. **The rule list.** The table, and matching each update's old and new values against it. `Equipment/Update` only logs what matched for now. Tests: *running*, *done*, a repeat (no match), *done* to *done* with a new job (match), and a machine with no line.
2. **Start what's next.** The `Line` object, with claiming and sending moved out of start order. Check first, against a real Dgraph, that one update can say "only if this job has no machine yet": its docs suggest it but don't show it. Tests: machine free, machine with a job, busy (claim cleared), a bake job whose dough isn't ready, two orders waiting, a held order, nothing to do.
3. **Record a finished job.** Job running, mixer done and oven done, each ending with start what's next where the diagram says so. Tests: a normal job, the same message twice, *done* without *running*, *running* after *done*, an unknown job, and stock running out partway.
4. **Complete order.** Tests: a batch still going, the last batch, already complete, and the next order starting.
5. **The page and the queue limit.** Show the order being made and those waiting, and refuse the button when 4 are unfinished. Tests: nothing running, one running with others waiting, full, held orders not counted, and the graph being down.
6. **Safe hub deploys**, as chosen in decision 3. Prove it: hold a run in progress, try to deploy, and see that the run survives or the deploy is stopped.
7. **Join up on kind.** `Equipment/Update` sends to the line. Reset the graph, press the button once and watch 10 batches finish, in about a minute. Then place 4 orders, see the fifth refused, and watch the rest run in turn. Check the numbers: 1,000 loaves use 500 kg of flour, 350 kg of water and 10 kg of yeast, and make 10 dough lots and 10 bread lots. Trace one bread lot back.
8. **Break it on purpose, on kind**, in the middle of an order each time. Afterwards the order must be complete, with every job run once and the stock right.
   - Dgraph down, then back.
   - The hub deleted.
   - Restate deleted.
   - The oven down, then back.
   - A *running* message lost.
   - The mixer restarted during a job. This one is expected to stop the line; restart the job by hand.
   - The hub deployed with changed steps.
9. **On AWS.** Check nothing is in progress, reset the graph, pin the images, deploy, run `restate-setup.sh`, and repeat step 7's check on the public page. Check memory with `kubectl top`.
10. **Docs.** README sections and the layout table.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Follow one batch in Restate's page.** Find the mixer's *done* message, the `MixerDone` it started, and the bake job that sent.
- **Fill the queue.** Press the button until it's refused, then watch the orders take their turn.
- **Trace a loaf.** Pick a bread lot and query back to the flour lot it came from.
- **Stop the line, then rescue it.** Restart Mixer 1 during a job, see the line stop, and send the job again with curl.
- **Break a run with a deploy** (kind only). Hold a run in progress with the oven down, change the order of its steps, deploy past the check, and find the journal mismatch in Restate's page.

## Things to know

- **A stopped line looks like a quiet one.** Nothing fails when a message never comes, so there's no error to find. Look for a job that has a machine but isn't completed.
- **A machine that's down holds up its line.** Restate retries for about an hour, then pauses that run, and everything behind it waits until someone resumes it.
- **Two lines will share the stock.** Working out the new amount and then writing it is safe while one line does it at a time. Stage 10 has to fix this, or two mixers finishing together could each overwrite the other's amount.
- **Don't reset the graph during an order.** Restate still has messages for jobs that no longer exist. They're logged and skipped, but the machine keeps going until its job ends.
- **Register the hub after deploying it.** Until then Restate doesn't know about `Line`.
- **Two orders can still count the same flour**, as in stage 5. With stock for 1,000 orders it won't come up.

## Out of scope for this stage

- Line 2 (stage 10).
- Noticing a stuck job automatically (stage 11).
- Releasing a held order, and delivering more stock (later).
- Showing the hub's activity on the page (stage 7).
- Sending jobs through a topic (stage 12).
