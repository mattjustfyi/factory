# Stage 6b: notice a stuck machine and restart it

Dec 27, 2026 · detailed plan for stage 6b of the [working plan](working-plan.md)

## Goal

When a job doesn't finish, the hub notices and the page says so. A person presses *Restart job*, and the line carries on.

From stage 6, one job that never finishes stops the line, fills the queue and blocks the public button, and nothing reports an error. Today the only way out is [by hand](../../README.md#restarting-a-stuck-job).

**Done when:** restarting Mixer 1 during a job shows it as stuck on the page, and pressing the button gets the order finished, on kind and on AWS.

## Does the outline still hold?

Checked 2026-12-27 against the code after stage 6, and the latest research. The goal holds. These details changed:

| The outline said | Now |
| --- | --- |
| A timer notices a job that's been running too long | One look isn't enough. If the machine is down at that moment, comes back, takes the job and then loses it, nothing would look again. The check repeats until the job is finished |
| It looks at jobs that are *running* | It starts from when the job is *sent*. A job sent to a machine that's down never gets to *running* |
| The check mustn't wait in the machine's queue | The button mustn't either, or it could wait behind a send that's being retried |
| The deploy check should ignore scheduled calls | Already does, [since stage 6](stage-6-one-line-runs-an-order.md#steps-and-tracks). This only holds if the check is a delayed call. A handler that sleeps is a run in progress, and would block every deploy |
| The button can be public | Yes, but its address can be called when no button is showing. It needs its own check and the rate limit |

**From the research:**

- We found nothing in Rhize's docs about noticing a stuck job, so this part is our own design. Its workflows can [start from a timer](../research/rhize.md#workflow-service), and its agent can read a value from a machine on request, so both halves of the check have a counterpart there.
- Factories treat "the job is taking too long" and "the machine isn't answering" as [two different problems](../research/industry.md#what-newcomers-miss). So does this plan.

## Decisions

### Decided

From the working plan:

- **Nothing restarts by itself.** A person always presses the button.
- **The button is public**, in the shop floor section, and shows only when a job is stuck.
- **A machine already running the job ignores the repeat.** One that has finished it reports *done* again.
- **A machine that's down shows as *not responding***, with no button.
- **The job runs again as if nothing was wasted.** Scrap is out of scope.
- **Kind first, then AWS.**

### Open (for Matt)

The rest of this plan assumes the recommended answers, and changes if Matt picks differently.

1. **Who notices: the hub or the page?**
   - **The hub, with a timer in Restate (recommended).** Sending a job also schedules a check for 30 seconds later. The check writes what it finds to the graph, and the page shows it. Anything else can use it too, such as stage 7's activity feed. It's also practice with Restate's delayed calls.
   - **The page.** The graph would record when each job was sent, and the web app would call it stuck after 30 seconds. Less to build and no timers, but the hub itself never knows, and it can't tell *stuck* from *not responding*.
2. **Does the check ask the machine, or only look at the clock?**
   - **Ask the machine what it's doing (recommended).** This is what tells *stuck* from *not responding*, and a slow job isn't reported by mistake. The catch: a machine that says *running* for ever is never marked. Our simulators can't do that, but a jammed real machine could.
   - **Only the clock.** Simpler, and catches a jam, but a restarted job can show as stuck again while it's running, and a machine that's down looks the same as one that forgot its job.
3. **Should Restate ever give up on a machine that's down?** Today it pauses the call after about an hour. That machine then gets no more jobs, and its *done* messages aren't recorded, until someone resumes the call by hand. The button can't fix that.
   - **Never give up (recommended).** One setting, for every call in Restate. The machine picks up where it left off, however long it was away. A call that can never succeed would also retry for ever, but it shows in `restate invocations list` and still blocks a deploy.
   - **Leave it.** The page would show *stuck* with a button that doesn't help, and the README would say how to resume.

## How it fits together

```mermaid
flowchart TB
    SN["Machine / StartNext<br/>claims a job"] -->|"in 30 seconds"| C["Machine / Check"]
    SN -->|the job| X["Mixer 1"]
    C -->|"what are you doing?"| X
    C -->|"stuck, not responding<br/>or fine"| G["Graph"]
    C -->|"not finished:<br/>again in 30 seconds"| C
    G --> P["Page"]
    P -->|Restart job| W["Web app"]
    W -->|"the job marked stuck"| R["Machine / Restart"]
    R -->|the same job| X
```

What the check does with an unfinished job:

| The machine says | What it means | Shown on the page |
| --- | --- | --- |
| Nothing: no answer | It's down, or can't be reached | *Not responding* |
| Running this job | It's working | Nothing |
| Anything else | It forgot the job, or its *done* message was lost | *Stuck*, with the button |

If the job is completed, gone, or no longer this machine's, the check ends and isn't scheduled again.

## Agreed between the hub and the page

These are built separately, so agree them first.

- **In the graph:** a job order gets an optional `problem`, either `Stuck` or `NotResponding`. The page ignores it on a completed job.
- **From the page to the web app:** `POST /api/floor/machines/<equipment ID>/restart`, with no body. It answers 202 (sent), or 409 if that machine has no job marked `Stuck`.
- **From the web app to Restate:** `Machine/<equipment ID>/Restart` with `{"jobOrder": "<job ID>"}`. The job ID comes from the graph, not the browser.

## Smaller choices (made here; easy to change)

- **Versions:** Restate v1.8.2, Go SDK v1.2.1 and Dgraph v25.5.2 are still the latest (checked 2026-12-27). No new dependencies.
- **30 seconds before the first check, and 30 between checks**, as constants in the hub. After a machine comes back, the page can take that long to catch up.
- **The check is scheduled after the claim and before the send.** After the send would be too late: a send to a machine that's down doesn't finish.
- **`Check` and `Restart` are shared handlers.** Restate runs these [alongside the machine's queue](https://docs.restate.dev/foundations/handlers) instead of in it.
- **No answer is a result, not an error.** Otherwise Restate would retry the check instead of recording *not responding*. The hub waits 5 seconds for an answer.
- **Restart reads the job again first.** It sends only if the job is still marked `Stuck` and still belongs to that machine, then clears the mark. Two presses at once are safe, because the machine ignores a job it's already running.
- **Restart tries once and doesn't retry the send.** If the machine has gone down since, the next check says *not responding*. Retrying would restart the job much later, when nobody is expecting it.
- **No idempotency key on a restart.** Restate would remember it, and could ignore a second restart of the same job.
- **A repeated *done* carries the original finish time**, so the job's record says when it really finished.
- **The mark is a field of our own**, not ISA-95's `Held` status. `Held` would replace *waiting* or *running*, which the rest of the hub relies on, and the job isn't on hold: we only know something is wrong. Add it to [where our graph is simpler](../research/isa-95.md#where-our-graph-is-simpler).
- **Asking a machine lives in `internal/dispatch/`**, next to sending, so stage 12 has one place to change.
- **The restart address gets the order button's rate limit** on AWS. Check whether the two share one allowance; it's fine if they do.
- **No new network policies.** The web app can already reach Restate, and the hub the machines.

## Files

| File | What it is |
| --- | --- |
| `internal/sim/` | Report *done* again when sent a job that's already finished |
| `graph/schema.graphql` | `problem` on a job order |
| `internal/dispatch/` | Ask a machine what it's doing |
| `internal/workflows/` | Read an unfinished job, decide what's wrong, set and clear the mark |
| `cmd/hub/machine.go` | `Check` and `Restart`; `StartNext` schedules the first check |
| `internal/web/floor/` | The restart address (new; the folder is an empty placeholder) |
| `internal/web/hub/`, `internal/web/static/` | *Stuck* and *not responding* on the machine, and the button in the shop floor section |
| `deploy/restate/values.yaml` | Never give up retrying (open decision 3) |
| `deploy/k8s/aws/` | The rate limit on the restart address |
| `README.md` | What the page shows, and what the button can't fix |

## Steps and tracks

```mermaid
flowchart LR
    D["Decisions and<br/>names agreed"]
    subgraph M["Machine track"]
        S1["1. Report<br/>done again"]
    end
    subgraph H["Hub track (longest)"]
        S2["2. The check"] --> S3["3. Restart"]
    end
    subgraph W["Page track"]
        S4["4. Page<br/>and button"]
    end
    D --> S1 & S2 & S4
    S1 & S3 & S4 --> S5["5. Join up and<br/>break it on kind"] --> S6["6. AWS"] --> S7["7. Docs"]
```

Steps 1, 2 and 4 touch different files, so they can run at the same time, each in its own session, branch and PR. The schema change goes in step 2; step 4 uses the agreed name and is checked with Go tests.

1. **The simulator reports *done* again.** Tests: a repeat while running publishes nothing, a repeat once done publishes *done* with the original time, and a restarted simulator runs the job again. Today's test expects a repeat to publish nothing, so it changes.
2. **The check.** The `problem` field, asking the machine, and `Check` scheduling itself again. Tests: each row of the table above, a completed job, a job that's gone, and one taken off the machine because it was busy. On kind, confirm that a check runs while a send to the same machine is being retried, and that a waiting check doesn't stop a deploy.
3. **Restart.** Tests: a stuck job, one that's no longer stuck, one that has moved on, and a machine that's down or busy.
4. **The page and the button.** The marks, the button, the restart address and its rate limit. Tests: a stuck job, not responding, a mark on a completed job (ignored), a restart with nothing stuck (409), and the graph being down (nothing sent).
5. **Join up and break it, on kind.** Set the retry limit. Then, in the middle of an order each time:
   - **Mixer 1 restarted during a job.** It shows as stuck, and the button finishes the order.
   - **The *done* message lost.** The button gets it reported again, without a second run.
   - **The mixer down, then back.** *Not responding*, with no button, then it carries on by itself.
   - **The mixer down, then restarted during the job it was sent.** This is why the check repeats.
   - **The button pressed several times quickly.** The job runs once.
   - **Dgraph down past a check.** Everything catches up.
   - **The hub deployed while a check is scheduled.** The deploy goes through.

   Afterwards every order is complete and the stock is right, as in stage 6.
6. **On AWS.** Finish or clear any order in progress, post the new schema with `scripts/graph-load.sh`, pin the images, deploy, and run `scripts/restate-setup.sh`. The seed data puts stock back to its starting amounts, so load it only when nothing is running. Restart Mixer 1 during a job and use the button on the public page. Then stop the server partway through an order and start it again. Check the restart address is rate limited.
7. **Docs.** The README's [stuck-job section](../../README.md#restarting-a-stuck-job) becomes "press the button", plus what to do when that doesn't work. Update the layout table.

## What you'll try yourself

Small, hands-on parts, each about 10 minutes:

- **Get it stuck, then rescue it.** Restart Mixer 1 during a job, wait for *stuck*, and press the button.
- **Watch a check wait.** Place an order and find the scheduled `Check` in Restate's page. See it run, and schedule the next one if the job isn't finished.
- **Turn a machine off.** Scale Mixer 1 to 0 and see *not responding*, with the send being retried in Restate beside it. Turn it back on and watch the line carry on.

## Things to know

- **The button fixes the machine's side only.** If the hub's own work on a finished job is failing or was killed, the machine reporting *done* again changes nothing, because the graph already says *done*. Look in Restate, as the README describes.
- **A false *stuck* can flash up.** After Dgraph has been down, a check can run before the machine's *done* message is recorded. It clears itself, and pressing the button does no harm.
- **Jobs sent before this is deployed have no check.** So AWS must have no order in progress.
- **A restarted job keeps its first start time** if its *running* message was recorded, so its record covers both tries.
- **Never use a sleep for the wait.** It would keep a run in progress and block every hub deploy.
- **Each check is a separate run in Restate**, kept [for a day by default](https://docs.restate.dev/services/configuration). A job left stuck overnight adds about a thousand small ones.
- **Stage 12 has to move the question too.** Once jobs go through a control system, the hub should ask that, not the machine.

## Out of scope for this stage

- Restarting anything automatically.
- Scrap: throwing away a half-mixed batch.
- Moving a stuck job to another machine (needs Line 2, stage 10).
- A machine that says *running* for ever.
- Alerts away from the page, such as email.
- Who can press the button (stage 8).
