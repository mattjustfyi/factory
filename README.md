# Factory

A small, fake bread factory running on Kubernetes, with a mini manufacturing data hub in the middle. It's a hands-on way to learn the parts such a hub is built on (Dgraph, Redpanda, Restate) and how data and triggers move between them.

The goals, architecture and staged build plan are in [docs/plan/working-plan.md](docs/plan/working-plan.md).

So far the factory is a graph, a page and four machines that report into it: Dgraph, with an ISA-95-style GraphQL schema and the factory's starting data (two lines, four machines, materials, stock and the bread recipe), a small Go web app that shows the machines and orders and has an *Order 1,000 loaves* button, Redpanda, four machine simulators that publish their state to it, and Restate, which runs the data hub's Go program. The button sends an order to Restate, and the hub checks the stock, splits the order into batches and jobs, and sends the first mix job to Line 1's mixer. Restate also hands each machine message to the hub to record in the graph, so the page shows what the machines are doing. As jobs finish, the hub records what they made and used and sends the next ones, until Line 1 has made the whole order. If a job doesn't finish, the hub asks its machine what it's doing and the page says what it found, with a button to send a lost job again. A chat panel on the page [answers questions about the factory](#asking-the-factory), with Claude querying the graph. An [*Audit* tab](#the-audit-trail) lists every change to the graph, with who made it and why. [Grafana](#seeing-what-the-hub-is-doing) shows whether the factory is running well, raises alerts when it isn't, and shows what happened to each order, step by step. All run in a local kind cluster, and on a server on AWS running k3s, where the page is served over HTTPS at your own subdomain. On AWS, only the page is public: Dgraph, Redpanda, Restate, PostgreSQL and Grafana are reachable only through an SSH tunnel.

## Running it locally

You need Docker, [kind](https://kind.sigs.k8s.io/), kubectl, [Helm](https://helm.sh/) (for Restate), curl and jq.

Each Claude session, or you, can have a cluster of its own, with the whole factory in it. This sets up a free one from your checkout, loads the graph and prints its name:

```bash
scripts/cluster.sh claim "what it's for"
```

It takes a few minutes, longer the first time. There can be three at once, `cluster-1` to `cluster-3`. If they're all in use, or less than 3 GB of memory is available, it stops and shows who has them. Set `FACTORY_MAX_CLUSTERS` or `FACTORY_MIN_MEMORY_GB` to change either limit.

For more than one at a time, raise Linux's inotify limits once, or a second cluster's node doesn't start ([why](https://kind.sigs.k8s.io/docs/user/known-issues/#pod-errors-due-to-too-many-open-files)):

```bash
printf 'fs.inotify.max_user_instances=512\nfs.inotify.max_user_watches=524288\n' | sudo tee /etc/sysctl.d/99-kind.conf && sudo sysctl --system
```

Everything you'd open is already on this machine, with nothing to forward. Each app has the same port in every cluster, on the cluster's own name, such as `http://cluster-2:8081`:

| | Port |
| --- | --- |
| The page | 8081 |
| Dgraph | 8080 |
| Restate's admin page | 9070 |
| Restate, for sending calls | 8085 |
| `mixer-1` | 8083 |
| Grafana | 3000 |
| Redpanda Console | 8082 |

For the names to work, add them to `/etc/hosts` once:

```bash
printf '127.0.0.%s cluster-%s\n' 1 1 2 2 3 3 | sudo tee -a /etc/hosts
```

Without that, use the addresses: `127.0.0.1` for `cluster-1`, `127.0.0.2` for `cluster-2` and so on. Only this machine can reach them, but several have no login, so any user or program on it can use them: don't run clusters on a shared machine. This works on Linux; macOS needs each address after `127.0.0.1` added first.

Grafana and Redpanda Console are off, to save memory. To start them, now or later, add `--with grafana`, `--with console` or `--with grafana,console`.

See the clusters, which session has each and when it was last active:

```bash
scripts/cluster.sh list
```

Delete one, and everything in it, when you're done:

```bash
scripts/cluster.sh release cluster-1
```

A cluster that another session claimed needs `--force` too.

**Choosing the cluster.** In a Claude session, the scripts use the cluster that session claimed. In your own terminal, say which:

```bash
export KIND_CLUSTER=cluster-1 KUBE_CONTEXT=kind-cluster-1
```

Claiming a cluster doesn't make it kubectl's default, so a plain `kubectl` in this README needs `--context kind-cluster-1` added, or this first:

```bash
kubectl config use-context kind-cluster-1
```

The commands below are for `cluster-1`. For another, change the name.

## Querying the graph

Dgraph refuses anything without a sign-in, so get a token first. This signs in as `groot`, Dgraph's admin, and keeps the token in `TOKEN` for the curl commands in this README. It lasts 6 hours, and only in this terminal:

```bash
source scripts/graph-login.sh && graph_target kind && graph_login
```

If it can't sign in, it closes the shell it's run in, so use a spare terminal. It also sets `DGRAPH_URL`, so open another one for AWS.

The GraphQL endpoint is `http://cluster-1:8080/graphql`. Point any GraphQL client (Altair, Insomnia or similar) at it, with the token in an `X-Dgraph-AccessToken` header, or use curl. The example queries in [graph/queries/](graph/queries/) show the factory layout, one machine, materials and stock, the recipe, [what a bread lot was made from](#following-an-order) and [jobs that haven't finished](#restarting-a-stuck-job). To run one with curl:

```bash
jq -Rs '{query: .}' graph/queries/factory-layout.graphql | curl -sS -H "X-Dgraph-AccessToken: $TOKEN" -H 'Content-Type: application/json' --data-binary @- http://cluster-1:8080/graphql | jq
```

### Who can do what in the graph

Dgraph has a user for each part of the factory, and refuses what that user's group isn't allowed to do:

| User | Used by | Can do |
| --- | --- | --- |
| `chat-viewer` | [The chat](#asking-the-factory), as Viewer | Read everything |
| `chat-supervisor` | The chat, as Supervisor | Read everything, and add or change stock lots |
| `page-state`, `page-erp`, `page-floor` | The refreshes on both tabs and tracing, the order button, and *Send job again* | Read everything |
| `hub` | The data hub | Read and write everything |
| `audit` | [The audit service](#the-audit-trail), once, to learn the IDs of what's already in the graph | Read everything |
| `groot` | The scripts, and you | Everything, including dropping the data. It's Dgraph's built-in admin |

[scripts/graph-secrets.sh](scripts/graph-secrets.sh) makes a random password for each and puts them in the cluster. It never prints them, and leaves the ones that are there alone, so run it again after an update that adds one. [scripts/graph-users.sh](scripts/graph-users.sh) makes the users and groups. `graph-load.sh` runs it, and you can run it alone to add them to a graph that's already loaded. After adding a field to the schema, run either one, or nobody but `groot` can read it.

### Dgraph's audit log

This is the log of requests. For what changed, see [the audit trail](#the-audit-trail). Dgraph writes a line for each request: when, which user, and the query. A label, `source`, says where it came from: `page-erp` for an order from the button, which the hub writes as `hub`, `page-floor` for *Send job again*, and `chat/<chat>/query-<n>` for the chat, with the same chat name as in the web app's log. To see the labelled ones:

```bash
kubectl --context kind-cluster-1 -n factory exec dgraph-0 -c alpha -- sh -c 'cat /dgraph/audit/*.log' | grep -F '\"source\"' | jq -r '"\(.ts) \(.user) \(.req_body[0:200])"'
```

- A line can take several seconds to appear.
- **It doesn't show refusals.** A refused change is logged as `OK`. The web app's log has those, with `refused=true`.
- A long request is cut off at 4,096 characters. Passwords are hidden.
- It's kept for 3 days on Dgraph's volume. Each open page adds about 120 MB a day on the *Data hub* tab, which refreshes every 2 seconds, or 220 MB on the *Factory view* tab, which refreshes every second, so each file is compressed once it reaches 100 MB, to about 1 MB. The command above reads only the newest file. For the older ones, use `zcat /dgraph/audit/*.gz` in place of `cat /dgraph/audit/*.log`.

## The web app

On kind, the web app runs from an image built on your machine. After each change to the code, build it, load it into the cluster and restart the pod:

```bash
scripts/webapp-kind.sh
```

The page is at `http://cluster-1:8081`. kind has no domain or HTTPS.

The page has four tabs, each a page of its own: *Factory view* (`/factory-view`), which opens first, *Data hub* (`/data-hub`), [*Factory floor*](#the-factory-floor) (`/factory-floor`) and [*Audit*](#the-audit-trail) (`/audit`).

### The factory view

A live drawing of the factory, for the people working there. It's an example of a custom frontend built on the data hub.

It reads from top to bottom in the order things happen, and uses ISA-95's names: an *operations request* is an order, a *work request* is a batch, and a *job order* is a batch's mix or bake.

- **Operations requests:** the current one with its progress, and the queued ones. They go by the last 4 characters of their ID.
- **Ingredients left**, and how many more orders each would cover.
- **Work requests**, for the current order only, move from queued, through the mixer and the oven, to finished.
- **Machines** show their job order and how far through the job they are. A job more than 2 seconds past its time shows as *overdue*. Once the hub finds that the machine has lost it, it's *stuck*, with a *Send job again* button ([try it](#restarting-a-stuck-job)). A job sent again still counts from its first start, so it shows as *overdue* until it's done.
- **Genealogy:** pick a work request to see its bread lot, the dough it was baked from and the ingredient lots in that, with the machines and times. Then pick an ingredient lot to see every work request made from it, as a recall would need. The first lots of flour, water and yeast are small, so they run out within the first few orders and the next lots take over.

It checks for updates every second, and stops while the browser tab is in the background. It reads three addresses of its own, `/api/factory-view/state`, `/api/factory-view/batches/<batch ID>/trace` and `/api/factory-view/lots/<lot ID>/made-from`, and its buttons use the same ones as the *Data hub* tab. To show another line, add it to `shownLines` in [internal/web/factoryview/factoryview.go](internal/web/factoryview/factoryview.go).

### The factory floor

A drawing of the machines themselves, in isometric view. It isn't built on the data hub: the web app asks each simulator what it's doing, so nothing on it comes from Dgraph, Restate or Redpanda, and it keeps working when they're down. Compare it with the other tabs to see whether what the data hub knows matches what's happening.

Each machine has a stack light (green while running, amber once finished and waiting) and a name tag. Click one for its job ID, how far through it is, the jobs it has finished since it was switched on and the last messages it sent, each with whether Redpanda confirmed it. A machine that doesn't answer is drawn dark. On a phone, swipe sideways to see the whole floor.

It asks once a second, at `/api/factory-floor/machines`, and stops while the browser tab is in the background. The machines it shows, and where they stand, are in [internal/web/tabs/factory-floor/floor.js](internal/web/tabs/factory-floor/floor.js) and [internal/web/factoryfloor/factoryfloor.go](internal/web/factoryfloor/factoryfloor.go).

Each simulator answers it on a second port, 8081, which can only say what the machine is doing. Port 8080, which starts jobs, is still closed to the web app.

To try it, place an order on another tab and watch Line 1. Then stop Dgraph and see that the floor still updates, and bring it back:

```bash
kubectl --context kind-factory -n factory scale statefulset/dgraph --replicas=0
```

```bash
kubectl --context kind-factory -n factory scale statefulset/dgraph --replicas=1
```

On a cluster from before the floor, run `kubectl apply -k deploy/k8s/local`, `scripts/machine-sim-kind.sh` and `scripts/webapp-kind.sh`.

### The data hub tab

*Data hub* has four sections: the ERP at the top (the order button and the newest order's status), the data hub in the centre (machines, the order being made with its 10 batches, the orders waiting their turn, and finished and held orders) and the shop floor and logs (any job that's late, stuck or not responding, with a *Send job again* button for a stuck one) and [the chat](#asking-the-factory). It asks the web app for the latest state every 2 seconds. Each press of *Order 1,000 loaves* sends a new order to Restate, as an outside ERP would, and the data hub adds it to the graph; nothing is ever cleared, as in a real factory. The button answers as soon as Restate has the order, so it can show up a moment later, or once the graph is back if it's down. It needs the graph loaded and Restate set up, which `scripts/cluster.sh claim` does.

The order being made is the running one, or else the oldest waiting one; with neither, the page shows the last one finished. At most 4 orders can be unfinished, one being made and 3 waiting. Past that the button answers `409`, *queue full*, and sends nothing. Held orders don't count. The web app does the counting, so an order sent to Restate directly isn't limited, and several presses in the same moment can each get in.

The web app reads `DGRAPH_URL`, `RESTATE_URL` and `AUDIT_URL` (the Dgraph, Restate and audit services inside the cluster), `PORT`, a Dgraph password for each part of the page (see [webapp.yaml](deploy/k8s/base/webapp.yaml)), and `ANTHROPIC_API_KEY` and `CHAT_MODEL` for the chat. Its container is distroless: no shell, so `kubectl exec` into it fails by design. Run the Go tests with `go test -race ./...`.

## Asking the factory

The *Ask the factory* panel on the *Data hub* tab takes questions in plain English. Claude writes its own GraphQL queries, which the web app runs on Dgraph, and SQL queries on [the audit trail](#the-audit-trail) for questions about what happened. The answer appears as it's written. Each query it ran is listed above the answer: click one to see it. It can try to change the graph too, if you ask it to.

*Ask as* picks a role, **Viewer** or **Supervisor**, and you can switch in the middle of a chat. Dgraph refuses what the role isn't allowed to do, and the chat says so: a viewer can't change anything, and a supervisor can add and change stock lots but nothing else. Try asking for a new flour lot as each.

It needs a Claude API key from the [Claude Console](https://platform.claude.com), on an account with some credit. Make it in a workspace of its own with a monthly spend limit. Put it in [the settings file](#the-settings-file) as `CLAUDE_CHATBOT_KEY`, then put it in the cluster and restart the web app:

```bash
scripts/chat-key.sh kind
```

Without a key the rest of the page still works, and the chat says it isn't set up. Some things to ask:

- What's each machine doing right now?
- How much flour is left, and how many orders will it cover?
- What's the average time to complete an order? And the 95th percentile?
- Which machines are hardly used? How could we make more bread?
- What went into the last loaf we baked? Which others came from the same dough?
- Add a new 10,000 kg flour lot, and mark the old one as used up.
- Why did the latest order take longer than the one before it?
- Which machine gets stuck most?
- Who added the newest flour lot? What has the AI changed today?

The model is Claude Opus 5.6. To try another on kind, such as Haiku 5.5, which costs far less:

```bash
kubectl --context kind-cluster-1 -n factory set env deployment/webapp CHAT_MODEL=claude-haiku-5-5
```

The next `kubectl apply` puts it back. To change it for good, edit `CHAT_MODEL` in [deploy/k8s/base/webapp.yaml](deploy/k8s/base/webapp.yaml).

To see the questions, the queries and how many tokens each step used:

```bash
kubectl --context kind-cluster-1 -n factory logs deployment/webapp
```

Things to know:

- **The roles aren't security.** Anyone who can open the page can pick Supervisor. They do limit the damage: neither role can delete history, change the recipe or add an order. A supervisor can still set the stock to zero. `scripts/graph-reset.sh` puts the graph back to the start, which also clears all orders.
- **There's no limit on use yet.** Anyone who can open the page can ask as much as they like. The workspace's spend limit is what protects the bill.
- **It can sound sure and be wrong**, most likely with sums over many rows. The queries show how it got there.
- **Questions go to Anthropic**, along with what the queries return, and are written to the web app's log.
- **Chats aren't saved.** Refreshing the page or switching tabs starts a new one. So does restarting the web app, or leaving a chat for 30 minutes.
- **It can't start orders.** Only the data hub can, so use the button.

## Machines and Redpanda

Redpanda is the message log, a single pod with two topics: `machine-updates`, and `dgraph-cdc` for [the audit trail](#the-audit-trail). Four simulators (`mixer-1`, `oven-1`, `mixer-2` and `oven-2`) stand in for the machines: each has a "start job" endpoint, says it's *running*, waits 5 seconds, then says it's *done*. Every update is published to the topic keyed by the machine's ID. Restate reads them from there; see [Restate and the data hub](#restate-and-the-data-hub).

`scripts/cluster.sh claim` sets both up. To create the topics again, which is safe:

```bash
KUBE_CONTEXT=kind-cluster-1 scripts/redpanda-topics.sh
```

On kind, the simulators run from an image built on your machine. Build it, load it into kind and restart them (run this again after each change to their code):

```bash
scripts/machine-sim-kind.sh
```

### Starting a job and watching the messages

In one terminal, watch the topic from inside the Redpanda pod:

```bash
kubectl -n factory exec statefulset/redpanda -c redpanda -- rpk topic consume machine-updates -f '%k %v\n'
```

In another, start a job on `mixer-1`:

```bash
curl -sS -X POST -H 'Content-Type: application/json' -d '{"jobOrder": "test-job-1"}' http://cluster-1:8083/jobs
```

The consumer shows *running* straight away and *done* 5 seconds later, both keyed `mixer-1`. A different job sent while it's running gets `409`. Sending the latest job again gets `202` but runs nothing, so a caller that lost the answer can safely retry: change the job ID each time you want a new run. A simulator forgets its latest job when it restarts. `GET /status` shows the machine's current state. `jobOrder` is 1–128 letters, digits, `-`, `_` or `.`; anything else, an unknown field or a body over 1 KiB gets `400`. A simulator accepts any job ID. The data hub records one it doesn't know all the same, with a warning in its log, since the machine really is running it.

To browse the same messages in Redpanda Console (kind only, it's not deployed to AWS), start it with `scripts/cluster.sh claim --with console`, or `kubectl -n factory scale deployment/redpanda-console --replicas=1` in your own terminal. Then open `http://cluster-1:8082`.

### Things to know about the machines

- **Redpanda has no login here**, unlike Dgraph. Anything that reaches port 9092 can read, write or delete topics, and the admin API (9644) can change the broker's settings. It's a `ClusterIP` service behind a network policy that lets in only the simulators, Restate, Dgraph and the audit service (port 9092 only) and, on kind, Console: never put it on the ingress.
- **Use `rpk` inside the pod, not a client on your machine.** The broker advertises `redpanda:9092`, a name that only works inside the cluster, so a client through a port-forward connects once and then fails.
- **Only the web app is public**, and it can't reach Redpanda or start a job. The simulators let in the hub on port 8080, and the web app on 8081, which only says what a machine is doing. So the jobs and messages shown on the *Factory floor* tab are public.
- **Dev-container mode skips `fsync`**, so a crash of the whole server (not just the pod) can lose the last few messages. Fine for a demo.
- **The log is capped** at 256 MiB or 7 days, whichever comes first, so it can't fill the disk.

## Restate and the data hub

The hub is a Go program ([cmd/hub](cmd/hub/)) that Restate calls for [a new order](#placing-an-order), each machine update, and [checking on a job](#restarting-a-stuck-job) that hasn't finished.

Restate reads `machine-updates` and hands each message to the hub. The hub checks the machine and its readings against the graph and writes the new values there. The page reads the graph, so it changes by itself.

1. Restate reads the message from Redpanda. The message key (the machine's ID) becomes the key of a Restate *virtual object*, which handles one message at a time for each key. So each machine's updates stay in order, and a stuck machine doesn't hold up the others.
2. Restate calls the hub's `Equipment/Update` handler.
3. The handler reads the graph, then writes it. Restate records each of the two as a step, so a retry carries on from the last step that finished.
4. If the new values match a rule for the machine's type (it started *running*, or is *done*), the handler sends the matching call to `Machine`, which records the job and, once it's done, picks the next one.

### Running them on kind

`scripts/cluster.sh claim` does all of this. To repeat a part after a change, install Restate from its Helm chart:

```bash
KUBE_CONTEXT=kind-cluster-1 scripts/restate-install.sh
```

Build the hub's image, load it into kind and restart it:

```bash
scripts/hub-kind.sh
```

Connect the two halves:

```bash
KUBE_CONTEXT=kind-cluster-1 scripts/restate-setup.sh
```

The script registers the hub (so Restate knows its handlers), registers Redpanda as a Kafka cluster and subscribes `Equipment/Update` to the topic. It's safe to run again. The subscription reads from the start of the topic, so messages sent before now are replayed in order. Run it again after adding or renaming a handler.

To do those three by hand instead, on a Restate that doesn't have them yet:

```bash
kubectl -n factory exec statefulset/restate -- restate deployments register http://hub:9080 --force --yes
```

```bash
kubectl -n factory exec statefulset/restate -- restate kafka-clusters create --yes redpanda bootstrap.servers=redpanda:9092
```

```bash
kubectl -n factory exec statefulset/restate -- restate subscriptions create --yes kafka://redpanda/machine-updates service://Equipment/Update group.id=factory-hub auto.offset.reset=earliest
```

If the script has already run, delete its subscription first (`restate subscriptions list` shows the ID, then `restate subscriptions delete <ID>`), then the cluster (`restate kafka-clusters delete redpanda`).

### Following one update

[Start a job](#starting-a-job-and-watching-the-messages) on `mixer-1`, with the page open. The machine shows *running*, then *done* 5 seconds later. To see each stop on the way:

- **Redpanda:** the `rpk topic consume` command above, or Console.
- **Restate:** open `http://cluster-1:9070`, which lists each call and its recorded `read` and `write` steps.

  The same from the command line, where `journal` takes an ID from the list:

  ```bash
  kubectl -n factory exec statefulset/restate -- restate invocations list Equipment/mixer-1 --all --limit 5
  ```

  ```bash
  kubectl -n factory exec statefulset/restate -- restate invocations journal <ID>
  ```

- **The hub:** its log has a line for each reading set, with the old and new value.

  ```bash
  kubectl -n factory logs deployment/hub --tail 20
  ```

### Placing an order

The button sends the order to Restate, which calls the hub's `Order/Start` handler. `Order` is a virtual object keyed by the order ID, so each order has one thing happening to it at a time. The handler runs these steps, and Restate records each one:

1. `received`: note the time, which is how the page knows the newest order.
2. `read`: look up the recipe, the stock and Line 1's mixer. If the order is already in the graph, stop there.
3. `write`: add the order with its batches of 100 loaves, each with a mix job and a bake job. If there isn't enough stock for the whole order, add it with no batches, shown as *waiting for materials*, and stop there. Nothing releases it yet.

The handler then asks for the mixer's next job, by calling `Machine/mixer-1/StartNext`. `Machine` is a virtual object keyed by equipment ID, so each machine has one job picked at a time:

1. `next`: find the first job this machine can do in the current order (the running one, or else the oldest waiting one). Stop if there's none, or if the machine already has a job that isn't completed.
2. `claim`: set that job's machine, only if it has none, so it isn't sent twice.
3. It schedules a [check on the job](#restarting-a-stuck-job) for 30 seconds later.
4. `send`: ask the machine to run it.
5. `clear`: only if the machine is busy, undo the claim. The job stays waiting.

From there each machine message moves the order on. A *running* one marks the job as running. A *done* one records the job's lots and takes ingredients off stock, then asks for the next jobs. After the last batch is baked the order is completed, and the oldest waiting one starts.

You can be the ERP yourself. Send Restate an order:

```bash
curl -sS -X POST -H 'Content-Type: application/json' -H 'idempotency-key: order-curl-1' -d '{"quantity": 1000}' http://cluster-1:8085/restate/send/Order/order-curl-1/Start
```

Restate answers `Accepted`, and the order shows on the page. The same request again answers `PreviouslyAccepted` and does nothing: Restate remembers the key for 24 hours, so change the ID in all three places for a new order. A graph reset doesn't make Restate forget it. The quantity can be 1 to 10,000.

The hub's log says what it did with the order, and these list the call, whose recorded steps `restate invocations journal <ID>` shows, as for [an update](#following-one-update):

```bash
kubectl -n factory exec statefulset/restate -- restate invocations list Order/order-curl-1 --all
```

To see an order held, lower the flour stock, which the forward to Dgraph from [Running it locally](#running-it-locally) is needed for, and place an order with a new ID:

```bash
curl -sS -H "X-Dgraph-AccessToken: $TOKEN" -H 'Content-Type: application/json' -d '{"query": "mutation { updateMaterialLot(input: {filter: {id: {in: [\"flour-lot-0001\", \"flour-lot-0002\", \"flour-lot-0003\", \"flour-lot-0004\"]}}, set: {quantity: 100}}) { numUids } }"}' http://cluster-1:8080/graphql
```

Then load the starting data again, which puts every ingredient lot back to its starting amount and keeps the orders:

```bash
scripts/graph-load.sh kind
```

### Following an order

Press the button, or [send an order yourself](#placing-an-order). The page shows each batch move on, and an order takes about a minute. The hub's log tells the same story, with a line for each job sent (`job sent`) and recorded (`job recorded`), ending in `1,000 loaves done`:

```bash
kubectl -n factory logs deployment/hub -f
```

In Restate's page or from the command line, as for [an update](#following-one-update), the order's own calls (`Start` and `Complete`) are under `Order/<order ID>`, and the order ID is in the hub's `order split` line. Each machine's calls (`StartNext`, `JobRunning`, `MixerDone` or `OvenDone`) are under `Machine/<equipment ID>`. Each job's checks (`Check`, and `SendAgain` after a press) are under `JobCheck/<job ID>`:

```bash
kubectl -n factory exec statefulset/restate -- restate invocations list Machine/mixer-1 --all --limit 5
```

Afterwards, [trace a bread lot](graph/queries/trace-bread-lot.graphql) back to its dough, and that dough to its flour, water and yeast, with Dgraph forwarded as in [Running it locally](#running-it-locally):

```bash
jq -Rs '{query: .}' graph/queries/trace-bread-lot.graphql | curl -sS -H "X-Dgraph-AccessToken: $TOKEN" -H 'Content-Type: application/json' --data-binary @- http://cluster-1:8080/graphql | jq
```

[The same trace in DQL](graph/queries/trace-bread-lot.dql), Dgraph's own query language, follows the links however far back they go:

```bash
curl -sS -H "X-Dgraph-AccessToken: $TOKEN" -H 'Content-Type: application/dql' --data-binary @graph/queries/trace-bread-lot.dql http://cluster-1:8080/query | jq
```

### Restarting a stuck job

A machine that restarts during a job forgets it and never says it's *done*. The line stops, and orders queue behind it until the button answers *queue full*. Stopping the AWS server partway through an order does the same.

The hub notices. 30 seconds after it sends a job, it asks the machine what it's doing, and asks again every 30 seconds until the job is finished. The *Data hub* tab's shop floor section says what it found, and the *Factory view* tab shows it on the machine, with *overdue* for *taking longer than expected*:

| The page says | What it means | What to do |
| --- | --- | --- |
| *stuck* | The machine has lost the job | Press *Send job again*. The machine gets the same job, and the line carries on |
| *not responding* | The machine didn't answer | Bring it back (`kubectl -n factory get pods` shows its pod). The line then carries on by itself, or the job shows as *stuck* |
| *taking longer than expected* | The machine says it's still running the job, or has finished it and the hub hasn't recorded that yet | Wait |

Nothing is sent again by itself. If only the *done* message was lost, the check gets the answer from the machine and the hub records the job, with no button.

#### When that doesn't work

On AWS, add `--context factory-aws` to each `kubectl`, and use port 18080 for Dgraph.

- **Still *stuck* after a press:** the machine didn't take the job, because it's down or running something else, such as a job you started by hand. The hub's log says which (`job not sent again`). Press again once the machine is free.
- **Still *taking longer than expected*:** check Restate isn't still working on it. A call that's `backing-off` is retried by itself once whatever it needs is back, and a `paused` one needs `restate invocations resume <ID>`.

  ```bash
  kubectl -n factory exec statefulset/restate -- restate invocations list --status backing-off,paused
  ```

  If neither explains it, the machine is jammed, or the hub's work on the finished job was lost. Restart the job's machine (`mixer-1` here). The job then shows as *stuck*, and the button runs it again.

  ```bash
  kubectl -n factory rollout restart deployment/mixer-1
  ```

- **A job sits unfinished and the page says nothing:** no check is running for it, for example because someone killed it in Restate. With Dgraph forwarded, list the jobs that have a machine and aren't completed:

  ```bash
  jq -Rs '{query: .}' graph/queries/unfinished-jobs.graphql | curl -sS -H "X-Dgraph-AccessToken: $TOKEN" -H 'Content-Type: application/json' --data-binary @- http://cluster-1:8080/graphql | jq
  ```

  Look in Restate with the command above. If that explains nothing, send the job by hand. Restart its machine first, as above, since a simulator that still remembers the job would accept it again and run nothing. Then, for `mixer-1`, send it the same job, with the job's ID from the list:

  ```bash
  curl -sS -X POST -H 'Content-Type: application/json' -d '{"jobOrder": "<job ID>"}' http://cluster-1:8083/jobs
  ```

  Any other machine, and AWS, need a forward first, such as `kubectl -n factory port-forward svc/oven-1 8084:8080`.

### Breaking it on purpose

Turn the graph off, then start a job on two machines (or press the order button: the order appears once the graph is back):

```bash
kubectl -n factory scale statefulset/dgraph --replicas=0
```

Restate keeps retrying, and you can watch it in its page or with `restate invocations list`: the *running* update is being retried and *done* shows as `pending` behind it. The hub's SDK logs each retry as `ERROR Invocation panicked`, though nothing panicked. Turn the graph back on, and both updates arrive in order, up to a minute later:

```bash
kubectl -n factory scale statefulset/dgraph --replicas=1
```

Send a message for a machine that doesn't exist:

```bash
echo '{"equipment":"mixer-9","time":"2026-01-01T00:00:00Z","properties":{"state":"running"}}' | kubectl -n factory exec -i statefulset/redpanda -c redpanda -- rpk topic produce machine-updates -k mixer-9
```

It can never be recorded, so it fails once and isn't retried, and later messages carry on:

```bash
kubectl -n factory exec statefulset/restate -- restate invocations list --completion-result failure
```

### Things to know about Restate and the hub

- **Neither has a login.** Restate's admin port (9070) can register services, cancel work and read everything, and its port 8080 can call any handler. The hub runs handlers for whoever calls it. All are `ClusterIP` only, behind network policies: only the web app can reach Restate, on port 8080, and only Restate can reach the hub. A network policy can't limit the path, so the web app could call any handler; the browser never chooses which. For *Send job again* it names the job, which the web app passes on only if the graph has it marked *stuck*. Never put either on the ingress.
- **Retries never give up.** Restate retries a failing call, at most a minute apart, until it succeeds, so the line picks up by itself after a long outage. By default it would *pause* the call after about an hour; [deploy/restate/values.yaml](deploy/restate/values.yaml) turns that off. The catch is that a call that can never succeed retries until you kill it (`restate invocations kill <ID>`), and everything behind it for that machine or order waits.
- **Don't deploy the hub while a run is in progress.** The deploy scripts check first; see [Deploying the hub](#deploying-the-hub).
- **A stopped line looks like a quiet one.** A message that never comes causes no error. See [Restarting a stuck job](#restarting-a-stuck-job).
- **Don't reset the graph during an order.** Restate still has messages for jobs that no longer exist. They're logged and skipped, but each machine carries on until its job ends.
- **After a graph reset, machines show idle** until they next report, even if one is running. Restate doesn't replay messages it has already handled.
- **Don't upgrade Restate blindly.** It reads Redpanda through its built-in Kafka subscription, which a later version will drop. Read the release notes before any minor version bump, Renovate's included. The version is set in [scripts/restate-install.sh](scripts/restate-install.sh) and [deploy/restate/values.yaml](deploy/restate/values.yaml).
- **A blocked connection just hangs.** If Restate can't reach Redpanda or the hub, check the labels in the network policies first.

### Deploying the hub

Restate records each step of a run. If a new hub version has different steps and takes over partway through, [that run keeps failing](https://docs.restate.dev/services/versioning). So `scripts/hub-kind.sh` and `scripts/aws-deploy.sh` first run [scripts/check-no-runs.sh](scripts/check-no-runs.sh), which stops the deploy and lists any run that has started and not finished. Calls still queued behind one, or scheduled for later, don't count. A run can still start between the check and the new pod, so this lowers the risk rather than removing it. In practice, both versions would run side by side, each at its own address, until the old one has no runs left.

Our runs last moments, so usually you just try again. A run that stays in the list is stuck:

- **`backing-off`:** it's being retried, often because Dgraph or a machine is down. Bring that back and let it finish.
- **`paused`:** someone paused it, or Restate did before it was [set never to give up](#things-to-know-about-restate-and-the-hub). Fix the cause, then `restate invocations resume <ID>`.
- **Failing because its steps changed:** end it with `restate invocations kill <ID>`. Whatever it had left to do doesn't happen, so start that step again by hand: for a job, see [Restarting a stuck job](#restarting-a-stuck-job).

Run `restate` inside its pod, as in [Following one update](#following-one-update). To deploy without the check, set `SKIP_RUN_CHECK=1`:

```bash
SKIP_RUN_CHECK=1 scripts/hub-kind.sh
```

The check covers the two scripts only. `kubectl apply -k deploy/k8s/local` can also restart the hub, if you've changed its Kubernetes files.

## Seeing what the hub is doing

The hub, the web app and Restate send traces and logs to the telemetry pod, which holds Grafana and the tools that store them: Tempo for traces, Loki for logs and Prometheus for metrics. The hub and web app send metrics too, and the pod fetches some from Restate, Redpanda and Dgraph. A *trace* is the record of one workflow run, made of *spans*, one for each step, with how long it took and any error. The pod comes up with the rest. Its image is about 900 MB, so the first start takes a few minutes.

Open Grafana, which starts on the *Factory* dashboard:

```bash
scripts/grafana.sh kind
```

Then open `http://cluster-1:3000`. On kind it's off until you start it, with `scripts/cluster.sh claim --with grafana` or, in your own terminal, `kubectl -n factory scale deployment/telemetry --replicas=1`. Traces and logs from before then are gone. For AWS, open the tunnel, use `scripts/grafana.sh aws` and open `http://localhost:13000`.

*Factory* shows the alerts that are firing, orders by state, jobs with a problem, which services are up, jobs finished and how long they take, workflow runs, failures and times, Dgraph's query times and memory.

There are alerts for a workflow that keeps failing, a job that's stuck or whose machine isn't answering, and Dgraph, Restate, Redpanda or the hub being down. They show in Grafana only, under *Alerting* too, and clear by themselves.

To follow one order, open *Order* from the link at the top right. Click an order under *Latest orders*, or type any order's ID. Below it are:

- **Runs:** each time Restate ran a workflow for the order. One that failed and was tried again has a row for each try.
- **Failures:** the steps that failed, and machines that didn't answer, with the error.
- **Logs:** what the hub and the web app logged about the order. Open a line for a link to its trace.

Click a trace to see its steps, and the Dgraph queries inside them. *Related logs* there goes back to the logs.

An order is over 100 short runs, each with its own trace, because Restate starts a new trace when one workflow starts another without waiting. The order's ID is on every span and log line instead.

To see it find a problem, stop Dgraph and place an order:

```bash
kubectl --context kind-cluster-1 -n factory scale statefulset/dgraph --replicas=0
```

After about 20 seconds, refresh the dashboard: the order's `Start` run has failed at its `read` step. Bring Dgraph back, and the same trace gets a try that works:

```bash
kubectl --context kind-cluster-1 -n factory scale statefulset/dgraph --replicas=1
```

For the chat's questions, go to *Explore*, pick *Tempo* and *TraceQL*, and search for `{ name = "POST /api/chat" }`. Each trace shows the queries Claude ran, how long each took and any error. What the person typed isn't there. It's only in the web app's own log, though Claude can repeat part of it in a query.

Things to know:

- **Nothing waits for it.** If the telemetry pod is down, traces and logs are dropped and the factory carries on. The hub's and web app's logs are still in their pods, for `kubectl logs`.
- **Grafana has no login, and makes everyone an admin.** Never put it on the ingress. A network policy keeps other pods out.
- **It keeps 7 days**, on a volume.
- **The pages' refreshes aren't traced**, as they run every second or two and would bury everything else. That covers both the data hub and factory view tabs.
- **To send it all to your own tools too**, set `OTEL_EXPORTER_OTLP_ENDPOINT` on the telemetry pod ([telemetry.yaml](deploy/k8s/base/telemetry/telemetry.yaml)) to their OpenTelemetry address.

## The audit trail

The *Audit* tab shows everything that happened to an order, batch, lot or machine: what changed, when, who or what changed it, and why. Type an ID, pick one of the newest orders, machines or stock lots, or follow an order's link from the *Data hub* tab. An order's history includes its batches, jobs and lots. Click a line to see each field, the commit and the note.

You can filter by who (the hub, the chatbot, a script or *unknown*) and by time. Machine readings are recorded too, but hidden until you tick *Show machine readings*.

How a change gets there:

1. The hub or the chat writes a `changeNote` in the same mutation as the change, saying who and why.
2. Dgraph sends every change to the Redpanda topic `dgraph-cdc`. The change and its note have the same commit number.
3. The audit service ([cmd/audit](cmd/audit/)) saves each changed field as a row in PostgreSQL. The web app asks it for the history.
4. [The chat](#asking-the-factory) reads it too. The audit service runs Claude's SQL as a database user, `audit_reader`, that can only read one view, `history` ([views.sql](deploy/k8s/base/audit/views.sql)).

### Running it on kind

Create the topics, if you haven't since this was added, then build the audit service's image and load it into kind (run this again after each change to its code):

```bash
KUBE_CONTEXT=kind-cluster-1 scripts/redpanda-topics.sh
```

```bash
scripts/audit-kind.sh
```

On a cluster from before the audit trail, first run `scripts/graph-secrets.sh kind`, `kubectl apply -k deploy/k8s/local` and `scripts/graph-load.sh kind`, with no order running, and rebuild the hub and web app. Loading the graph puts the stock back to its starting amounts.

A cluster from before the chat could read the audit trail needs the new password, view and images:

```bash
scripts/graph-secrets.sh kind
```

```bash
kubectl --context kind-cluster-1 apply -k deploy/k8s/local
```

```bash
scripts/audit-views.sh kind
```

```bash
scripts/audit-kind.sh
```

```bash
scripts/webapp-kind.sh
```

### Trying it

- **A stuck job:** [restart a mixer partway through a job](#restarting-a-stuck-job), press *Send job again*, and look up the order.
- **The chatbot:** as Supervisor, ask for a new flour lot and look up its ID.
- **By hand:** change something as `groot`, such as [the flour stock](#placing-an-order). It's listed as *unknown*, as nothing said who did it.
- **An outage:** stop the audit service, place an order, and start it again. It catches up.

  ```bash
  kubectl --context kind-cluster-1 -n factory scale deployment/audit --replicas=0
  ```

  ```bash
  kubectl --context kind-cluster-1 -n factory scale deployment/audit --replicas=1
  ```

- **Deleting a record as the service's own user.** PostgreSQL refuses:

  ```bash
  kubectl --context kind-cluster-1 -n factory exec postgres-0 -- psql -U owner -d audit -c 'SET ROLE audit_service' -c 'DELETE FROM changes'
  ```

### Things to know about the audit trail

- **Dgraph won't start unless Redpanda is up.** It waits, and is ready within about 20 seconds of Redpanda coming back. Once running, it can lose Redpanda: it keeps the changes and sends them later.
- **The audit service can add and read records, but not change or delete them.** An admin with the database owner's password still can.
- **A note is only what the writer claims.** The web app fills in the chat's, and turns back a mutation where Claude leaves it out or writes its own. Anything else that can write to the graph could write a false one.
- **"Who" is a service or a role, not a person**, as the web app has no login.
- **It starts from when it's switched on.** The first change to each older field shows its old value as unknown. Dgraph can also send some changes from shortly before.
- **Resetting the graph doesn't clear it.** The reset is listed instead.
- **The *Audit* tab is as public as the rest of the page**, and so is asking the chat about it.
- **The chat's queries have limits:** one `SELECT`, 5 seconds, 1,000 rows and 200 KB. Their memory isn't limited, so one built to use a lot could restart PostgreSQL.
- **Nothing is ever deleted**, so the table keeps growing: about 1,800 rows, or roughly 0.6 MB, for each order.

## Starting over

To drop everything in Dgraph (including anything written since the last load) and load the starting data again:

```bash
scripts/graph-reset.sh kind
```

[The audit trail](#the-audit-trail) keeps its records.

The data lives on a volume, so it survives the Dgraph pod restarting. It doesn't survive the cluster: `scripts/cluster.sh release` deletes the volume too.

Both scripts take `kind` or `aws`, and talk to port 8080 of the cluster on kind and `http://localhost:18080` for AWS. Set `DGRAPH_URL` to use another address.

## Things to know

- **Never expose Dgraph.** It asks for a sign-in, but its `/admin` endpoint can drop everything. On kind only this machine can reach it, and on AWS only a port-forward can.
- **Schema changes aren't migrations.** Posting a new schema leaves old data behind under the old field names. After changing [graph/schema.graphql](graph/schema.graphql), run `scripts/graph-reset.sh` rather than patching.

## Running it on AWS

One ARM server (`t4g.large`, 8 GB) in its own AWS account, running k3s, with a fixed IP and your subdomain pointing at it. Only ports 80 and 443 are open to everyone, plus SSH from your own IP. The Kubernetes API stays closed: you reach it through an SSH tunnel.

You need the AWS CLI, Terraform, kubectl, Helm, jq and an SSH key just for this server.

### The settings file

Nothing specific to you is in the repo: no subdomain, region, IPs, account ID, email or API key. They live in one settings file outside it, which every checkout and worktree shares:

```bash
mkdir -p ~/.config/factory && cp deploy/aws/settings.env.example ~/.config/factory/settings.env
```

Fill in your own values. The comments in the file say what each one is. To keep it somewhere else, set `FACTORY_SETTINGS` to its path. The Terraform state and Terraform's working folder sit next to it, in `~/.config/factory/`, so they can't be committed either. Keep that folder: if the state is lost, Terraform forgets what it made and the clean-up is by hand in the AWS console.

The settings file is run as shell code, so only use one you wrote yourself.

### Making the server

The scripts take the AWS profile from the settings file. Sign in first (for an IAM Identity Center profile, `aws sso login`), then:

```bash
scripts/aws-tf.sh init
```

```bash
scripts/aws-tf.sh plan
```

```bash
scripts/aws-tf.sh apply
```

`scripts/aws-tf.sh output` shows the server's IP and the SSH command. Point your subdomain's A record at the IP at your DNS provider; Terraform doesn't manage DNS.

Install k3s on the server, using the IP from the output:

```bash
ssh -i ~/.ssh/factory_ed25519 ubuntu@<server IP> 'bash -s' < deploy/aws/k3s-install.sh
```

### Reaching the cluster

Copy k3s's kubeconfig to `~/.kube/factory-aws.yaml`, with its context named `factory-aws`, and add it to kubectl. This only needs doing once:

```bash
scripts/aws-kubeconfig.sh
```

```bash
export KUBECONFIG=~/.kube/config:~/.kube/factory-aws.yaml
```

Then, whenever you want to use the cluster, open the tunnel in a separate terminal and leave it running:

```bash
scripts/aws-tunnel.sh
```

`kubectl --context factory-aws` now reaches the server, and `kubectl config use-context factory-aws` makes it the default. Switch back to the kind cluster with `kubectl config use-context kind-cluster-1`.

### When your IP changes

SSH, and so the tunnel, only works from the one address in `SSH_ALLOWED_CIDR`. Your public IP can change often, for example if you're on a VPN that changes IP, or turn the VPN on or off. When it does, `aws-tunnel.sh` stops with "Tunnel not open" instead of opening the tunnel. To let your new address in:

1. Find your current IP:

   ```bash
   curl -s https://checkip.amazonaws.com
   ```

2. Set `SSH_ALLOWED_CIDR` in the settings file to that IP, with `/32` on the end.
3. Apply it. This changes only the SSH rule in the firewall:

   ```bash
   scripts/aws-tf.sh apply
   ```

4. Open the tunnel again with `scripts/aws-tunnel.sh`.

The site itself isn't affected: only SSH is limited to your address.

### Deploying

Install cert-manager once, with the Helm command at the top of [deploy/k8s/aws/cluster-issuer.yaml](deploy/k8s/aws/cluster-issuer.yaml). Then deploy the AWS overlay (the base, as on kind: Dgraph and the web app; plus the web app's ingress, the rate limit on the page's buttons and the Let's Encrypt issuers):

```bash
scripts/aws-deploy.sh
```

Dgraph, the hub, the web app, PostgreSQL and the audit service wait for their [passwords](#who-can-do-what-in-the-graph), so make those once. On a new server, do it straight after the deploy, which makes the namespace. If the server is older than the passwords, do it before:

```bash
scripts/graph-secrets.sh aws
```

If its graph is already loaded, then add the users with `scripts/graph-users.sh aws`, not by loading it again, which would put the stock back to its starting amounts. The factory stops until that's done, so do it with no order running. On a new server, [load the graph](#the-graph-on-aws) straight after the deploy instead. Either way, don't leave it for later: until then, Dgraph's admin still has its default password, which any pod in the namespace could use. It needs [the graph forwarded](#the-graph-on-aws).

The deploy fills in your subdomain and email from the settings file. On a new setup, deploy with `--staging` first: the certificate comes from Let's Encrypt's staging server, which browsers don't trust but which has loose rate limits. Once `kubectl -n factory get certificate` shows it ready, deploy again without the flag for the real one.

For [the chat](#asking-the-factory), put its API key on the server once, with the tunnel open, and again whenever the key changes:

```bash
scripts/chat-key.sh aws
```

### The web app on AWS

The AWS overlay pulls the web app's image from GitHub Container Registry, pinned by tag and digest in [deploy/k8s/base/webapp.yaml](deploy/k8s/base/webapp.yaml), as the simulator's is in [deploy/k8s/base/machine-sim/template/machine-sim.yaml](deploy/k8s/base/machine-sim/template/machine-sim.yaml). [The build workflow](.github/workflows/images.yml) builds it, the machine simulator's, the hub's and the audit service's, for arm64 and amd64 and pushes them when anything under `cmd/`, `internal/` or `graph/` changes on `main`; the package is public, so the server pulls it without a login. Each image is tagged with a version, `1.0.<run number>`, and its commit. After new images are pushed, the same workflow opens a PR pinning all four; see below. The hub's pin is in [deploy/k8s/base/hub.yaml](deploy/k8s/base/hub.yaml), and the audit service's in [deploy/k8s/base/audit/audit.yaml](deploy/k8s/base/audit/audit.yaml).

#### How a Go change reaches the server

1. Merge the change to `main`. [images.yml](.github/workflows/images.yml) builds and pushes the images, if the change touched one of the paths it watches.
2. Its `pin` job then opens a PR updating the version and digest in all four files, using [scripts/pin-images.sh](scripts/pin-images.sh), and merges it.
3. It starts [deploy.yml](.github/workflows/deploy.yml), which deploys `main` to the server ([Automatic deploys](#automatic-deploys)).

To deploy by hand instead, pull `main` and run `scripts/aws-deploy.sh`.

`aws-deploy.sh` first runs [scripts/check-deploy-current.sh](scripts/check-deploy-current.sh), which stops the deploy unless your checkout is the latest `main`, with no changes to `deploy/` or `scripts/`, and every pinned image was built from the current code. To deploy anyway, such as to roll back:

```bash
SKIP_DEPLOY_CHECK=1 scripts/aws-deploy.sh
```

Two things open version bump PRs:

| | Covers | When | Set up in |
|---|---|---|---|
| The `pin` job | Our four images | Straight after each build | [images.yml](.github/workflows/images.yml), [scripts/pin-images.sh](scripts/pin-images.sh) |
| [Renovate](.github/renovate.json5) (hosted app) | Other images, Go modules, GitHub Actions, Terraform providers | On its schedule, every 4 hours | [renovate.json5](.github/renovate.json5) |

Renovate came first and opened the PRs for our own images too. It runs on a schedule, every 4 hours, so a pin PR didn't follow straight after a build, and the `pin` job replaced it for those. Renovate was already set up for them, so it's left in as a fallback, not because one was known to be needed; it may never be. There's no switch to turn the `pin` job off.

- **Renovate as a fallback:** if the pin job fails, tick the "factory images" box on the repo's Dependency Dashboard issue, and Renovate opens the PR on its next run. Re-running the failed job also works.
- **Back to Renovate only:** delete the `pin` job from `images.yml`, `dependencyDashboardApproval` from the "factory images" rule in `renovate.json5`, `scripts/pin-images.sh`, and the `github-actions[bot]` line in [claude-review.yml](.github/workflows/claude-review.yml). Then update this section and the comments that mention the job.
- **Repo setting:** Settings → Actions → General → "Allow GitHub Actions to create and approve pull requests" must be on, or the job can't open its PR. It uses the built-in `GITHUB_TOKEN`, so there's no secret to manage.
- **The pin PR:** the job merges it without waiting for workflows, and it gets no Claude review. If the merge fails, merge it by hand, which starts the deploy. The job rebuilds the `bot/pin-images` branch from `main` each time, so commits added to it by hand are lost. It never moves a pin to an older version, so to roll back, edit the pins in a PR of your own.
- **Adding or moving an image:** update the lists in `scripts/pin-images.sh`, and the matrix and digest lookup in `images.yml`.

With the graph loaded (next section), the page is at `https://<your subdomain>`. Only the web app is on the ingress: `/graphql`, `/admin` and `/alter` on the subdomain reach the web app's 404, never Dgraph.

The order and *Send job again* buttons are each rate-limited at the ingress to 10 presses a minute, burst 10, with each button's allowance shared by everyone, so a script can't fill the server's disk or keep sending a job. Past that, a press gets `429` until the allowance refills (about 6 seconds per press). The page keeps refreshing, and other paths aren't limited.

### The graph on AWS

Dgraph runs on the server just as on kind, but its `/admin` endpoint can drop everything, so it's never on the internet: no ingress, no open port. The only way in is a port-forward through the tunnel.

With the tunnel open, forward Dgraph in another terminal and leave it running:

```bash
scripts/aws-graph-forward.sh
```

It forwards to `http://localhost:18080`, not 8080, so kind's Dgraph can stay forwarded to 8080 at the same time. The port is what tells the two apart. The forward only listens on `127.0.0.1`, and it stops when the tunnel drops or the Dgraph pod restarts: start it again once the tunnel or the pod is back.

In a third terminal, load the schema and starting data. Running it again is safe, as on kind:

```bash
scripts/graph-load.sh aws
```

Query it the same way as on kind, with `graph_target aws` when signing in, and `localhost:18080` in place of `cluster-1:8080`. Point a GraphQL client at `http://localhost:18080/graphql`, or use curl:

```bash
jq -Rs '{query: .}' graph/queries/factory-layout.graphql | curl -sS -H "X-Dgraph-AccessToken: $TOKEN" -H 'Content-Type: application/json' --data-binary @- http://localhost:18080/graphql | jq
```

To drop everything on AWS and load the starting data again:

```bash
scripts/graph-reset.sh aws
```

`graph-reset.sh` doesn't ask before dropping everything. Each cluster's Dgraph has its own passwords, though, so `graph-reset.sh kind` can't sign in to AWS, even with `DGRAPH_URL` pointing there.

The data lives on a volume on the server's disk (k3s's `local-path` storage). It survives the pod restarting and the server stopping and starting, but not `scripts/aws-tf.sh destroy` or the server being replaced.

### Machines and Redpanda on AWS

`scripts/aws-deploy.sh` brings up Redpanda and the four simulators with the rest, pulling the simulator's image by its pinned digest. Redpanda has no login and, like Dgraph, isn't reachable from outside: no ingress, and 9092, 9644 and 8080 stay closed in the firewall. With the tunnel open, create the topics, pinned to the AWS context:

```bash
KUBE_CONTEXT=factory-aws scripts/redpanda-topics.sh
```

Then watch and start jobs as on kind, with `--context factory-aws` on each `kubectl`, after forwarding the simulator's port: `kubectl --context factory-aws -n factory port-forward svc/mixer-1 18083:8080`, and `18083` in place of `8083`. Redpanda Console isn't deployed there; `rpk` inside the pod is enough.

### Restate and the hub on AWS

`scripts/aws-deploy.sh` brings up the hub, from its pinned image, with Restate's service account and network policy. Restate itself comes from its Helm chart. With the tunnel open, the graph loaded and the topic created:

```bash
KUBE_CONTEXT=factory-aws scripts/restate-install.sh
```

```bash
KUBE_CONTEXT=factory-aws scripts/restate-setup.sh
```

Run the install script again after changing [deploy/restate/values.yaml](deploy/restate/values.yaml). After deploying a hub with a new or renamed handler, run the setup script again. [Following one update](#following-one-update) and [Breaking it on purpose](#breaking-it-on-purpose) work here too, with `--context factory-aws` on each `kubectl`, and the public page in place of the local one. The fixed ports are kind's only, so forward what you need, such as `kubectl --context factory-aws -n factory port-forward statefulset/restate 19070:9070`. Nothing about Restate or the hub is reachable from outside.

### The audit trail on AWS

`scripts/aws-deploy.sh` brings up PostgreSQL and the audit service with the rest, and neither is reachable from outside. On a new server the steps above are enough. To add it to a server that's already running, wait until no order is running and do these in order, with the tunnel open and the graph forwarded:

1. Merge the PR that pins the audit service's first image. Until then its pin is a placeholder that can't be pulled. If GitHub made the new `factory-audit` package private, make it public.
2. Make the missing passwords: `scripts/graph-secrets.sh aws`.
3. Create the topic: `KUBE_CONTEXT=factory-aws scripts/redpanda-topics.sh`.
4. Load the schema: `scripts/graph-load.sh aws`. This comes before the deploy, as the new hub's writes fail without the `changeNote` field. It also puts the stock back to its starting amounts.
5. Deploy: `scripts/aws-deploy.sh`.

To let the chat read the audit trail on a server that already has it:

1. **Before merging**, make the new password: `scripts/graph-secrets.sh aws`. The merge deploys by itself, and PostgreSQL and the audit service wait for it.
2. After that deploy, add the view and its user: `scripts/audit-views.sh aws`, with the tunnel open.
3. Merge the PR that pins the new images.

### Starting and stopping

The server is meant to run only while you're working on it:

```bash
scripts/aws-stop.sh
```

```bash
scripts/aws-start.sh
```

The IP and the disk survive a stop, so the subdomain, k3s and the page come back by themselves, a minute or two after `aws-start.sh` finishes. Stop it between orders, or [a job can be left stuck](#restarting-a-stuck-job).

On a stop, Kubernetes stops the pods before the server shuts down, giving them up to 25 seconds (graceful node shutdown, set up by `k3s-install.sh`). If the server was set up before that, rerun the install script once to turn it on; it restarts k3s but not the pods.

### Automatic deploys

[deploy.yml](.github/workflows/deploy.yml) runs after a change to `deploy/` reaches `main`, and after the pin job merges. It tells the server, through AWS Systems Manager, to clone `main` and run [scripts/server-deploy.sh](scripts/server-deploy.sh), which runs `aws-deploy.sh` there and waits for every rollout. GitHub stores no AWS keys (it signs in with OpenID Connect) and no port is opened.

The run's `deploy` job succeeding means the change is live. The job is skipped while the images for the latest code aren't pinned yet, and fails if the server is stopped: start it, then run the workflow again with `gh workflow run deploy.yml`.

**Still by hand:** the graph schema, topics, secrets, Restate's settings and registering new hub handlers. A change that needs one of these deploys as soon as it merges, so run the step straight after.

**What can deploy:** anything merged to `main`. The workflow's role can run commands as root on the server, so treat a change to a workflow with that in mind.

To set it up, once:

1. Create the roles, with the settings file in place. This needs permission to manage IAM:

   ```bash
   scripts/aws-tf.sh init
   ```

   ```bash
   scripts/aws-tf.sh apply
   ```

2. Give the server the two settings a deploy needs, and `jq`, then restart its Systems Manager agent so it picks up its new role:

   ```bash
   grep -E '^(FACTORY_DOMAIN|LETSENCRYPT_EMAIL)=' ~/.config/factory/settings.env | ssh -i ~/.ssh/factory_ed25519 ubuntu@<server IP> 'sudo install -d -m 700 /etc/factory && sudo tee /etc/factory/settings.env >/dev/null'
   ```

   ```bash
   ssh -i ~/.ssh/factory_ed25519 ubuntu@<server IP> 'sudo apt-get update && sudo apt-get install -y jq && sudo snap restart amazon-ssm-agent'
   ```

3. In the repo on GitHub, under Settings → Environments, make an environment called `production`. Under *Deployment branches and tags*, allow only `main`: without that, a workflow on any branch could take on the role. Add two secrets to the environment: `AWS_DEPLOY_ROLE_ARN` (from `scripts/aws-tf.sh output -raw deploy_role_arn`) and `AWS_REGION`.

### What it costs

Roughly $6 a month while stopped (the Elastic IP and the disk), plus about $0.07–0.08 for each hour it runs. Left running all month, it's about $55–65 plus tax. Prices vary by region; check the EC2 pricing page for yours.

### Things to know on AWS

- **When SSH or the tunnel stops working, your IP has probably changed.** See [When your IP changes](#when-your-ip-changes).
- **Never put Dgraph on the ingress.** It's reached only through a port-forward over the tunnel. Keep its Service `ClusterIP`, and keep 8080 and 9080 closed in the firewall.
- **Memory:** with the graph loaded, about 6.4 GiB of the server's 7.6 GiB is free. With everything running, the whole node uses about 2.8 GiB of that 7.6 GiB: the telemetry pod about 570 MiB, Redpanda about 330 MiB, Dgraph about 240 MiB, Restate about 220 MiB, PostgreSQL about 55 MiB, the hub about 30 MiB, the audit service about 7 MiB, the web app 5–7 MiB and each simulator about 2 MiB. Restate keeps memory after a busy spell, so check again once it has been up a while. There's no swap, so a pod that runs out is killed rather than slowing down: give each new pod a memory limit, as Dgraph has.
- **Never put Redpanda or the simulators on the ingress either.** Keep their Services `ClusterIP`, and 9092, 9644, 8080 and 8081 closed in the firewall.
- **Tearing it down:** `scripts/aws-tf.sh destroy` removes everything Terraform made. The Elastic IP is protected against that, so remove `prevent_destroy` from it in [deploy/aws/main.tf](deploy/aws/main.tf) first. Then delete the A record by hand, so your subdomain doesn't point at an IP AWS has handed to someone else.

## Layout

| Path | What's there |
| --- | --- |
| `deploy/kind/` | kind cluster config |
| `deploy/aws/` | Terraform for the AWS server, the k3s install script and the example settings file |
| `deploy/k8s/` | Kubernetes files: `base/` (Dgraph, Redpanda, the four simulators, the web app, Restate's service account and network policy, the hub, the audit service with its PostgreSQL, and the telemetry pod with its dashboards and alerts) plus a `local/` overlay (the locally built images and Redpanda Console) and an `aws/` one (the base plus the web app's HTTPS ingress, the buttons' rate limit and certificate issuers) |
| `deploy/restate/` | Settings for Restate's Helm chart |
| `cmd/webapp/` | The web app's `main.go` |
| `cmd/machine-sim/` | The machine simulator's `main.go` |
| `cmd/hub/` | The data hub's Go program: the server and the `Equipment`, `Order`, `Machine` and `JobCheck` handlers Restate calls |
| `cmd/audit/` | The audit service's `main.go` |
| `internal/audit/` | The audit trail: reads Dgraph's changes from Redpanda, saves them to PostgreSQL and works out a record's history |
| `internal/isa95/` | The mini ISA-95 service: checks a machine's update, writes it to the graph and matches it against the rules for its type of machine |
| `internal/workflows/` | What happens to an order: the stock check and splitting into batches and jobs, picking and claiming a machine's next job, recording what a job did, and completing the order |
| `internal/jobcheck/` | The stuck job check, an add-on to the hub: asks a job's machine what it's doing, marks what's wrong and sends a lost job again |
| `internal/dispatch/` | Sends a job to a machine, and asks what it's doing |
| `internal/sim/` | The simulator: its state, job timer and HTTP handlers |
| `internal/messages/` | The machine update message type |
| `internal/graph/` | A small GraphQL client for Dgraph, which signs in, labels requests and writes the note saved with each change |
| `internal/telemetry/` | Sends traces, logs and metrics to the telemetry pod, traces and logs labelled with the order and job |
| `internal/factorystats/` | The hub's metrics about orders and jobs |
| `internal/chat/` | The chat: Claude's instructions (`prompt.md`), its query tool and the chats in memory |
| `internal/web/` | The web app's sections: `erp/` (order button), `hub/` (state query), `factoryview/` (the factory view's state and tracing), `floor/` (the *Send job again* button), `history/` (the *Audit* tab's data) and `tabs/` (the pages, with a folder for each tab) |
| `build/` | The Dockerfile shared by the web app, the simulator, the hub and the audit service |
| `.github/workflows/` | Builds and pushes the web app's, simulator's, hub's and audit service's images, and runs the Go checks |
| `graph/` | GraphQL schema, seed data and example queries |
| `scripts/` | `cluster.sh` to claim, list and release kind clusters, `kind-cluster.sh`, which the kind scripts share, load and reset scripts for the graph, `graph-secrets.sh` and `graph-users.sh` for its passwords and users, `audit-views.sh` for the chat's view of the audit trail, `graph-login.sh`, which they share, `webapp-kind.sh`, `machine-sim-kind.sh`, `hub-kind.sh` and `audit-kind.sh` for the images on kind, `chat-key.sh` to put the chat's API key in the cluster, `redpanda-topics.sh` to create the topics, `restate-install.sh` and `restate-setup.sh` for Restate, `check-no-runs.sh` for the check before a hub deploy, `check-deploy-current.sh` for the check before an AWS deploy, `grafana.sh` to open Grafana, `server-deploy.sh` for the deploy workflow to run on the server, and the `aws-*` scripts for the server and for forwarding its graph |
| `docs/plan/` | Working plan and detailed stage plans |
| `docs/decisions.md` | Decision log |
