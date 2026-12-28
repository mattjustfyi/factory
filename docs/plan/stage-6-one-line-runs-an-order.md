# ✅ Stage 6: one line runs a whole order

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

Decided for this stage (Matt, 2026-12-26):

- **Picking and finishing jobs is keyed by machine.** "Start what's next" means "find this machine's next job", and Restate runs it one at a time for each machine. Two orders arriving together both ask for Mixer 1's next job, so the second sees the first one's job and sends nothing. The working plan had keyed this by order, which would have let both run at once. Keying by line would also work, but a mixer that's down would then hold up its oven's reports. See [limits of the machine key](#limits-of-the-machine-key).
- **The web app checks for "queue full", before sending the order.** It counts unfinished orders in the graph, so the button can say so straight away. The limit is there because the button is public, so it belongs with the button, like the rate limit. The hub's count would be exact, but by then the button has already said "sent". The catch: several presses in the same moment could each get in. If the graph is down the web app can't count, so it lets the order through, and the rate limit still applies.
- **A new hub version replaces the old one in place, after a check.** A script stops the deploy if a run has started and not finished. Our runs last moments, so waiting a few seconds is normally enough. Something could still start between the check and the new pod, so this lowers the risk rather than removing it. A broken run is ended by hand and its step started again. See [what we'd do in practice](#deploying-the-hub-in-practice).
- **The stall check comes straight after this stage**, as [stage 6b](working-plan.md#-stage-6b-notice-a-stuck-machine-and-restart-it), instead of stage 11. A simulator that restarts mid-job never reports *done*. Before this stage that cost one job. Now it stops the line, the queue fills, and the public button is refused until someone steps in. Stopping the AWS server mid-order does the same. Until stage 6b, send the job again by hand: it works, because the restarted simulator has forgotten it.

## How it fits together

```mermaid
flowchart TB
    B["Order button"] --> OS["Order / Start<br/>check stock, split"]
    M["Machine message"] --> EU["Equipment / Update<br/>save readings, check rules"]
    EU -->|running| JR["Machine / JobRunning"]
    EU -->|mixer done| MD["Machine / MixerDone"]
    EU -->|oven done| OD["Machine / OvenDone"]
    OS -->|for the mixer| SN["Machine / StartNext"]
    MD -->|"for itself and the oven"| SN
    OD -->|for itself| SN
    OD --> OC["Order / Complete"]
    OC -->|"for the mixer, if every batch is done"| SN
    SN -->|HTTP| X["Mixer 1 or Oven 1"]
```

- Each box in the hub is a handler. `Equipment`, `Order` and `Machine` are Restate virtual objects. `Equipment` and `Machine` are both keyed by equipment ID, but each has its own queue, so a send that's being retried doesn't stop that machine's readings being saved.
- Calls between objects are **one-way sends**. Restate keeps the message and delivers it, and the sender doesn't wait. Two objects waiting for each other [can lock up for good](https://docs.restate.dev/develop/go/service-communication), and with sends that can't happen.
- Restate runs calls to one key [in the order they arrive](https://docs.restate.dev/foundations/services).

## Limits of the machine key

- **A machine that's down still holds up its own queue.** The run sending it a job keeps retrying, and later work for that machine waits. Other machines carry on. After about an hour Restate pauses the run, and that machine gets no more jobs until someone resumes it.
- **It doesn't stop two machines picking the same job.** With one mixer and one oven that can't happen. In stage 10, Mixer 1 and Mixer 2 could both pick the same batch, so claiming has to say "only if no machine has this job yet". Keying by line would need the same.
- **It doesn't protect what machines share.** Stock is the example: see [things to know](#things-to-know).
- **It doesn't notice a machine that took a job and never finished it.** The send worked, so nothing is retrying.

**What a real factory might do** *(not researched; our own reasoning)*: separate choosing a job from delivering it. The data hub or MES might pick the job and record that in its database, then put it on a queue and move on. The control system would take it from there when the machine is ready, so a machine being down wouldn't hold up the hub. Stage 12 plans something like this. We haven't found [how Rhize sends a full job](../research/rhize.md#not-known), so check how real systems do it before planning that stage.

## Deploying the hub in practice

Replacing the code in place is a shortcut that suits this demo. **In practice, both versions would run side by side:** new runs start on the new version, and the old one stays up until none of its runs are left. Then it's removed.

- Restate is built for this. Each version is registered at its own address, and a run [starts and ends on the same version](https://docs.restate.dev/services/versioning).
- Rhize has worked this way [since 4.6.1](../research/rhize.md#hard-problems-in-this-design).
- To do it here, each hub version would need its own Deployment and Service. The [Restate operator](https://github.com/restatedev/restate-operator) can manage that, though we haven't checked it works with a Restate it didn't install.

It matters more the longer runs last. Ours take about a second, but one that waits for days would make "wait until nothing is running" impossible.

## What a rule sends

The rules and the machine handlers are built separately against this, so agree it first. `Equipment/Update` sends this to `Machine/<equipment ID>/<handler>`:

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
- **Start what's next**, for one machine:
  1. Find the current order: the running one, or else the oldest waiting one by `receivedAt`. Held orders are skipped.
  2. If this machine already has a sent job that isn't completed, do nothing.
  3. Otherwise claim the first job that's ready for this type of machine, send it, and clear the claim if the machine answers "busy". This is stage 5's code, moved out of start order.
- **A claim changes a job only if it has no machine**, with `not: {has: equipment}` in the update's filter. Checked on Dgraph v25.5.2 (2026-12-26): a second claim changes nothing, and of two at once one gets through and the other changes nothing or gets "transaction has been aborted". A claim that changed nothing reads the job back, in case an earlier try of its own got through.
- **Finishing a job is several writes, in this order:** take ingredients off stock, write the job response with its lots, then mark the job completed. Dgraph runs several mutations in one request [one after the other, and carries on if one fails](https://docs.dgraph.io/graphql/mutations/mutations-overview), so they can't be treated as all-or-nothing. Each is its own recorded step instead.
- **Stock is written as the new amount, not "minus 50".** The amount is worked out in the recorded read step, so a repeated write gives the same answer. Dgraph's GraphQL docs show no way to subtract anyway.
- **The batch's own lot first, then the lowest lot ID**, moving to the next if one runs out. So an oven uses the dough mixed for its batch, even when other dough is waiting, and a loaf traces back to the right flour. A lot at zero becomes `Consumed`. If stock runs short, take what's there and log a warning: the dough has already been made.
- **IDs come from the job**, such as `<job>-response` and `<batch>-dough`, so writing twice can't make two.
- **Times come from the machine's messages**, not the hub's clock. If the *running* message was lost, the start time stays empty.
- **A job's status only moves forward.** A late *running* message can't undo *completed*.
- **A job the graph doesn't know** (one started with curl) records nothing, but still runs start what's next. Otherwise a job typed by hand on Mixer 1 would leave the line stopped. The same goes for a job typed onto the wrong type of machine, such as a mix job on the oven.
- **A bake job goes to the oven on the line that mixed it**, found through the machine's line in the graph.
- **An order becomes *Running*** when its first job does. `Order/Complete` checks that every batch is done, and does nothing if one isn't or if it's already complete. It logs "1,000 loaves done", where an ERP would hear it.
- **The page shows the order being made**, not the newest, with waiting orders listed below it. With a queue, the newest order is usually one where nothing is happening. If nothing is running or waiting, it shows the last one finished.
- **"Queue full" means 4 unfinished orders**, one running and 3 waiting. Held orders don't count, or a shortage would block the button for good. The web app answers 409, so it isn't confused with the rate limit's 429.
- **Mixing ahead of the oven is allowed.** Both jobs take 5 seconds, so it hardly happens.
- **No new network policies.** The new handlers are in the hub.

## Files

| File | What it is |
| --- | --- |
| `internal/isa95/` | The rule table, and the machine's type in the read query |
| `cmd/hub/equipment.go` | Sends to `Machine` when a rule matches |
| `internal/workflows/` | Start what's next, job running, mixer done, oven done, complete order. Still no Restate in it |
| `cmd/hub/machine.go` | The `Machine` virtual object |
| `cmd/hub/order.go` | `Start` asks for the mixer's next job instead of sending one itself. New `Complete` handler |
| `internal/web/hub/`, `internal/web/static/` | The order being made, and the waiting orders |
| `internal/web/erp/` | "Queue full" |
| `scripts/` | The check before deploying the hub |
| `graph/queries/` | Example queries tracing a bread lot to its ingredients and finding stuck jobs |
| `README.md` | Following an order, restarting a stuck job, deploying the hub safely |

The schema already has everything this needs.

## Steps and tracks

```mermaid
flowchart LR
    D["Decisions and<br/>message agreed"]
    subgraph R["Rules track"]
        S1["1. Rule list"]
    end
    subgraph L["Jobs track (longest)"]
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
- **Only the jobs track uses the kind cluster** until step 7. The rules and page tracks are checked with Go tests. The deploy track needs a Restate to try its script on, so give it a throwaway one in Docker.
- **Leave the image pin PR until step 9.** Until step 7, orders never finish, so the button would refuse everything after the fourth.

1. ✅ **The rule list.** The table, and matching each update's old and new values against it. `Equipment/Update` only logs what matched for now. Tests: *running*, *done*, a repeat (no match), and *done* to *done* with a new job (match).
2. ✅ **Start what's next.** The `Machine` object, with claiming and sending moved out of start order. Check first, against a real Dgraph, that one update can say "only if this job has no machine yet": its docs suggest it but don't show it. Tests: machine free, machine with a job, busy (claim cleared), a bake job whose dough isn't ready, two orders waiting, a held order, nothing to do.
3. ✅ **Record a finished job.** Job running, mixer done and oven done, each asking for the next jobs the diagram shows. Tests: a normal job, the same message twice, *done* without *running*, *running* after *done*, an unknown job, and stock running out partway.
4. ✅ **Complete order.** Tests: a batch still going, the last batch, already complete, and the next order starting.
5. ✅ **The page and the queue limit.** Show the order being made and those waiting, and refuse the button when 4 are unfinished. Tests: nothing running, one running with others waiting, full, held orders not counted, and the graph being down.
6. ✅ **Safe hub deploys.** A check that stops the deploy, on kind and on AWS, if a run has started and not finished, and lists what it found. Update the comment on `--force` in `restate-setup.sh`. Prove it: hold a run in progress, try to deploy, and see the deploy stopped. Let the run finish, and see the deploy go through. Done 2026-12-26: `scripts/check-no-runs.sh`, run by `hub-kind.sh` and `aws-deploy.sh`.
   - "Started" means Restate has pinned the run to a hub version, which it does at the first recorded step. Queued and scheduled calls don't count, so stage 6b's timers won't block a deploy.
   - `SKIP_RUN_CHECK=1` deploys without checking, for the *break a run* exercise below, or when the fix for a stuck run is itself a deploy.
   - Tried against a throwaway Restate, hub and Dgraph in Docker, with stand-ins for the commands that change a cluster: a run retrying with Dgraph down stopped both scripts, and both went through once it finished. Neither has run against a real cluster yet; steps 7 and 9 do that.
7. ✅ **Join up on kind.** `Equipment/Update` sends to `Machine`. This also finishes the running rule and the mixer done and oven done items in the working plan, so mark them. Reset the graph, press the button once and watch 10 batches finish, in about a minute. Then place 4 orders, see the fifth refused, and watch the rest run in turn. Check the numbers: 1,000 loaves use 500 kg of flour, 350 kg of water and 10 kg of yeast, and make 10 dough lots and 10 bread lots. Trace one bread lot back. Done 2026-12-27: a fifth press was refused with 4 orders unfinished, and all 6 orders since the reset completed with the right totals.
8. ✅ **Break it on purpose, on kind**, in the middle of an order each time. Afterwards the order must be complete, with every job run once and the stock right.
   - Dgraph down, then back.
   - The hub deleted.
   - Restate deleted.
   - The oven down, then back. The mixer should carry on meanwhile.
   - The mixer down between jobs, then back. The oven's *done* should be recorded straight away.
   - A *running* message lost.
   - The mixer restarted during a job. This one is expected to stop the line; restart the job by hand.
   - The hub deployed with changed steps while a run is in progress. The check should stop it.

   Done 2026-12-27. Every order completed with the right totals. Notes for doing it again:
   - **A machine down between jobs:** there are only milliseconds between jobs, so stop the hub, let the machine finish its job, stop the machine, then start the hub.
   - **A lost *running* message:** delete Restate's subscription, place an order, move the consumer group past that message with `rpk group seek`, then create the subscription again. Done on an order's first job, not mid-order. The job got an end time and no start time, as expected.
   - **The deploy check** stopped `hub-kind.sh` while a send to the oven was retrying. Deploying past it with an extra first step failed the run with a journal mismatch.
9. ✅ **On AWS.** Check nothing is in progress, reset the graph, pin the images, deploy, run `restate-setup.sh`, and repeat step 7's check on the public page. Check memory with `kubectl top`. Done 2026-12-27 with images 1.0.50: all 5 orders completed, a sixth press was refused with 4 unfinished, the stock added up (100 jobs, 50 bread lots), and the server used 3.0 GB of its 8 GB.
10. ✅ **Docs.** README sections and the layout table. Done 2026-12-27. The stuck-job steps were tried on kind: Mixer 1 restarted mid-order, the job was sent again, and the order completed.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Follow one batch in Restate's page.** Find the mixer's *done* message, the `MixerDone` it started, and the bake job that sent.
- **Fill the queue.** Press the button until it's refused, then watch the orders take their turn.
- **Trace a loaf.** Pick a bread lot and query back to the flour lot it came from.
- **Stop the line, then rescue it.** Restart Mixer 1 during a job, see the line stop, and send the job again with curl.
- **Break a run with a deploy** (kind only). Hold a run in progress with the oven down, change the order of its steps, deploy past the check, and find the journal mismatch in Restate's page.

## Things to know

- **A stopped line looks like a quiet one.** Nothing fails when a message never comes, so there's no error to find. Look for a job that has a machine but isn't completed.
- **Two lines will share the stock.** Working out the new amount and then writing it is safe while only one mixer does it. Stage 10 has to fix this, or two mixers finishing together could each overwrite the other's amount.
- **Don't reset the graph during an order.** Restate still has messages for jobs that no longer exist. They're logged and skipped, but the machine keeps going until its job ends.
- **Register the hub after deploying it.** Until then Restate doesn't know about `Machine`.
- **Two orders can still count the same flour**, as in stage 5. With stock for 1,000 orders it won't come up.

## Out of scope for this stage

- Line 2 (stage 10).
- Noticing a stuck job automatically, and a button to restart it (stage 6b).
- Running two versions of the hub side by side.
- Releasing a held order, and delivering more stock (later).
- Showing the hub's activity on the page (stage 7).
- Sending jobs through a topic (stage 12).
