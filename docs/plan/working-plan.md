# Factory working plan

Dec 16, 2026 · @Matt

## Goal and scope

A small, fake bread factory running on Kubernetes, with a mini version of Rhize in the middle. The point is hands-on practice with the parts Rhize is built on (Dgraph, Redpanda, Restate) and the way data and triggers move between them.

- **In scope:** two production lines, a graph model of the factory, machine simulators, a mini "agent", a mini "ISA-95 service" with rules, workflows in Restate, and a web page to start orders and watch progress.
- **Out of scope for now:** a real ERP, real machine protocols (OPC UA), quality checks, scrap and rework, and login.
- **Style:** choreography. No single workflow runs an order from start to finish. Each machine update triggers the next small step, and the plan lives in the graph.

## How to use this plan

This section is for whoever builds this, including an AI implementor.

- **A guide, not a spec.** Where the plan gives implementation details, treat them as a starting point, not a rule.
- **It will change.** Expect tweaks or bigger changes as things are learned or blockers come up. Update the plan when that happens.
- **Check the research.** [docs/research/](../research/) holds what we've learned about [Rhize](../research/rhize.md), [ISA-95](../research/isa-95.md) and [general factory practice](../research/industry.md). Use it to decide how to build things, and to refine or correct this plan. Some of it is still being filled in.
- **Raise what matters.** Suggest changes or ask questions when the work drifts away from how Rhize does things, or when a choice would make later stages harder. Skip nitpicks and easily reversed choices.
- **Matt learns by doing.** He wants a hands-on feel for the systems side: Restate, Redpanda, the graph and how the parts fit together. He doesn’t need to write the Go code, though he may read it to follow along. He tests each stage once it's built, rather than trying small parts along the way (since 28 December 2026).
- **Plan each stage before starting it.** Before each stage, write a more detailed plan for it, including what Matt will test at the end. Then build the whole stage in one go.
- **Working first, guardrails later.** Get something working that can be shown, then refine it.

## The factory

**Equipment:** two lines, each with one mixer and one oven.

| Line | Mixer | Oven |
| --- | --- | --- |
| Line 1 | Mixer 1 | Oven 1 |
| Line 2 | Mixer 2 | Oven 2 |

**Materials:** flour, water and yeast go in; dough is the in-between product; bread comes out.

**Recipe per loaf:** 500 g flour, 350 g water, 10 g yeast.

**Orders and batches:** an order of 1,000 loaves is split into 10 batches of 100. Each batch goes through one line: mix, then bake. Each step is its own job: a mix job on a mixer, then a bake job on an oven. A batch's progress, *waiting → mixing → mixed → baking → done*, is read from its two jobs.

**Lots:** each finished mix creates a dough lot, and each bake creates a bread lot. Each lot records what it was made from (flour, water and yeast lots go into a dough lot; a dough lot goes into a bread lot), so you can trace any loaf back to its ingredients.

**Machine state:** each machine has a *state* property (idle, running, done) and the job it's working on. This is what changes when a machine reports in, and what rules watch.

**In ISA-95 terms:** each line is a production line and each machine a work unit. Mixer and Oven are equipment classes, and rules are defined on the class so they apply to every mixer or oven. Flour, water, yeast, dough and bread are material definitions, and lots are material lots. The 1,000-loaf order is an operations request: what an ERP sends, saying what to make but not how. The factory turns it into work requests, one per batch. Each batch has two job orders, mix and bake, each sent to one machine and based on a work master (the template for that step, including the recipe). What actually ran for each job order (start, end, lots used and made) is a job response. Lot genealogy hangs off the job responses. [isa-95.md](../research/isa-95.md) explains these terms and how they fit together.

**Words used in this plan:** the plan uses everyday words. Code and the graph use the ISA-95 names.

| In this plan | ISA-95 name | Bakery example |
| --- | --- | --- |
| Order | Operations request | 1,000 loaves, from ERP |
| Batch | Work request | Batch 3: 100 loaves |
| Job (mix job, bake job) | Job order | Mix batch 3 on Mixer 1 |
| What a job actually did | Job response | Mixer 1 ran 10:02–10:05, used flour lot 1, made dough lot 7 |
| Recipe step | Work master | Mix dough: 500 g flour, 350 g water, 10 g yeast per loaf |
| Machine type | Equipment class | Mixer |
| Machine | Equipment (work unit) | Mixer 1 |
| Material | Material definition | Flour |
| Lot | Material lot | Flour lot 1 |

## Components and pods

Everything runs in one Kubernetes cluster, in one namespace: kind on your Mac for trying things, and k3s (a lightweight Kubernetes) on one AWS EC2 server for the public version at your subdomain. Only the web app is reachable from the internet.

| Component | What it is | Pods | Stands in for |
| --- | --- | --- | --- |
| **Dgraph** | The graph database: machines, materials, orders, batches, lots | 1 pod (Zero and Alpha containers) | RhizeDB |
| **Redpanda** | The message log that machine updates land on | 1 | Kafka / Redpanda |
| **Restate** | Runs workflows reliably and delivers messages to them | 1 | Restate |
| **Web app** (Go) | Page with the order button and the live view; reads Dgraph, starts orders through Restate | 1 | Admin UI or a customer app |
| **Mini ISA-95 service** (Go) | Takes each machine update, writes it to the graph, checks rules, starts workflows | 1 | ISA-95 service |
| **Workflows** (Go) | The handlers: start order, mixer done, oven done, complete order, stall check | 1 | Rhize’s BPMN workflows (drawn in its UI, run on Restate) |
| **Machine simulators** (Go) | One pod per machine (4). Gets "start job N", waits a few seconds, reports done. Also plays the agent's role by publishing straight to Redpanda | 4 | Real machine + agent |

Restate is installed from its public Helm chart. Dgraph and Redpanda run as single plain pods, because their charts default to multi-node clusters. Your own Go services start as plain Kubernetes files and become your own Helm chart later.

The mini ISA-95 service and the workflows can live in one Go program at first. Splitting them later is easy.

## How data flows and what triggers what

**Starting an order**

1. You press *Order 1,000 loaves* on the web page.
2. The web app asks Restate to run the **start order** workflow.
3. Start order writes the order and splits it into 10 *waiting* batches, each with a mix job and a bake job, then runs **start what's next** for each mixer, so each free one starts a waiting mix job.

All 20 jobs are created up front, as a real factory plans every step of an order at once, but a job being created isn't the same as it being sent to a machine. Each bake job stays *waiting* until its batch's dough lot exists and the oven on that line is free.

**A batch moving through a line**

1. A mixer simulator gets "start job batch-3-mix", waits, then publishes "Mixer 1: state = done, job batch-3-mix" to Redpanda. The job ID is the one it was given in the start command, echoed back the way a PLC would. The batch, order, line and materials are looked up in the graph.
2. Restate picks the message up from Redpanda and hands it to the **mini ISA-95 service**.
3. That service updates Mixer 1's state in the graph, then checks its rule list. The rule "mixer state changed to done" matches, so it starts the **mixer done** workflow.
4. Mixer done marks the mix job done and records what it did (its job response): the flour, water and yeast lots it used, at recipe amounts, and the dough lot it made. Then it runs **start what's next** for the mixer and for the line's oven.
5. The oven reports done the same way. The rule "oven state changed to done" starts **oven done**, which marks the bake job done (so the batch is *done*), records the job response with the dough lot used and the bread lot made, then runs **start what's next** for the oven.

The machine's message stays simple and machine-like: it says only that it's done and which job it was running. ISA-95 is how the data hub organises data, not how machines send it, so the mini ISA-95 service and the workflows build the job response from that message plus what the graph already knows: the recipe, the stock lots and the batch size. The dough and bread lot IDs come from the data hub, not the machine. Ingredients are taken off stock at recipe amounts when the mix is done, the simple method real systems call backflush.

**Start what's next for this machine**

One shared step, run at the end of start order, mixer done and oven done:

- For an oven: if it's free and a mixed batch from its line is waiting, send that batch's bake job.
- For a mixer: if it's free and a batch is waiting, send its mix job.

If a machine is busy, its next job just stays *waiting*: the queue of waiting work lives in the data hub, not in the machines. The next "done" from that machine runs this step again and picks the job up. A machine refusing a job because it's busy (the simulator's 409) means "leave it waiting", not an error.

*Optional:* a mixer doesn't start a new batch while a mixed batch is still waiting for its oven. Real bakeries avoid mixing far ahead of the oven, because dough keeps rising and can't wait long.

**Finishing**

1. Oven done checks whether every batch in the order is done. If so, it starts **complete order**.
2. Complete order marks the order complete (doing nothing if it's already complete) and logs "1,000 loaves done" where the ERP would hear it. Then it starts the next waiting order, if there is one.

**Safety nets**

- **One update at a time per machine.** Simulators key their Redpanda messages by equipment ID. Restate’s Kafka subscription uses that key as the virtual object key, so each machine’s updates are handled in order, one at a time.
- **One update at a time per order.** Both lines can finish batches at the same moment, so order-level updates go through a Restate virtual object keyed by order ID. Restate queues them so they never overlap.
- **One job picked at a time per machine.** **Start what's next** runs in a virtual object keyed by equipment ID, so two orders or messages arriving together can't both send a machine a job. It was keyed by order at first, but two orders would then have run at once ([why, and its limits](stage-6-one-line-runs-an-order.md#limits-of-the-machine-key)).
- **Safe to run twice.** Messages can arrive more than once, so every step checks before it acts (e.g. a mix job already marked done is left alone).
- **Stall check.** A timer looks for jobs that have been running too long and asks the machine what it's doing. If the machine has lost the job, the page shows it as *stuck*, with a button to send the job again (stage 6b). With no conductor, this is how you notice something got dropped.

**Direction summary**

- **Up** (machines → Rhize): simulator → Redpanda → Restate → mini ISA-95 service → graph → rule → workflow.
- **Down** (Rhize → machines): workflow (run by Restate, in the hub) → simulator (plain HTTP call) for now; a later stage moves this to a dispatch topic read by a SCADA-like simulator, so Rhize no longer talks to machines directly, simulating communication with SCADA rather than with the machines directly.
- **Reading:** web page → web app → Dgraph (polls every second or two).

## The first stages

All done. These are horizontal slices: each adds one layer and ends with something you can see.

### ✅ Stage 1a: the factory in a graph

Detailed plan: [stage-1a-factory-graph.md](stage-1a-factory-graph.md)

- ✅ Create a kind cluster on your Mac and run Dgraph as a single pod from the dgraph/standalone image, with a volume (one node, no replicas).
- ✅ Write the graph schema as a Dgraph GraphQL schema (posted to /admin/schema), using ISA-95 names: equipment, equipment classes, material definitions, material lots, work masters, operations requests, work requests, job orders and job responses.
- ✅ Load starting data: 2 lines, 4 machines, 5 materials, a starting stock lot each of flour, water and yeast, and the recipe as two work masters (mix dough, bake bread).
- **Done when:** you can query the factory locally through Dgraph’s GraphQL endpoint (curl or any GraphQL client).

### ✅ Stage 1b: live on AWS

Detailed plan: [stage-1b-live-on-aws.md](stage-1b-live-on-aws.md)

- ✅ One EC2 server (ARM, 8 GB memory) running k3s, a fixed IP, your subdomain pointing at it, HTTPS from Let’s Encrypt, and a placeholder page. Firewall open only for web traffic, plus SSH from your own IP.
- ✅ Set an AWS billing alert, in a separate AWS account for the factory.
- ✅ The AWS pieces are made with Terraform, HTTPS certificates come from cert-manager, and the server is stopped when not in use. The subdomain, region and anything else specific to you live in a settings file outside the repo folder, with the Terraform state next to it. Credentials stay outside the repo too; how each developer guards them is up to them.
- **Done when:** the placeholder page loads over HTTPS at your subdomain.

### ✅ Stage 1c: the graph on AWS

Detailed plan: [stage-1c-graph-on-aws.md](stage-1c-graph-on-aws.md)

- ✅ Deploy Dgraph to the k3s server: the AWS overlay includes the base, as the local one does. Same image, same 2 GB memory limit, volume on k3s's local-path storage.
- ✅ Load the schema and starting data with the existing `scripts/graph-load.sh`, through a port-forward over the SSH tunnel.
- ✅ **Security.** Dgraph has no login, and `/admin` can drop everything. It stays a ClusterIP service: never on the ingress, never a NodePort or LoadBalancer, and its ports (8080, 9080) stay closed in the AWS firewall. The only way in is `kubectl port-forward` over the SSH tunnel to the Kubernetes API. Check from outside the server that 8080 and 9080 don't answer, and that the public subdomain has no route to Dgraph.
- ✅ **Testing it's running.** With the port-forward open, Dgraph on AWS looks like the local one: run the example queries with curl, or point a GraphQL client (Altair, Insomnia or similar) at the forwarded `/graphql`. Use a different local port from the kind cluster's (e.g. 18080 for AWS, 8080 for local), so both can be open at once and it's clear which one you're talking to. The scripts already take `DGRAPH_URL`.
- ✅ Check the data survives the Dgraph pod restarting and the server rebooting, and how much memory Dgraph uses next to k3s.
- **Done when:** stage 1a's example queries return the factory from Dgraph on AWS through the tunnel, in curl and a GraphQL client, and Dgraph can't be reached from the internet.

### ✅ Stage 2: a page and an order button

Detailed plan: [stage-2-page-and-order-button.md](stage-2-page-and-order-button.md)

- ✅ A small Go web app in its own pod, deployed with a plain Kubernetes file.
- ✅ Push the image to a registry (GitHub Container Registry, built for arm64) so the k3s server on AWS can pull it. Locally, kind can load it directly.
- ✅ Lay the page out in three labelled sections: ERP at the top (order button and order status), Rhize in the centre (machines, orders and batches), and shop floor and logs at the side or bottom. Keep the ERP section’s code separate from the rest, so it could move into its own app later.
- ✅ The page shows the machines and any orders with their batches as a simple list. Every second or two, the page asks the web app for the latest data; the web app gets it from Dgraph with a GraphQL query and sends it back as plain JSON. The web app does nothing in between.
- ✅ An *Order 1,000 loaves* button writes the order and 10 waiting batches, each with its mix and bake jobs, straight to Dgraph. No Restate yet.
- ✅ No *Reset* button: each press adds a new order, the page shows the newest one, and earlier orders stay as history, as in a real factory.
- ✅ A rate limit on the order button on the public site: 10 orders a minute, burst 10, for everyone together, so a script can't fill the server's disk.
- **Done when:** pressing the button makes the order and its 10 batches appear on the page.

### ✅ Stage 3: machines that talk

Detailed plan: [stage-3-machines-that-talk.md](stage-3-machines-that-talk.md)

- ✅ Run Redpanda as a single pod in dev-container mode (one broker, no TLS, 1 GB memory allowed; about 180 MiB used at rest).
- ✅ Four simulator pods. Each has a "start job" endpoint: it waits 5 seconds, then publishes a state message to Redpanda.
- ✅ Trigger them by hand (curl) for now.
- **Done when:** you see the messages arrive in Redpanda Console or with `rpk topic consume`.

### ✅ Stage 4: Restate connects the two halves

Detailed plan: [stage-4-restate-connects-the-halves.md](stage-4-restate-connects-the-halves.md)

- ✅ Run Restate as a single pod from its Helm chart, with its memory cut down to fit the server.
- ✅ A new Go program, the hub, holding the mini ISA-95 service. Restate takes each machine update from Redpanda and hands it to the service, one at a time per machine, and the service sets that machine's readings in the graph.
- ✅ Keep the step that works out which machine and which reading a message is about in one place in the code, so stage 13 can swap it for a lookup of the machine's own tag names without touching the rest.
- ✅ **Security.** Restate has no login, so it stays off the ingress, like Dgraph and Redpanda. Add Restate to Redpanda's network policy (stage 3 lets in only named pods), or its connections hang until they time out, with no error saying they were blocked. Only Restate can reach the hub.
- ✅ Check nothing is lost or stuck when the graph, the hub or Restate goes down for a moment, or when a message is bad.
- **Done when:** starting a job by hand on any simulator turns that machine to *running* and then *done* on the page, on kind and on AWS, and updates sent while the graph is down arrive once it's back.

### ✅ Stage 5: start order moves into Restate

Detailed plan: [stage-5-start-order-in-restate.md](stage-5-start-order-in-restate.md)

- ✅ The ERP section's button sends the order to Restate, the way an outside ERP would, not through a shortcut inside the web app. Add the web app to Restate's network policy.
- ✅ Start order, a new handler in the hub, splits the order into batches and jobs. This comes before the workflows that react to machines, because in a real factory the ERP sends only the order and the data hub does the splitting, and so stage 6's end-to-end run starts from the real order flow rather than a temporary starter.
- ✅ If there isn't enough stock for the whole order, start order holds it as *waiting for materials* instead of splitting it. The starting stock is enough for 1,000 orders, and a graph reset refills it; a button in the ERP section to deliver more can come later.
- ✅ Otherwise, start order hands Line 1's mixer its first mix job, so the mixer's reports reach the graph through stage 4. Just before sending a job, fill in its `equipment` field (empty until then), so a job that's been sent but not yet reported as running can't be sent again.
- ✅ Add the hub to the machine simulators' network policy, since it's the hub's code that calls them, not Restate.
- ✅ Check nothing is lost or doubled when the graph, the hub, Restate or the mixer goes down while an order is starting.
- **Done when:** pressing the button makes the order and its batches appear and Mixer 1 runs the first mix job with nobody using curl, on kind and on AWS, and an order placed while the graph is down appears once it's back.

### ✅ Stage 6: one line runs a whole order

Detailed plan: [stage-6-one-line-runs-an-order.md](stage-6-one-line-runs-an-order.md)

- ✅ A rule list for each machine type, checked on every machine update. Rules compare each reading's old and new value, and count a new job as a change even if the state is the same: if a *running* message is lost, the machine goes from *done* to *done* on the next job, and a rule watching only the state would miss it and stop the line.
- ✅ A rule for a machine starting to run, which marks its job as running. Without it, a batch on the page would jump from *waiting* to *mixed*.
- ✅ The mixer done and oven done workflows: record what the job did, make its lot and take ingredients off stock.
- ✅ Start what's next. It has no separate queue to read: it asks the graph for the current order's first waiting job that hasn't been sent, in batch order, and for an oven only one whose batch is mixed.
- ✅ Complete order, which starts the next waiting order. The data hub holds a new order as waiting until the one before it is done.
- ✅ At most 3 orders wait at once; past that the button is refused with "queue full". One line takes about a minute per order and the public button allows 10 a minute, so without a cap the queue could grow without end.
- ✅ Before a new version of the hub is deployed, check that no run is in progress, then replace the code. If a workflow's code changes during a run, the run can stop matching the steps Restate recorded for it, and fail. In practice both versions would run side by side until the old one has no runs left ([why we don't](stage-6-one-line-runs-an-order.md#deploying-the-hub-in-practice), and [Rhize's guide](https://docs.rhize.com/latest/deploy/maintain/manage-workflow-versions/)).
- ✅ Reset the graph on AWS before this goes live: orders from earlier stages never finish, so they would fill the queue.
- **Done when:** one press of the button takes an order from *waiting* to *completed* on Line 1 with nobody touching it, on kind and on AWS, and a second order waits its turn.

### ✅ Stage 6b: notice a stuck machine and restart it

Detailed plan: [stage-6b-stuck-machine.md](stage-6b-stuck-machine.md)

Was stage 11. It moved here because, from stage 6, one job that never finishes stops the line, fills the queue and blocks the public button.

- ✅ A timer in Restate notices when a job hasn't finished long after it was sent, such as 30 seconds for a 5-second job. It asks the machine what it's doing, and keeps checking until the job is finished, since a machine can come back and then lose the job.
- ✅ The page says what the hub found: *taking longer than expected* (still running), *stuck* (the machine has lost the job) or *not responding* (no answer). In a factory, workers would want to know there's a problem.
- ✅ A *Send job again* button appears for a stuck job, in the shop floor section. The hub sends the machine the same job. Nothing is sent again by itself, so a person always decides.
- ✅ The button can be public. It shows only when a job is stuck, and a machine already running that job ignores the repeat. Its address gets a rate limit and does nothing unless a job is stuck, since a script can call it without the button.
- ✅ **If only the *done* message was lost,** the machine says so when asked, and the hub records the job as finished. No button needed.
- ✅ **If the machine is down,** the button can't help until it's back. Neither the check nor the button can wait in that machine's own queue in Restate, or they would be stuck behind the send that's being retried.
- ✅ **Kept apart from the rest of the hub.** A stuck machine isn't usually the data hub's problem to solve, so this is a small add-on with its own code and its own Restate object.
- ✅ Restate never gives up on a machine that's down. By default it would pause the call after about an hour, and someone would have to resume it by hand.
- ✅ The timer is a call scheduled for later, not a handler that sleeps. The check before a hub deploy already ignores scheduled calls, but a sleeping handler would block every deploy.
- ✅ **Simplified:** the job runs again as if nothing was wasted. Real workers might have to throw away half-mixed dough, but scrap is out of scope.
- **Done when:** restarting Mixer 1 during a job shows it as stuck on the page, and pressing the button gets the order finished, on kind and on AWS.

## Features

From here on there's no fixed order. Matt decides what to build next as he goes, and each feature gets its own plan.

### ✅ AI chatbot, stage 1: ask the factory anything

Detailed plan: [feature-ai-chatbot.md](feature-ai-chatbot.md)

- A chat panel on the page. Claude answers questions by writing its own GraphQL queries, and can change the graph too.
- No limits or permissions yet: get it working first.
- **Done when:** the example questions in the plan get right answers on the page, on kind and on AWS.

### ✅ AI chatbot, stage 2: permissions

Detailed plan: [feature-ai-chatbot.md](feature-ai-chatbot.md#-stage-2-permissions)

- ✅ Switch between Viewer and Supervisor in the chat. Viewers can't change anything, and supervisors can change stock lots only.
- ✅ Dgraph does the refusing, using its own users and groups, so the hub and web app sign in to it too.
- ✅ Dgraph records which user made each request, and where it came from, ready for an audit log later.
- **Done when:** the same request is refused for a viewer and works for a supervisor, and an order still runs from start to finish, on kind and on AWS.

### Factory view

Detailed plan: [feature-factory-view.md](feature-factory-view.md)

Shows how a custom frontend can be built on top of Rhize, for viewing and managing factory operations: a live drawing of the factory (was stage 9).

- ✅ **Stage 1: tabs.** Additional work, to keep the app's different purposes separate. The existing content, including the chatbot, goes in one tab and the factory view in a second. Merged first, so other features can use them. **Done when:** the page has working tabs, on kind and on AWS.
- ✅ **Stage 2: the factory view.** Batches moving through the line, machine problems, ingredients left and tracing. **Done when:** you can follow an order from waiting to finished on the drawing, and trace any of its batches, on kind and on AWS.
- ✅ **Stage 3: a clearer layout.** Orders first, then ingredients, the drawing and genealogy, with ISA-95 terms, and tracing forwards from an ingredient lot. **Done when:** the page reads from top to bottom in the order things happen, on kind and on AWS.

### Factory floor

Detailed plan: [feature-factory-floor.md](feature-factory-floor.md)

A live drawing of the simulated factory floor, read from the machines directly and not through the data hub, with buttons that make things go wrong. The [detailed plan](feature-factory-floor.md#where-the-ideas-came-from) says which ideas are Matt's and which are Claude's.

- ✅ **Stage 1: see the floor.** **Done when:** an order can be watched running on the floor, and the floor still updates with Dgraph stopped, on kind and on AWS.
- **Stage 2: break things.** **Done when:** restarting, powering off, jamming and unplugging a machine each show up in the data hub, and the factory recovers, on kind and on AWS.

### Observability

Detailed plan: [feature-observability.md](feature-observability.md).

See what the data hub is doing, and find out what failed and why, with OpenTelemetry and Grafana, mirroring Rhize (was stage 14).

- ✅ **Stage 1: follow an order, and find what broke.** Traces and logs from the hub, web app and Restate, in Grafana. **Done when:** with Dgraph stopped, you can find the failing step and its error in Grafana, then start Dgraph and see the same run finish, on kind and on AWS.
- ✅ **Stage 2: dashboards and alerts.** **Done when:** the dashboard fills in by itself on a new cluster, and stopping a machine or Dgraph raises an alert that clears once it's back, on kind and on AWS.
- **[Stage 3](feature-observability.md#stage-3-let-others-see-it): let others see it.** Grafana open to anyone, read-only, with links to it from the page and the chat. **Done when:** on AWS, someone other than Matt can open the dashboard in their own browser and go from an order to its traces, and can't edit anything or reach any other service.

### Audit trail

Detailed plan: [feature-audit-trail.md](feature-audit-trail.md)

A permanent record of every change to the graph: what changed, when, who or what changed it, and why. Built from Dgraph's change events, as Rhize's is.

- ✅ **Stage 1: the history of anything.** Pick an order, batch, lot or machine and see everything that happened to it, on a new *Audit* tab. **Done when:** the tab shows why a batch was late and who added a flour lot, nothing is missing after the audit service has been stopped for a while, and its database user can't change or delete a record, on kind and on AWS.
- **[Stage 2: ask the chatbot what happened](feature-audit-trail.md#stage-2-ask-the-chatbot-what-happened).** The chatbot writes its own SQL to read the audit trail, as a database user that can only read. **Done when:** questions like "why did this order take longer?" get right answers in the chat, on kind and on AWS.

## Additional ideas

Not planned, and in no particular order. Matt picks from these, or from new ideas, as he goes.

Some were once numbered stages. Older plans still use those numbers, so they're given here. Stage 11 became [stage 6b](#-stage-6b-notice-a-stuck-machine-and-restart-it), stage 9 the [factory view](#factory-view), and stage 14 [observability](#observability). The audit trail, once an idea here, is now [a feature](#audit-trail).

- **Activity feed on the page** (was stage 7), showing what happens behind the scenes. Dgraph’s change tracking (CDC, free from Dgraph v25) sends every database change to a Redpanda topic. Simulators, workflows and the web app send short log messages to a separate log topic, which Restate doesn’t read. Database reads go through one shared function that logs them, skipping the page’s own refreshes. The web app streams both topics into a scrolling list on the page, filterable by batch or source. Alpha takes the CDC setting as an env var on its container (`DGRAPH_ALPHA_CDC`). Add Dgraph, the web app and anything else that sends log messages to Redpanda's network policy. The web app is the one public pod, so let it reach only the Kafka port (9092), not the admin API (9644). A network policy can't limit it to reading, though: keeping it from writing or deleting topics would need Redpanda's logins and permissions.
- **Trace a loaf** (was stage 7b). The [factory view](feature-factory-view.md) covers the first direction, from bread back to flour, and its [stage 3](feature-factory-view.md#-stage-3-a-clearer-layout) adds the second. Pick a bread lot on the page and see which flour, water and yeast lots went into it, or pick a flour lot and see every bread lot it ended up in, as a recall would need. Stage 6 has an example query for the first direction, so this mostly adds the second and the page. Optional: link lots to each other directly, as [Rhize's genealogy guide](../research/isa-95.md#materials) does, instead of only through job responses. This makes the queries shorter, but every finished mix and bake has to write the link too.
- **Who can press the buttons on the public site** (was stage 8). Until then the page and its buttons are open to anyone with the link, with no limits, since the data is throwaway. Kept out of the earlier stages so it doesn't complicate them, and kept simple, since the data hub isn't multitenant: no per-visitor orders, rate limits or caps. Ideas from the [decision log](../decisions.md): a username and password for each employer; or, once someone starts an order, everyone waits for it to finish; or only the first person on the page can press buttons, everyone else gets a read-only view until that person leaves or goes idle (client-side only is fine). Options researched in [pull request #48](https://github.com/mattjustfyi/factory/pull/48).
- **Second line switched on** (was stage 10), making sure two mixers can't claim the same batch or overwrite each other's stock amounts ([why](stage-6-one-line-runs-an-order.md#limits-of-the-machine-key)); virtual object per order; complete order made safe to run twice.
- **Dispatch through a topic** (was stage 12), to a control system like SCADA rather than to the machines directly. The topic is our own choice: we found no documented example of Rhize sending a full job, only of workflows writing values or calling methods through its agent, reached through Restate ([research](../research/rhize.md#not-known)). Compare the two when planning this stage. As planned now, workflows publish work directives to a Redpanda topic, and a SCADA-like simulator for each line consumes them and starts its machines. The SCADA-like simulator runs the jobs it's sent; the queue of waiting work stays in the data hub. It replaces workflows calling the machine simulators over HTTP. Add the SCADA-like simulators to Redpanda's network policy and let them reach the machine simulators, and remove the hub's access to the machine simulators once nothing calls them over HTTP. That includes stage 6b's check, which asks a machine what it's doing.
- **Data source bindings** (was stage 13): machines report in their own tag names and values, and the graph says how to translate them. New graph types for data sources (a controller or server) and their tags, and a binding from each machine's reading to the tag it comes from, with an optional value conversion (codes like `6` → `running`, units, scaling). The mini ISA-95 service looks up the binding instead of trusting the incoming name. One simulator switches to raw tags to prove it, and adding a new mixer with different tags needs only data, no code. The raw tags use [PackML](../research/industry.md#packml), a real standard for machine states: `Status/StateCurrent` is `4` for idle, `6` for running and `17` for done. Only those three states, and not Rhize's own PackML simulator, which would need an MQTT broker. The job ID gets a tag of our own, such as `JobOrder`, as we found none for a text ID. Rhize's bindings [work much the same way](../research/rhize.md#isa-95-service): a property, a topic and an optional expression to convert the value.
- **Retry a failed workflow step from the page.** Rhize's [platform page](https://rhize.com/platform/#ops) says a failed workflow step keeps its full context, so your team can see what happened and retry it once the cause is fixed. Its docs describe only [automatic retries](https://docs.rhize.com/latest/deploy/maintain/bpmn-nodes/); we found nothing on retrying by hand. Most of this works here already: Restate records each step's result and retries a failing step by itself, at most a minute apart, until it works. [Observability](feature-observability.md) will show which step failed and why. *Send job again* (stage 6b) is different: it's for a machine that lost its job. What's missing is a *Retry now* button, which would only save up to a minute's wait. It would use Restate's [resume](https://docs.restate.dev/services/invocation/managing-invocations), which doesn't repeat finished steps. The public web app shouldn't reach Restate's admin port to do it, as that port can also cancel any work, so it needs a safer route.
- **Extras** (was stage 15): QuestDB for oven temperatures, a separate fake ERP, crash a pod mid-order to watch Restate recover.
- **ArgoCD.** Deploy the factory from Git with ArgoCD instead of running `helm` by hand. ArgoCD runs in the cluster, watches a Git repository and applies the Helm charts itself whenever the settings change. The data hub's deployment wizard marks ArgoCD as its preferred way to deploy, though its main install docs use plain Helm. Fits after the Go services become a Helm chart.
- **One message per reading.** Machines send each reading that changes as its own message (`mixer-1: state = done`, then separately `mixer-1: jobOrder = batch-3-mix`), instead of one message listing everything that changed at once (stage 3's choice). This is closer to a real factory: a PLC holds its values in tags, and the program watching it usually reports each tag as it changes, one at a time, with nothing grouping them into moments. It's more work to build and to follow, though. A "done" arrives without the job it belongs to, so the mini ISA-95 service has to remember the machine's latest job from an earlier message and cope with the two arriving in either order, or one going missing. Reading the log by eye also takes several messages to piece together one moment. Fits best alongside or after data source bindings (stage 13), which already changes how machines report in.
- **Switching over from a separate MES.** Simulate a factory moving from its own MES to the data hub, one function or line at a time, as real migrations do. A fake MES service with its own small database and its own event format (not ISA-95) runs orders, while the data hub copies its records into the graph. Each function (order management, tracking and lots, stock) gets an owner, MES or data hub, stored in the graph, optionally per line, so Line 1 can stay on the MES while Line 2 moves. When the MES owns a function, the data hub's rules for it are off and an import handler copies the MES's records into the graph instead. It builds on three seams: the dispatch topic from stage 12, so the floor can't tell who sent a job; topics that both systems read, with the MES's events translated like stage 13's tags; and the rule list as the on/off point. A change of owner takes effect from the next order, never mid-order. Start with "shadow mode": the data hub works out what it would dispatch while the fake MES actually does it, and the page shows where they differ. Fits after stage 13. To keep this possible cheaply, keep the order flow workflows apart from the code that takes messages in and writes the graph, send all dispatch through one function, and keep rules as data.
- **Simulate common factory problems.** Add ways to make things go wrong on purpose, then see how the data hub and the page cope. Restarting a machine or taking it down can be tried already (stage 6b). Most of the rest need a way to fail or scrap a batch first, which is out of scope for now. For example:
  - **Mixer:** the wrong amount of water or a forgotten yeast, noticed only after baking; a stop mid-mix that leaves half-mixed dough to rescue or throw away; lumps from a worn mixer.
  - **Oven:** a stop that leaves mixed dough waiting until it over-rises; a failed heating element or bad sensor that gives raw or burnt loaves while the oven still reports *done*; a stop mid-bake, where the batch can't simply run again.
  - **Materials:** a supplier recalls a flour lot, and every loaf made from it has to be found (stage 7b); spills and over-pouring mean the graph shows more stock than there is; yeast spoils if kept warm, and old lots should be used first or thrown out; stock runs out partway through an order, where today the job still makes a full lot.
- **Count stock that's already promised.** When start order checks for enough stock, subtract what unfinished orders still need, instead of only counting what's in the lots now (stage 5's choice). This is more realistic: otherwise two orders can both count the same flour, and the second runs short partway through. It would rarely matter while the starting stock covers 1,000 orders. Fits after stage 6, once finished mixes take ingredients off stock.
- **Let the flour run out, and hint that the chat can add more.** Start with much less flour, so it runs out after a few orders instead of 1,000. The page then hints that you can ask the chatbot for more, which helps people discover the chat. Only a supervisor can add stock, so it shows off the [Viewer and Supervisor switch](feature-ai-chatbot.md#-stage-2-permissions) too. An order that's *waiting for materials* stays that way for now, even once there's more flour, so either adding stock has to release it, or the hint should say to order again.
- **Flour watch in the chatbot.** A standing subscription in the chat, not a button press: it watches the stock and notices when flour is running low. It then pops up on the page asking whether to add more and, if so, how much, perhaps with suggested amounts. Only a supervisor can add stock, so it uses the [Viewer and Supervisor switch](feature-ai-chatbot.md#-stage-2-permissions) too.
- **Send orders through the GraphQL API.** For now we take a shortcut: the web app reads from Dgraph's GraphQL API but sends new orders straight to Restate over HTTP (stage 5's choice). In Rhize's [architecture diagram](https://rhize.com/platform/) a custom frontend talks only to the GraphQL API, and an app starts a workflow with a [GraphQL call](../research/rhize.md#workflow-service) such as `createAndRunBpmn`. To match that, the web app would send a GraphQL mutation, and the API would pass the order to Restate. Dgraph can probably do this with a custom mutation that makes an HTTP call (not checked). Apps would then have one way in, and the web app would no longer need access to Restate. The same goes for any later button that calls Restate, such as stage 6b's *Send job again*. The catch is that orders can currently be placed while the graph is down, because Restate keeps them until it's back. Through Dgraph's API they would fail instead.
- **Narrow who can reach Dgraph.** Any pod in the factory's namespace can connect to it, and its admin address accepts any source. Dgraph now asks for a sign-in, so this is a second layer. Let in only the hub and the web app, and limit the admin address too. Check first that signing in still works, as our services sign in through that address.
- **HSTS on the ingress.** A Traefik `headers` middleware with `stsSeconds`, next to `redirect-https`, so browsers refuse plain HTTP for the subdomain. Left out while the setup still changes a lot: once a browser has seen HSTS it gives no way past a certificate warning, so a `--staging` certificate or a failed renewal would lock you out of the site until the browser's HSTS entry is cleared or expires. It protects little for now, since HTTP already redirects to HTTPS and the site has no logins or cookies. When added, start with a short `stsSeconds` and leave out `includeSubDomains`.
- **Recipe versions with approval.** Changing a recipe makes a new version instead of overwriting the old one, and each job keeps the version it was created with, so past jobs still show what they really used. Today nothing is versioned, so a recipe change would also change what past jobs appear to have used. A version moves through Rhize's [states](../research/rhize.md#governance) (draft, for review, approved, active, deprecated) and can't be edited once approved. New orders use the active version. To see it working, approve and activate a new recipe mid-order: that order's jobs keep the old version, and the next order uses the new one. Rhize has the versions and states, but we found nothing on who may approve one, so the *Approve* button would be our own design. On the public site it needs stage 8's limits first. Fits after stage 6. Adding just the version and the job's link to it before then would be cheaper, as there would be fewer old jobs without one.
- **Machines that vary in speed.** Right now every mix or bake takes the same time, so the data never looks like a real factory. Instead, some runs take longer than normal, but none are faster than the normal time, so it stays the best case. Keep the spread small and steady enough that a few orders show a pattern, rather than pure noise. The random choices should come from a seed the run can be replayed with, so the same test can be run again (*Claude's suggestion*).
- **Machines that wear down and break.** A machine can slow down over time: each run takes a little longer than the last, so the times trend upwards and someone running a few orders can see it happen. At least one machine breaks down after a couple of runs and stops until it's fixed. A breakdown looks like a stuck machine, so [stage 6b](#-stage-6b-notice-a-stuck-machine-and-restart-it)'s check would notice it, but restarting won't help. A *Repair* action would bring the machine back, and could sit beside each machine on the [factory floor](feature-factory-floor.md). Repair also resets the slowdown, so the times trend down again. (*The repair action and the reset are Claude's suggestions.*)
