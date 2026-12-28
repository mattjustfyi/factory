# Stage 6b: notice a stuck machine and restart it

Dec 27, 2026 · detailed plan for stage 6b of the [working plan](working-plan.md)

## Goal

When a job doesn't finish, the hub notices and the page says what it knows. If the machine has lost the job, a person presses *Send job again* and the line carries on.

From stage 6, one job that never finishes stops the line, fills the queue and blocks the public button, and nothing reports an error. Today the only way out is [by hand](../../README.md#restarting-a-stuck-job).

**Done when:** restarting Mixer 1 during a job shows it as stuck on the page, and pressing the button gets the order finished, on kind and on AWS.

## Does the outline still hold?

Checked 2026-12-27 against the code after stage 6, and the latest research. The goal holds. These details changed:

| The outline said | Now |
| --- | --- |
| A timer notices a job that's been running too long | One look isn't enough. If the machine is down at that moment, comes back, takes the job and then loses it, nothing would look again. The check repeats until the job is finished |
| It looks at jobs that are *running* | It starts from when the job is *sent*. A job sent to a machine that's down never gets to *running* |
| If only the *done* message was lost, the button makes the machine report *done* again | The check asks the machine and records the answer. No button needed |
| The check mustn't wait in the machine's queue | The button mustn't either. Both get a queue of their own |
| The deploy check should ignore scheduled calls | Already does, [since stage 6](stage-6-one-line-runs-an-order.md#steps-and-tracks). This only holds if the check is a delayed call. A handler that sleeps is a run in progress, and would block every deploy |
| The button can be public | Yes, but its address can be called when no button is showing. It needs its own check and the rate limit |

## How a real factory differs

Partly *(inferred)*:

- **The machine's own problem isn't the hub's to solve.** The control system (SCADA) would raise the alarm, and a person would fix the machine, often at its own panel. Here, Kubernetes restarting the simulator stands in for that.
- **The hub's part is the job.** It knows which batch was on the machine and what's waiting behind it. The button sends the job again; it doesn't restart a machine.
- **Lost *done* messages are rarer.** A controller usually holds *done* until something changes it, so it can be read after a dropped connection. Our simulator says it once.
- **We found nothing in Rhize's docs about this**, so a customer would probably [build it themselves](../research/rhize.md#not-known). That's why its code is kept apart here.

## Decisions

### Decided

From the working plan:

- **Nothing is sent again by itself.** A person always presses the button.
- **The button is public**, in the shop floor section, and shows only when a job is stuck.
- **A machine that's down shows as *not responding***, with no button.
- **The job runs again as if nothing was wasted.** Scrap is out of scope.
- **Kind first, then AWS.**

Decided for this stage (Matt, 2026-12-27):

- **The hub notices, not the page.** Sending a job also schedules a check in Restate for 30 seconds later. What it finds goes in the graph, and the page shows it. The page could have worked it out from the time, with less to build, but then nothing else could use it, such as stage 7's activity feed.
- **The check asks the machine what it's doing.** The clock only says when to ask. This tells a lost job from a slow one and from a machine that's down.
- **Restate never gives up on a machine that's down.** Today it pauses the call after about an hour, and the machine then gets no more jobs until someone resumes it by hand. The setting covers every call in Restate, so one that can never succeed also retries for ever. It still shows in `restate invocations list`, and still blocks a deploy.
- **The code is kept apart from the simplified data hub.** It's an add-on built on the hub, in its own package and its own Restate object, though in the same program. Customers of the real product can [add their own Restate handlers](../research/rhize.md#restate) the same way.

## How it fits together

```mermaid
flowchart TB
    subgraph H["The simplified data hub"]
        SN["Machine / StartNext"]
        EU["Equipment / Update"]
    end
    subgraph J["The add-on"]
        C["JobCheck / Check"]
        A["JobCheck / SendAgain"]
    end
    SN -->|"in 30 seconds"| C
    C -->|"what are you doing?"| X["Mixer 1"]
    C -->|"the done it missed"| EU
    C -->|"the problem, if any"| G["Graph"]
    C -->|"not finished:<br/>again in 30 seconds"| C
    G --> P["Page"]
    P -->|Send job again| W["Web app"]
    W --> A
    A -->|the same job| X
```

What the check does with an unfinished job:

| The machine says | What it means | The check | On the page |
| --- | --- | --- | --- |
| Running this job | Slow, as far as we can tell | Marks it `Late` | *Taking longer than expected* |
| Done with this job | The *done* message was lost or is delayed | Passes the answer to `Equipment/Update`, and marks it `Late` | Finished a moment later |
| Idle, or on another job | It lost the job and will never finish it | Marks it `Stuck` | *Stuck*, with *Send job again* |
| Nothing | It's down, or can't be reached | Marks it `NotResponding` | *Not responding* |

If the job is completed, gone, or no longer has a machine, the check ends and isn't scheduled again.

`JobCheck` is a virtual object keyed by job ID. It has its own queue, so it never waits behind a send that `Machine` is retrying.

It touches the hub's code in two places only: one line in `StartNext` that schedules the check, and one field on a job in the graph. A *done* it passes on goes through the usual rules, so the hub needs no special case.

## Agreed between the hub and the page

These are built separately, so agree them first.

- **In the graph:** a job order gets an optional `problem`: `Late`, `Stuck` or `NotResponding`. The page ignores it on a completed job.
- **From the page to the web app:** `POST /api/floor/jobs/<job ID>/send-again`, with no body. It answers 202 (sent), or 409 if the graph doesn't have that job marked `Stuck`.
- **From the web app to Restate:** `JobCheck/<job ID>/SendAgain`, with no input. The job ID used is the one the graph returned.
- **The job ID in the address comes from the public**, so the web app refuses one that doesn't look like a job ID, and passes it to the graph as a query variable, never as part of the query text.

## Smaller choices (made here; easy to change)

- **Versions:** Restate v1.8.2, Go SDK v1.2.1 and Dgraph v25.5.2 are still the latest (checked 2026-12-27). No new dependencies.
- **30 seconds before the first check, and 30 between checks**, as constants. After a machine comes back, the page can take that long to catch up.
- **The check is scheduled after the claim and before the send.** After the send would be too late: a send to a machine that's down doesn't finish.
- **No answer is a result, not an error.** Otherwise Restate would retry the check instead of recording *not responding*. The check waits 5 seconds for an answer.
- **The simulator's `/status` also gives the time it finished**, so the job's record gets the right end time.
- **The check reads the job again after the machine answers**, and passes *done* on only if the job is still unfinished. See [things to know](#things-to-know) for the gap that leaves.
- **Send again reads the job first.** It sends only if the job is still marked `Stuck`, then clears the mark. Several presses are handled one at a time, so the later ones find nothing to do.
- **Send again tries once.** If the machine has gone down since, the next check says *not responding*. Retrying would start the job much later, when nobody is expecting it.
- **No idempotency key on a press.** Restate would remember it, and could ignore a second press for the same job later.
- **The mark is a field of our own**, not ISA-95's `Held` status. `Held` would replace *waiting* or *running*, which the rest of the hub relies on, and the job isn't on hold: we only know something is wrong. Say so in the schema, and add it to [where our graph is simpler](../research/isa-95.md#where-our-graph-is-simpler).
- **Asking a machine lives in `internal/dispatch/`**, next to sending, so stage 12 has one place to change.
- **The button's address gets the order button's rate limit** on AWS. The two have the same limit but separate allowances (checked in step 5).
- **No new pod and no new network policies.** The web app can already reach Restate, and the hub the machines.

## Files

| File | What it is |
| --- | --- |
| `internal/jobcheck/` | The add-on: read a job, decide what's wrong, set and clear the mark (new) |
| `cmd/hub/jobcheck.go` | The `JobCheck` virtual object (new) |
| `cmd/hub/machine.go` | One line in `StartNext`: schedule the check |
| `internal/dispatch/` | Ask a machine what it's doing |
| `internal/sim/` | The finish time in `/status` |
| `graph/schema.graphql` | `problem` on a job order |
| `internal/web/floor/` | The button's address (new; the folder is an empty placeholder) |
| `internal/web/hub/`, `internal/web/static/` | Reading the marks, and showing them and the button in the shop floor section |
| `deploy/restate/values.yaml` | Never give up retrying (`RESTATE_DEFAULT_RETRY_POLICY__MAX_ATTEMPTS`) |
| `deploy/k8s/aws/` | The rate limit on the button's address |
| `README.md` | What the page shows, and what the button can't fix |

## Steps and tracks

```mermaid
flowchart LR
    D["Plan merged"]
    subgraph A["Session A: the check"]
        S1["1. The check"] --> S2["2. Send again"]
    end
    subgraph B["Session B: the page"]
        S3["3. Page<br/>and button"]
    end
    D --> S1 & S3
    S2 & S3 --> S4["4. Join up and<br/>break it on kind"]
    S4 --> S5["5. AWS"]
    S4 --> S6["6. Docs"]
```

**Two places to run sessions side by side:** A and B at the start, then steps 5 and 6 at the end. Step 2 changes the same files as step 1, so it waits for it. Step 4 needs everything before it merged.

| Step | Can run alongside | Files it changes | Uses the kind cluster |
| --- | --- | --- | --- |
| 1. The check | 3 | `graph/schema.graphql`, `internal/jobcheck/`, `internal/dispatch/`, `internal/sim/`, `cmd/hub/` | Yes |
| 2. Send again | 3 | `internal/jobcheck/`, `cmd/hub/jobcheck.go` | Yes |
| 3. Page and button | 1 and 2 | `internal/web/`, `cmd/webapp/main.go`, `deploy/k8s/aws/` (new rate limit only) | No, Go tests only |
| 4. Join up on kind | Nothing | `deploy/restate/values.yaml`, and any fixes | Yes |
| 5. AWS | 6 | The image pins in `deploy/k8s/base/` (the pin PR) | No |
| 6. Docs | 5 | `README.md` | No |

When running steps side by side:

- **Give each its own session, branch and PR, and name the step**, such as `/next-step stage 6b step 3`. On its own, `/next-step` picks the first step without a ✅, so both sessions would do the same one.
- **Stick to the [agreed names](#agreed-between-the-hub-and-the-page).** If one has to change, change it here first and tell the other session.
- **Don't deploy the page before step 1's schema is loaded.** It asks the graph for `problem`, and without that field the whole page fails to load. So leave the image pin PR until step 5.
- **Both sessions mark a ✅ in this file.** If the second PR conflicts there, keep both marks. Whichever of steps 5 and 6 finishes last marks the stage as done.

1. ✅ **The check.** The `problem` field, the finish time in `/status`, asking the machine, and `Check` scheduling itself again. Tests: each row of the table above, a completed job, a job that's gone, one taken off the machine because it was busy, and one that finishes while the machine is being asked. On kind, confirm that a check runs while a send to the same machine is being retried, and that a waiting check doesn't stop a deploy. Done 2026-12-27: both confirmed on kind, and an order with no machine messages at all was completed by its checks.
   - Reading the job, asking the machine and reading the job again are one function, `Look`, so Restate records them as one step and Go tests cover the whole table.
2. ✅ **Send again.** Tests: a stuck job, one that's no longer stuck, one that's completed, and a machine that's down or busy. Done 2026-12-27: on kind, Mixer 1 was restarted during a job, the job showed as *stuck*, one press of the button got the order completed, and further presses got 409.
   - Reading the job and sending it are one recorded step, and clearing the mark is a second. A machine that doesn't take the job keeps its mark until the next check.
3. ✅ **The page and the button.** The three labels, the button, its address and the rate limit. Tests: each label, a mark on a completed job (ignored), a press with nothing stuck (409), and the graph being down (nothing sent). (The shop floor section lists each job with a problem, with its machine and batch. An address that isn't a job ID gets 400. The rate limit is a second path on the order button's ingress, so the two get the same limit; Traefik probably counts each path separately *(inferred)*, to be checked in step 5.)
4. ✅ **Join up and break it, on kind.** Set the retry limit. Then, in the middle of an order each time:
   - **Mixer 1 restarted during a job.** It shows as *stuck*, and the button finishes the order.
   - **The *done* message lost.** The order carries on by itself, with the right end time and no second run.
   - **A slow job.** Give the mixer a 60-second job time. It shows as *taking longer than expected*, with no button, then finishes.
   - **The mixer down, then back.** *Not responding*, then it carries on by itself.
   - **The mixer down, then restarted during the job it was sent.** This is why the check repeats.
   - **The button pressed several times quickly.** The job runs once.
   - **Dgraph down past a check.** Everything catches up.
   - **The hub deployed while a check is scheduled.** The deploy goes through.

   Afterwards every order is complete and the stock is right, as in stage 6.

   Done 2026-12-27: all eight passed with no code changes, every order completed and the stock came out exact. The *stuck* label and *Send job again* were also checked on the page in a browser. To lose a *done* message, Redpanda was scaled to 0 until the simulator gave up publishing it, about 45 seconds. A one-batch order sent to Restate directly (`{"quantity": 100}`) kept the slower tests short.
5. ✅ **On AWS.** Finish or clear any order in progress, post the new schema, pin the images (merge the pin PR), deploy, apply the new Restate setting with `scripts/restate-install.sh`, and run `scripts/restate-setup.sh`. Restart Mixer 1 during a job and use the button on the public page. Then stop the server partway through an order and start it again. Check the button's address is rate limited.

   Post only the schema, not `scripts/graph-load.sh`: this stage adds one field and no starting data, and loading the data would put stock back to its starting amounts. With `scripts/aws-graph-forward.sh` running:

   ```bash
   curl -sS --fail-with-body -H 'Content-Type: application/graphql' --data-binary @graph/schema.graphql http://localhost:18080/admin/schema
   ```

   Done 2026-12-28, on the 1.0.56 images: Mixer 1 was restarted during a job, and one press on the public page finished the order. After a server stop partway through an order, the Mixer 1 and Oven 1 jobs both showed as *stuck*, one press each finished the order, and the stock came out right. The button's address answers 429 after about 10 quick presses, and has its own allowance, separate from the order button's.
6. ✅ **Docs.** The README's [stuck-job section](../../README.md#restarting-a-stuck-job) becomes "press the button", plus what to do when that doesn't work. Correct what it says about Restate pausing after an hour, and update the layout table.

## What you'll try yourself

Small, hands-on parts, each about 10 minutes:

- **Get it stuck, then rescue it.** Restart Mixer 1 during a job, wait for *stuck*, and press the button.
- **Watch a check wait.** Place an order and find the scheduled `Check` in Restate's page. See it run, and schedule the next one if the job isn't finished.
- **Turn a machine off.** Scale Mixer 1 to 0 and see *not responding*, with the send being retried in Restate beside it. Turn it back on and watch the line carry on.

## Things to know

- **A jammed machine that still says *running* looks the same as a slow one.** The page only says it's late, and a person has to look. Our simulators can't jam.
- **The button fixes the machine's side only.** If the hub's own work on a finished job is failing or was killed, the job stays *taking longer than expected*, because the graph already has the machine's *done*. Look in Restate, as the README describes.
- **The page can say *stuck* when the hub is about to fix it.** A machine that has just come back has no job until Restate's next try, up to a minute later. Pressing the button does no harm.
- **A passed-on *done* could arrive just after the machine's next job starts.** That needs the lost message to turn up in the same moment. The machine would show the old job until its next message, and nothing else would be affected, because the old job is already recorded.
- **Jobs sent before this is deployed have no check.** So AWS must have no order in progress.
- **A job sent again keeps its first start time** if its *running* message was recorded, so its record covers both tries.
- **Never use a sleep for the wait.** It would keep a run in progress and block every hub deploy.
- **Each check is a separate run in Restate**, kept [for a day by default](https://docs.restate.dev/services/configuration). A job left stuck overnight adds about a thousand small ones.
- **A job can end up with two sets of checks**, if its machine was busy and it's claimed again before the first check. Both end when the job does, and doing a check twice is harmless.
- **Stage 12 has to move the question too.** Once jobs go through a control system, the check should ask that, not the machine.

## Out of scope for this stage

- Sending anything again automatically.
- Scrap: throwing away a half-mixed batch.
- Moving a stuck job to another machine (needs Line 2, stage 10).
- Telling a jammed machine from a slow one.
- Alerts away from the page, such as email.
- Who can press the button (stage 8).
