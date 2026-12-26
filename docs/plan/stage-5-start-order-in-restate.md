# Stage 5: start order moves into Restate

Dec 23, 2026 · detailed plan for stage 5 of the [working plan](working-plan.md)

## Goal

The order button sends the order to Restate, as an outside ERP would, instead of writing it to the graph itself. Restate runs a new handler in the hub, *start order*, which checks there's enough stock, splits the order into 10 batches and 20 jobs, and sends the first mix job to Line 1's mixer.

This is the first time anything flows *down*, from the hub to a machine. The mixer's reports come back up through what stage 4 built. Nothing reacts to them yet: when the mixer is done, the line stops there until stage 6.

**Done when:** pressing the button makes the order and its 10 batches appear on the page, and Mixer 1 goes *running*, then *done*, on batch 1's mix job with nobody using curl, on kind and on AWS. An order placed while the graph is down appears once it's back, and only once.

## Decisions

### Decided

From the working plan and earlier stages:

- **The ERP sends only the order.** The data hub does the splitting.
- **The ERP section calls Restate over HTTP**, not through a shortcut inside the web app.
- **All 20 jobs are created up front.** Only the first mix job is sent.
- **Order-level work runs in a Restate virtual object keyed by order ID**, so each order has one thing happening to it at a time.
- **A job's `equipment` field is filled in just before the job is sent**, so a job that's been sent but not yet reported as running can't be sent again.
- **Not enough stock for the whole order means it's held**, not split.
- **"Busy" isn't an error.** If the mixer answers 409, the job stays waiting.
- **The hub calls the machines, not Restate**, so it's the hub that the simulators' network policy lets in.
- **Kind first, then AWS.**

Decided for this stage (Matt, 2026-12-23):

- **The button answers straight away**, without waiting for the order to be split. Restate takes the order, and it appears at the next refresh. If the graph is down, Restate keeps the order and it appears later. The catch: the button says "sent", which isn't yet "split". Polling or something similar can give the user more feedback later. Rhize offers [both ways](https://docs.rhize.com/latest/how-to/bpmn/trigger-workflows/): `createAndRunBpmn` returns straight away and `createAndRunBpmnSync` waits.
- **Enough stock means what's in the lots now.** Two orders could both count the same flour, so stock could run short later. Subtracting what unfinished orders still need is in the working plan's [additional ideas](working-plan.md#additional-ideas).
- **Each order sends its own first mix job if Mixer 1 is free.** Nothing finishes an order until stage 6, so making orders wait their turn now would mean nothing moves after the first press. If the mixer is busy, the job stays *Waiting* in the graph and nothing picks it up in this stage. Stage 6 replaces this with its order queue.

## The request between the ERP and the data hub

The web app and the hub are built separately against this, so agree it first:

```
POST http://restate:8080/restate/send/Order/<order ID>/Start
idempotency-key: <order ID>
Content-Type: application/json

{"quantity": 1000}
```

- The ERP section makes the order ID, as it does today, since a real ERP gives its orders their own numbers.
- Restate answers with an invocation ID and `"status": "Accepted"` ([docs](https://docs.restate.dev/services/invocation/http)). The `/restate/…` paths replaced older ones after v1.6.
- The key makes a repeat safe: within 24 hours, Restate doesn't run the same key again.

## Smaller choices (made here; easy to change)

- **Versions:** Restate v1.8.2 and Go SDK v1.2.1 are still the latest (checked 2026-12-23). No new dependencies.
- **Start order's steps**, each recorded by Restate so a retry carries on from the last one finished:
  1. **Read** the recipe, the stock, Line 1's mixer, and whether the order already exists. If it exists, stop: there's nothing to do.
  2. **Write** the order with its batches and jobs, in one mutation as now. If the order is held, write it with no batches and stop. If Dgraph says the ID already exists here, an earlier try got through, so carry on.
  3. **Claim** the first mix job: set its `equipment` to the mixer.
  4. **Send** it to the mixer.
  5. If the mixer was busy, **clear** the claim.
- **Asking the mixer is how we find out if it's free.** The graph can be a moment behind, and two orders can arrive together. Keying by order ID doesn't stop two orders wanting the same mixer, but the mixer takes only one.
- **The simulator accepts the same job twice but runs it once.** If its answer is lost, Restate sends the job again. Today that gives a 409 while it's running, which looks like "busy with something else", or a second run once it's done. Instead, a repeat of the machine's latest job gets the same 202 and starts nothing.
- **A held order uses ISA-95's `Held`** ("[stopped by a problem, such as missing materials](../research/isa-95.md#statuses)"), added to `RequestState`. The page shows it as *waiting for materials*. Nothing releases it in this stage.
- **What an order needs comes from the recipe in the graph:** everything the steps consume, except what another step makes (dough). No ingredient names in the code.
- **The hub takes any quantity from 1 to 10,000**, in batches of 100 with any remainder in the last. Anything else fails for good, as a bad message does. The button still sends 1,000.
- **Line 1 is a constant** until stage 10 switches on Line 2. The mixer is found in the graph: the machine on that line whose type matches the mix step.
- **All sending goes through one small package**, `internal/dispatch`, so stage 12 can replace HTTP with a topic in one place. A machine's address comes from its ID (`http://mixer-1:8080`), which is already its Kubernetes service name.
- **Order and job states stay *Waiting*.** Stage 6 marks them running, from the machine's own report.
- **Network policies:**

  | Pod | Lets in |
  | --- | --- |
  | Restate | Adds the web app, on 8080 only. The admin port (9070) stays closed |
  | Machine simulators | Adds the hub, on 8080 |

## Files

| File | What it is |
| --- | --- |
| `internal/sim/` | Same job twice is accepted, run once |
| `deploy/k8s/base/machine-sim-network-policy.yaml` | Lets the hub in |
| `internal/web/erp/` | Sends the order to Restate. The splitting code and mutation move out |
| `cmd/webapp/main.go`, `deploy/k8s/base/webapp.yaml` | `RESTATE_URL` setting |
| `internal/web/static/app.js` | "Sent" message, and *waiting for materials* |
| `deploy/k8s/base/restate.yaml` | Lets the web app in on 8080 |
| `internal/workflows/` | Start order's logic: stock check, splitting, claiming. No Restate in it, like `internal/isa95`, so it's tested without a server |
| `cmd/hub/order.go` | The `Order` virtual object and its `Start` handler |
| `internal/dispatch/` | Sends a job to a machine |
| `graph/schema.graphql` | `Held` |
| `README.md` | Placing an order through Restate and following it |

## Steps and tracks

Steps 1, 2 and 3 can be built at the same time, because they touch different files and meet only at the request above. Step 4 follows step 3 in the same code. Everything joins at step 5.

```mermaid
flowchart LR
    D["Decisions and<br/>request agreed"]
    subgraph M["Machine track"]
        S1["1. Simulator takes<br/>a repeat safely"]
    end
    subgraph W["Web app track"]
        S2["2. Button calls<br/>Restate"]
    end
    subgraph H["Hub track"]
        S3["3. Check stock,<br/>split the order"] --> S4["4. Send the<br/>first mix job"]
    end
    D --> S1 & S2 & S3
    S1 & S2 & S4 --> S5["5. Join up<br/>on kind"]
    S5 --> S6["6. Break it<br/>on purpose"] --> S7["7. AWS"] --> S8["8. Docs"]
```

The hub track is the longest, so it sets the pace. If steps run in parallel:

- Each gets its own session, branch and PR. `/next-step` picks the first step without a ✅, so name the step you want.
- **Only the hub track uses the kind cluster.** There's one cluster, so two sessions deploying to it would overwrite each other. Steps 1 and 2 are checked with Go tests.
- **Merge step 2 after step 4**, or the button on `main` sends orders to a handler that doesn't exist yet. Leave the image pin PR until step 7.

1. ✅ **The simulator takes a repeat safely.** The latest job sent again gets a 202 and doesn't run again; a different job while running still gets a 409. Let the hub in through the network policy. The README's curl example then needs a new job ID each time, so change it to say so.
2. ✅ **The button calls Restate.** The ERP section sends the request above and answers 202, trying once more with the same key if Restate doesn't answer. Tested against a fake Restate: accepted, refused, and no answer. Add `RESTATE_URL` and the network policy.
3. ✅ **Check stock and split the order.** `Held` in the schema, the logic in `internal/workflows`, and the `Order` object in the hub. Tests: a normal order, an order that already exists, too little of one ingredient, a remainder batch, a bad quantity, and the graph being down. On kind, register the hub again and place an order with curl through a port-forward to Restate.
4. ✅ **Send the first mix job.** `internal/dispatch`, then the claim, send and clear steps, with the read step also finding Line 1's mixer (left out of step 3, where nothing would use it). Tests against a fake machine: accepted, busy (claim cleared), and not answering (retried). The hub can't reach the simulators on kind until step 1's network policy is in.
5. ✅ **Join up on kind.** All three tracks together. Press the button and follow the order from Restate's page to Mixer 1 and back up to the factory page. Press it twice quickly: two orders, and only one of them gets the mixer. Check the hub no longer warns that the job isn't in the graph, and that a throwaway pod still can't reach Restate or the simulators.
6. ✅ **Break it on purpose, on kind.** Nothing was lost or doubled (2026-12-23):
   - Dgraph down when the button was pressed, then back. The button answered *sent*, Restate retried, and one order appeared once Dgraph was back. Mixer 1 ran its job once.
   - The hub deleted while it was still trying to send (Mixer 1 was down, to hold the order there). The new hub pod carried on at the `send` step. One order, and Mixer 1 ran the job once.
   - Mixer 1 down, then back. The order and its batches appeared straight away, with the job claimed. Mixer 1 ran it once when it came back.
   - Restate down. The button showed an error after about 10 seconds (two tries). No order was written, even after Restate came back.
   - Flour lowered to less than an order needs. The order was held, with no batches, and nothing was sent.
   - The same request sent twice with curl. Restate answered `Accepted`, then `PreviouslyAccepted`. One order.
7. ✅ **On AWS.** Load the schema, pin the new images, deploy, register the hub again, and repeat step 5's check on the public page. Check the rate limit still works, that Restate and the simulators still don't answer from outside, and memory with `kubectl top`. Done 2026-12-26, with images 1.0.33:
   - Two presses gave two orders. Mixer 1 ran one order's first mix job, and the other was left waiting. No warning about an unknown job.
   - The rate limit let 10 orders through, then answered 429. The page kept loading.
   - A throwaway pod couldn't connect to Restate, the simulators or the hub. From outside, the firewall allows only 22, 80 and 443. Testing whether a port opens can mislead: on some VPNs every port appears to, so check what answers.
   - The server used about 2.7 GiB: Redpanda 330 MiB, Dgraph 240 MiB, Restate 220 MiB.
8. ✅ **Docs.** README sections and the layout table.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Be the ERP.** Send an order to Restate with curl, using the request above, and watch it appear on the page. Send exactly the same request again and see that nothing new happens.
- **Read the recorded steps.** Find the order in Restate's page and match each step to the list above.
- **Order while the graph is off.** Scale Dgraph to zero, press the button, watch Restate retry, then scale it back up.
- **Run out of flour.** Lower the flour lot with a mutation and place an order. Set it back afterwards.
- **Follow one job in a circle:** button → Restate → hub → Mixer 1 → Redpanda → Restate → hub → graph → page.

## Things to know

- **The web app will be able to call any handler, not just start order.** The network policy limits it to a port, not a path. Restate can mark a handler private, but [that blocks Redpanda's messages as well as HTTP](https://docs.restate.dev/services/configuration), so it would cut off `Equipment/Update`. The web app already has full access to Dgraph, so this adds little. The browser never chooses the path.
- **The page takes the newest order to be the one whose ID sorts last** (found in step 5). The button's IDs start with the time, but a hand-written one such as `order-curl-1` sorts after all of them, so the page keeps showing it as newest. Fixed separately in [pull request #104](https://github.com/mattjustfyi/factory/pull/104).
- **Batch 1 still says *waiting* while Mixer 1 runs it.** The machine list shows the job. Stage 6 fixes the batch.
- **Orders pile up unfinished.** Before stage 6 goes live, reset the graph on AWS, or its queue will count every old order, including those from stage 2.
- **Deploying the hub while an order is being retried can break that order.** Restate replays its recorded steps against the new code, and if the steps have changed [the run keeps failing](https://docs.restate.dev/services/versioning). Start order normally takes moments, so `--force` stays for now. Check nothing is in progress before deploying. Stage 6 settles this properly.
- **A graph reset doesn't reset Restate** (found in step 6). For 24 hours, an order ID sent before the reset is still answered `PreviouslyAccepted` and writes nothing. Use a new ID when trying it by hand.
- **A simulator forgets its latest job when it restarts**, so a repeat after that would run again. A machine that restarts mid-job also never reports done; stage 11's stall check is what notices.
- **Retries last about an hour**, then Restate pauses the order until someone resumes it, as in stage 4.

## Out of scope for this stage

- Reacting to the mixer being done, the oven, and marking jobs, batches or orders as running or done (stage 6).
- The order queue and its limit of 3 (stage 6).
- Taking ingredients off stock (stage 6), and delivering more (later).
- Line 2 (stage 10) and sending jobs through a topic (stage 12).
