# Feature: observability

Dec 28, 2026 · detailed plan for observability in the [working plan](working-plan.md#features)

See what the data hub is doing, and when something breaks, find the step that failed, why it failed, and whether it recovered.

- ✅ **[Stage 1](#-stage-1-follow-an-order-and-find-what-broke)** sends traces and logs to Grafana, so you can follow an order through the hub.
- ✅ **[Stage 2](#-stage-2-dashboards-and-alerts)** adds metrics, a ready-made dashboard and alerts.
- **[Stage 3](#stage-3-let-others-see-it)** opens Grafana to anyone, read-only, so they can look without you sharing your screen.
- **[Additional ideas](#additional-ideas)** is everything else, in no fixed order.

Each stage is useful without the next, so this can stop after any of them.

## Why

Rhize's [platform page](https://rhize.com/platform/#ops) makes four promises for "When something breaks":

| Rhize says | Here today | Added by |
| --- | --- | --- |
| Logs, metrics and traces go out through OpenTelemetry | Text logs in each pod. No traces, and nothing collects metrics | Stages 1 and 2 |
| Ready-made dashboards | None | Stage 2 |
| Or send the same data to your own tools, and alert from there | No | Stage 1 makes it a setting. Stage 2 adds alerts |
| A failed workflow step keeps its context, and can be retried once the cause is fixed | Mostly there: Restate records each step's result and retries a failed step until it works. But you need `kubectl` to see it | Stage 1 shows which step failed and why. Retrying stays as it is ([idea](working-plan.md#additional-ideas)) |

[What Rhize's docs show](../research/rhize.md#everything-else) is narrower than its website: OpenTelemetry settings for traces, and Prometheus addresses for metrics. The [audit service page](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/audit-configuration/) has one OpenTelemetry setting: the address to send to.

**This isn't the [audit trail](working-plan.md#additional-ideas).** That would be a permanent record of who changed what in the graph, and why. This is short-lived data about how the software is running. The link above is about the audit service sending its own telemetry, like any other service. Dgraph's [audit log](feature-ai-chatbot.md#where-each-request-came-from), of who sent each request, is separate too.

## Words used here

- **OpenTelemetry:** an open standard for sending logs, metrics and traces, which most monitoring tools accept.
- **Trace:** the record of one piece of work, such as one workflow run. It's made of **spans**, one for each step, with its start, length and any error.
- **Collector:** receives telemetry and passes it on to wherever it's stored.
- **Tempo, Loki and Prometheus** store traces, logs and metrics. **Grafana** shows all three. Rhize [uses all four](../research/rhize.md#everything-else).

## How it fits together

```mermaid
flowchart LR
    W[Web app] -->|traces, logs, metrics| C
    H[Hub] -->|traces, logs, metrics| C
    R[Restate] -->|traces| C
    subgraph T[Telemetry pod]
        C[Collector] --> S[Tempo, Loki, Prometheus]
        S --> G[Grafana]
    end
    C -.->|stage 2: collects metrics from| M[Restate, Redpanda, Dgraph]
    C -.->|optional| O[Your own tools]
```

## Decisions

Decided (Matt, 2026-12-28):

- **One pod running Grafana's all-in-one image.** [grafana/otel-lgtm](https://github.com/grafana/docker-otel-lgtm) holds the collector, Tempo, Loki, Prometheus and Grafana: the tools Rhize uses, and one file to deploy. Grafana Labs says it's for development, demos and testing, which this is. The cost is memory: allow 2 GiB. The other choices were a pod for each tool, or Grafana Cloud. Services send to one address in every case, so changing later is a settings change.
- **Only Matt can open Grafana on AWS for now**, through the tunnel. Others should be able to later, as they may want to look outside a screen-shared interview ([stage 3](#stage-3-let-others-see-it)).
- **The text of chat questions stays out of the telemetry.** The graph queries Claude runs go in ([how](#how-it-works)).
- **Alerts show in Grafana only**, not by email or Slack.

## Decisions I've assumed

Say if any of these are wrong.

**What it covers**

- **One trace for each workflow run, not one for a whole order.** Rhize does [the same](https://docs.rhize.com/latest/how-to/bpmn/debug-workflows/). An order is over 100 short runs, and [two things break the chain](#a-trace-cant-follow-a-whole-order). Every span carries its order and job ID instead, so you can still find everything about one order.
- **The machine simulators send nothing.** They stand in for real machines, which wouldn't send traces. The hub's calls to them do appear, including failed ones.
- **Only the hub's and web app's logs go to Grafana.** Restate, Redpanda and Dgraph only write logs to their pods, so collecting them needs another tool ([idea](#additional-ideas)).
- **Dgraph's own traces stay off.** The hub's spans already show each query's time and errors. From its source, Dgraph doesn't seem to join a caller's trace, so its traces would be separate *(inferred)*.

**How it behaves**

- **The factory never waits for telemetry.** It's sent in the background and dropped if the pod is down.
- **Keep every trace, except the page's refreshes.** At this size there's no need to sample. The page asks for updates every 2 seconds, which would bury everything else.
- **Pods still write logs as they do now**, so `kubectl logs` works when Grafana doesn't.
- **About 7 days of data, on a volume.** Losing it doesn't matter.

**How it's built**

- **Spans are added in our own code, with the official Go libraries.** The alternative, eBPF, watches from outside the program, but needs privileges our pods don't allow, and wouldn't know about orders and jobs.
- **Dashboards and alerts are files in the repo**, so a new cluster gets them automatically.
- **It runs on kind and on AWS**, as part of the shared setup. The telemetry pod is never on the ingress in stages 1 and 2.

## ✅ Stage 1: follow an order, and find what broke

### Goal

Type an order's ID into Grafana and see every workflow run for it, each run's steps, and their logs. When a step fails, its trace shows which step, the error, and each retry.

**Done when:** with Dgraph stopped, you can find the failing step and its error in Grafana, then start Dgraph and see the same run finish, on kind and on AWS.

### What you'll see

- **An *Order* dashboard:** pick one of the latest orders, or enter an ID, to list its runs in time order, with failures marked, the errors, and its logs underneath.
- **A trace for each run.** For the order button: the web app's request, Restate receiving it, the hub's attempt, then each step (*received*, *read*, *write*) and the Dgraph queries inside it.
- **From a log line to its trace, and back.**
- **Chat questions:** each graph query Claude ran, how long it took and any error, but not what the person typed.

### How it works

- **A new package, `internal/telemetry/`**, sets everything up for both programs. It takes the address from the standard `OTEL_EXPORTER_OTLP_ENDPOINT` variable. Without it, nothing is sent, so tests and local runs don't change.
- **Order and job IDs are put on by one piece of code.** Each handler says which order or job it's about, and every span and log line made after that gets the ID. If a step fails before the hub knows the job, such as looking for a machine's next one, its span has no order.
- **Restate sends its own traces** once `RESTATE_TRACING_ENDPOINT` is set ([docs](https://docs.restate.dev/server/monitoring/tracing)). It continues the web app's trace, makes a span for each attempt, and passes the trace on to the hub.
- **One helper wraps each recorded step in a span.** Restate's docs have no tracing guide for Go. But the Go SDK we use already [reads the trace Restate passes on](https://github.com/restatedev/sdk-go/blob/v1.2.1/server/restate.go), so spans made inside a step join the right trace. A step that isn't run again on a retry makes no second span. The helper also logs a failed step, with its order.
- **Queries to Dgraph and calls to machines** each get a span. They're only made inside an existing trace, which keeps the page's refreshes out.
- **We make those spans ourselves, not with OpenTelemetry's HTTP library** (changed while building). The library would show a query Dgraph refused as a success, as Dgraph sends errors inside a normal answer, and a busy machine as a failure. It would also store visitors' IP addresses. Ours is one small function.
- **Spans never include Dgraph sign-ins' contents:** no passwords or tokens. The Dgraph user, and the source label each request already carries (such as `page-erp`), do go in.
- **Logs go to two places:** the pod's output, as now, and the collector. Go's `slog` can do both. Handler logs need to be passed the run's context, or they won't carry its trace ID.
- **Chat queries** go in the span for each query, without their variables. Claude's client library adds spans of its own (found while building), with the model, timing and tokens. It leaves out what's said, and we set that in code. The question, and the full query with its variables, are only written to the pod's own log, as now. Claude writes these queries, so one can still repeat something from the question, such as a lot's name.
- **Sending to your own tools** is a setting on the telemetry pod, which can pass everything on to a second address.

### A trace can't follow a whole order

Two things break the chain:

- **One-way sends.** When one workflow starts another without waiting, Restate begins a new trace and links it to the first ([docs](https://docs.restate.dev/server/monitoring/tracing)). Nearly all our workflows start this way.
- **Machine messages.** Redpanda messages can carry a trace ID in their headers, but Restate 1.8.2 doesn't pass on a message's own headers, or read a trace ID from them ([source](https://github.com/restatedev/restate/blob/v1.8.2/crates/ingress-kafka/src/builder.rs)). A real machine wouldn't send one anyway.

So the order and job IDs are what join it all up. A machine's message has its job ID, and the job ID starts with the order ID.

### Steps

1. ✅ **The telemetry pod and its network policy, on kind.** The policy lets the hub, web app and Restate send telemetry, and lets no pod open Grafana or the stores behind it. Check that from a pod with the web app's label. Also check the telemetry pod passes the restricted pod security level, set how long data is kept, and measure its memory. If it needs more than 2 GiB, talk to Matt about the other choices.
   - Its programs use 0.5 to 0.7 GB with orders running, and up to 1.6 GB counting disk cache, which is given back when needed. After 16 hours on kind, its programs still used about 0.6 GB, with a peak of 1.8 GiB counting disk cache.
   - It passes the restricted level as user 10001. Tempo also needs a folder of its own on the volume, `/var/tempo`, or it won't start.
2. ✅ **Restate's traces.** Add the setting to `deploy/restate/values.yaml`.
3. ✅ **The hub and web app:** the package, the step helper, and spans and logs with order and job IDs. Go tests for the helper, and for nothing being sent when no address is set.
4. ✅ **The *Order* dashboard**, as a file in `deploy/k8s/base/telemetry/dashboards/`.
5. ✅ **Break things on purpose**, on kind: Dgraph down, a machine down, and the telemetry pod itself down while an order runs.
   - Dgraph down: the order's trace shows the failed `read`, its error, and the retry that worked.
   - Mixer 1 down: the dashboard shows the call it didn't answer.
   - Telemetry pod down: the order finished at its normal speed, and the hub and Restate could both restart.
6. ✅ **Docs.** A script for opening Grafana (`scripts/grafana.sh`), and the README.
7. ✅ **On AWS**, deployed 2026-12-29 (images 1.0.71) with `scripts/aws-deploy.sh`, then `KUBE_CONTEXT=factory-aws scripts/restate-install.sh`. The second restarts Restate, so do it with no order running.
   - Dgraph stopped: the order's trace showed `read` failing three times because it couldn't reach Dgraph, then the same run working once Dgraph was back. The order finished.
   - Grafana can't be reached from a pod that isn't on the network policy's list, by the Service or the pod's own address, or from the internet.
   - Memory: the telemetry pod's programs used about 0.6 GB, and the whole server about 2.8 of its 7.6 GiB. Measured a few minutes after deploying.

### What Matt will test

- Place an order, copy its ID and open it in the *Order* dashboard. Open a few of its traces.
- Stop Dgraph, place an order and find out from Grafana alone what's wrong. Start Dgraph and watch the order finish.
- Stop Mixer 1 during an order, and find the failed call to it.
- Stop the telemetry pod and place an order. It should finish as normal.
- Ask the chat a question and find its trace. It should show the queries, but not your question.

### Things to know

- **Memory on AWS.** The server uses about 2.8 of its 7.6 GiB with everything running, the telemetry pod included. The limits of all pods together are more than the server has. That only matters if several reach their limit at once.
- **This image's Grafana has no login by default, and makes everyone an admin.** The network policy in step 1 keeps other pods out, and `kubectl port-forward` still gets Matt in. A login waits for [stage 3](#stage-3-let-others-see-it), when other people can reach it.
- **Deploying it** means replacing the hub, so check that no run is in progress first, as usual. Step names and their order must stay the same.

## ✅ Stage 2: dashboards and alerts

### Goal

One dashboard that answers "is the factory running well?", and alerts when it isn't.

**Done when:** the dashboard fills in by itself on a new cluster, and stopping a machine or Dgraph raises an alert that clears once it's back, on kind and on AWS.

### What it shows

- **The factory:** orders finished and waiting, jobs finished by machine, how long jobs take, and stuck jobs.
- **Workflows:** runs, failed attempts and time taken, for each workflow. Rhize's [dashboard templates](https://github.com/libremfg/rhize-templates/tree/main/dashboards) cover the same for its workflows.
- **Services:** whether each is up, Dgraph's query times, and memory.

### Alerts

- A workflow has been failing for over a minute.
- A job is stuck, or its machine isn't responding.
- Dgraph, Restate, Redpanda or the hub is down.

We found no alert rules in Rhize's docs, so these are our own.

### How it works

Changed while building, to need less code:

- **Workflow numbers come from the traces.** The telemetry image already counts every span, with errors and durations, so runs, failed steps and times need nothing added to the hub.
- **The hub reads orders and stuck jobs from the graph** every 15 seconds, so those numbers are right after a restart, and counts each finished job and its length inside the `completed` step, so a retry doesn't normally count it twice.
- **The hub and web app report their own memory**, which also shows they're up. Restate, Redpanda and Dgraph report theirs, so no pod needs access to the Kubernetes API.
- **The collector fetches only the memory figures** from Restate, Redpanda and Dgraph, and whether each answered. Their network policies let it in on that port only. Redpanda's is its admin port, which can also change its settings.
- **Restate's published dashboards weren't tried.** Ours covers the workflows.
- **The *Factory* dashboard is now Grafana's home page**, with a link to *Order*.

The alerts, in [alerts.yaml](../../deploy/k8s/base/telemetry/alerts.yaml):

| Alert | Fires when |
| --- | --- |
| A workflow is failing | A hub step or call has been failing for over a minute. A machine not answering a status check doesn't count, as that's a stuck job |
| A job is stuck | A job is marked stuck, or its machine didn't answer. A machine that stops with no job raises nothing |
| A service is down | Dgraph, Restate or Redpanda hasn't answered for 30 seconds |
| The hub is down | Nothing has arrived from the hub for a minute |

### Steps

1. ✅ **The hub and web app's metrics:** memory, orders, job problems and finished jobs.
2. ✅ **Collecting from the other services:** the collector settings and network policies.
3. ✅ **The *Factory* dashboard and the alerts.**
4. ✅ **Test on kind:** a new cluster fills in the dashboard; stopping a machine during an order, and Dgraph, each raise an alert that clears. Check the telemetry pod still starts and how much memory it uses.
   - Tested on the existing kind cluster, not a new one. Matt confirmed on 2026-12-29 that the stage is done.
   - Mixer 1 stopped during an order: *A job is stuck* fired after about a minute. Restarted, it had forgotten the job, so the alert stayed until *Send job again* was pressed, then cleared.
   - Dgraph, Restate, Redpanda and the hub stopped in turn: each raised its alert, which cleared once it was back.
   - The test found two faults, now fixed. With Dgraph down the hub sent no metrics at all, so it looked down too. An unanswered status check also raised *A workflow is failing*.
   - The telemetry pod's programs used about 0.6 GB.
5. ✅ **Docs.** The README.
6. ✅ **On AWS:** `scripts/aws-deploy.sh`, with no order running.
   - Restate's settings didn't change in this stage, so `scripts/restate-install.sh` wasn't needed.
   - The dashboard and four alerts loaded with nothing firing, and Dgraph, Restate, Redpanda, the hub and the web app were sending metrics. No alert has been set off on AWS yet.

### What Matt will test

- Place three orders and watch the dashboard.
- Stop Mixer 1 during an order, wait for the alert, start it again and see the alert clear. Then the same with Dgraph.

## Stage 3: let others see it

### Goal

Anyone can open Grafana from the public page, look at the dashboards, traces and logs in their own time, and change nothing.

**Done when:** on AWS, someone other than Matt can open the dashboard in their own browser and go from an order to its traces, and can't edit anything or reach any other service.

### What you'll see

- **Grafana at `/grafana` on the page's own address**, with no login.
- **Three ways in from the page:**
  - A button in the chat. Ask for more about an order, and the answer comes with a button that opens the *Order* dashboard at that order.
  - A *Trace* link beside each order, opening the same place. *(Claude's idea)*
  - One link to the *Factory* dashboard. *(Claude's idea)*
- **From the *Order* dashboard to a trace**, as a visitor.

### Decisions

Decided (Matt, 2026-12-29):

- **Open to anyone**, with no login. The other choices were a shared login, or one for each employer.
- **A path on the page**, not a subdomain, so there's no DNS record to add.
- **All three ways in** above.

This replaces stage 1's *only Matt can open Grafana on AWS*.

### How it works

- **Visitors are anonymous Viewers.** The image makes anonymous users admins by default ([source](https://github.com/grafana/docker-otel-lgtm/blob/main/docker/run-grafana.sh)), so set the role to Viewer, and turn off the login form, password sign-in over the API, snapshots and public dashboards.
- **No one can sign in as the built-in admin**, whose password is `admin` unless changed. Telling Grafana not to create it, or giving it a password, only works on a new database, and ours is probably already on the volume *(inferred)*. Deleting Grafana's database is fine, as dashboards and alerts come from files.
- **That makes Matt a Viewer too**, through `scripts/grafana.sh`. Changes are made to the files, as now.
- **Grafana serves under `/grafana`**, with its `root_url` and `serve_from_sub_path` [settings](https://grafana.com/tutorials/run-grafana-behind-a-proxy/), on kind as well, so both behave the same. The dashboards' own links and `scripts/grafana.sh` need checking under the new path.
- **The ingress sends `/grafana` to the telemetry pod**, and its network policy lets the ingress controller reach port 3000 only. The stores and the collector stay closed.
- **A rate limit on Grafana's queries**, shared by all visitors like the buttons' one, but high enough for a dashboard to load. The number is set while building, from how many requests each dashboard makes.
- **Viewers can't use Grafana's Explore page** ([roles](https://grafana.com/docs/grafana/latest/administration/roles-and-permissions/)), which is where a trace ID in a table opens today *(inferred)*. If so, the *Order* dashboard gets a trace panel of its own, and clicking a trace ID shows it there.
- **The web app builds every link**, from the order's ID and the time it was received, so the dashboard opens on the right time range. Its default is the last hour. The address of Grafana is a setting, and without it there are no links.
- **The chat button:** Claude gets a tool that takes an order's ID. The web app checks the order exists and builds the address, so Claude can't get it wrong. The chat shows only plain text today, so the button is new.
- **Orders older than 7 days get no link**, as their traces are gone.

### Things to know

- **Strangers can read everything Grafana stores**, not only what's on a dashboard, as a Viewer [can send any query](https://grafana.com/docs/grafana/latest/administration/data-source-management/) to a data source. That includes the graph queries Claude ran, which can repeat something from a question, such as a lot's name.
- **So the chat panel has to say so.** Its line about questions being sent to Anthropic and logged gets a mention that the queries are public.
- **The chat's traces hold the IDs of our Claude organisation and workspace.** The repo and page are public, so they're removed before storing, and what's already stored is deleted.
- **Heavy searches could slow the server.** The rate limit reduces this. The pod's 2 GiB limit means the worst case for memory is Grafana restarting, while orders carry on.
- **Deploying it** replaces the telemetry pod, web app and possibly the hub, so do it with no order running.

### Steps

1. **A read-only Grafana under `/grafana`, on kind.** First check what a Viewer can and can't do: open a trace, save or delete anything, sign in as admin, and delete stored data through Grafana's [data source proxy](https://grafana.com/docs/grafana/latest/developers/http_api/data_source/).
2. **What's stored.** Read the traces, logs and metrics as a visitor would, and remove the IDs above and anything else that shouldn't be public.
3. **The ingress, network policy and rate limit**, for AWS.
4. **The links:** beside each order, to the *Factory* dashboard, and the chat's button. Go tests for the address the web app builds and the chat's tool.
5. **Docs.** The README, and the comments in `telemetry.yaml`, `network-policy.yaml` and `scripts/grafana.sh` that say Grafana is never on the ingress.
6. **On AWS**, then check from outside: a visitor can read but not change anything, and no other port or service answers.

### What Matt will test

- Place an order, click its *Trace* link, and open one of its runs' traces.
- Ask the chat about that order and press the button.
- In a private window, try to edit and save a dashboard, and to sign in as `admin`.
- On AWS, open the page on your phone, away from your own network, and follow the link to the *Factory* dashboard.

## Additional ideas

- **Watch the [audit trail](feature-audit-trail.md)'s service and PostgreSQL too.** They landed while stage 2 was being built, so neither is on the dashboard or has an alert. *(Claude's idea)*
- **An alert for a machine that stops while it has no job.** Today nothing notices until it's sent one. *(Claude's idea)*
- **Ask the chatbot why something failed.** Give Claude a second tool that searches traces and logs, so "why is this order late?" can be answered with the cause as well as the graph's data. This could be the best demo of the lot.
- **Logs from Restate, Redpanda and Dgraph**, with Grafana Alloy reading them from the pods. Rhize [installs Alloy too](https://docs.rhize.com/latest/deploy/install/services/).
- **A debug switch that records each step's data** in its span. Rhize has [one](https://docs.rhize.com/latest/how-to/bpmn/debug-workflows/). Until then, Restate's own page shows what each step returned.
- **Save the trace ID with each change**, once there's an [audit trail](working-plan.md#additional-ideas), to go from a change to the run that made it.
- **Traces from an agent**, if one is ever split out from the machine simulators. Rhize's agent sends them.

## Checked for this plan

On 2026-12-28. Look the versions up again before building.

| What | Version | Notes |
| --- | --- | --- |
| `grafana/otel-lgtm` | 0.44.0 | Built for ARM and Intel. Runs as a non-root user on kind. About 900 MB to download |
| `go.opentelemetry.io/otel` | 1.48.0 | Restate's SDK already brings in 1.44.0 |
| `otlptracehttp`, `otlploghttp` (sending) | 1.48.0, 0.24.0 | |
| `otelslog` (logs) | 0.21.1 | Before 1.0, so it may change |
| Restate, and its Go SDK | 1.8.2, 1.2.1 | What we run now. Tried on kind: traces go from the web app through Restate to the hub's steps, as described above |
