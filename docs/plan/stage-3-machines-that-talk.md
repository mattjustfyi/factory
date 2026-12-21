# Stage 3: machines that talk

Dec 21, 2026 · detailed plan for stage 3 of the [working plan](working-plan.md)

## Goal

Redpanda runs as one pod, and four machine simulators run as one pod each: Mixer 1, Oven 1, Mixer 2 and Oven 2. Each simulator has a "start job" endpoint. Called by hand with curl, it says it's running, waits 5 seconds, then says it's done, publishing each update to Redpanda keyed by its equipment ID. Nothing reads those messages yet. Stage 4 has Restate pass them to the mini ISA-95 service.

This is the "up" direction's first half: machine → message log. The other half, log → Restate → graph, is stage 4.

**Done when:** starting a job on each simulator by hand puts its messages on the topic, in order, keyed by the machine's ID, and you can see them with `rpk topic consume` (and in Redpanda Console, if it's added).

## Decisions

### Decided

From the working plan and earlier stages:

- **Redpanda runs as one plain pod in dev-container mode**: one broker, no TLS, about 1 GB of memory. Not its Helm chart, which defaults to a three-broker cluster.
- **One simulator pod per machine (4).** Each gets "start job N" over plain HTTP, waits a few seconds and reports in. The simulators also play the agent's part by publishing straight to Redpanda. In stage 4, workflows call the same endpoint through Restate. Stage 12 replaces that with a dispatch topic.
- **Messages are keyed by equipment ID.** Restate's Kafka subscription (stage 4) uses the key as the virtual object key, so each machine's updates are handled in order, one at a time.
- **The simulator echoes back the job ID it was given**, as a PLC would. The batch, order, line and materials are looked up in the graph later, not carried in the message.
- **Machine readings are named values defined by the machine type** (stage 1a): a mixer and an oven each have `state` (idle, running, done) and `jobOrder`. The mini ISA-95 service (stage 4) only ever does "set reading X on machine Y to Z", and refuses names that aren't on the type's list. Machines talk in these standard names until data source bindings (stage 13).
- **Every pod passes the restricted pod security level**, every image is pinned by tag and multi-platform index digest, and every pod has a memory limit, since the server has no swap.
- **Only the web app is public.** Redpanda has no login, like Dgraph: it's a ClusterIP service behind a network policy, never on the ingress, and its ports stay closed in the AWS firewall.

### Open: for Matt

1. **What a machine update looks like.** This is the shape stage 4's service reads and stage 13 later translates into, so it matters more than the rest.
   - **A. Readings, the way the graph stores them (suggested).** One message per update, listing the readings that changed: `{"equipment": "mixer-1", "time": "…", "properties": {"state": "done", "jobOrder": "order-…-batch-03-mix"}}`. Stage 4's service loops over them and does "set reading X on machine Y to Z" for each, with no code per machine type. This matches stage 1a's choice and the data hub, where machines report tag values, not events.
   - **B. One message per reading**: `{"equipment": "mixer-1", "property": "state", "value": "done"}`, closest to how a real agent sends one tag at a time. But the job ID and the state then come in separate messages, so the service has to cope with seeing one without the other.
   - **C. Events**: `{"equipment": "mixer-1", "event": "jobDone", "jobOrder": "…"}`. Easiest to read, but it pushes machine-specific meaning into the messages and away from the "readings plus rules" design.
2. **Which updates a simulator sends.** Suggested: *running* (with the job ID) as soon as it accepts a job, then *done* 5 seconds later, and it stays *done* until it's given the next job. Setting it back to *idle* is then the data hub's job, or never needed. Alternatively it could report only *done*, or go *done* then *idle* by itself.
3. **Redpanda Console.** Console is a web UI for browsing topics and messages. `rpk topic consume` already covers the "done when". Options: **(a) kind only (suggested)**, through a port-forward, as a learning aid that costs the server nothing; (b) on kind and AWS, through the SSH tunnel like Dgraph, using about 100–200 MB more on the server; (c) not at all, `rpk` only.
4. **AWS in this stage, or kind only?** Suggested: **both**, as stage 2 did, so memory problems on the 8 GB server show up now rather than in stage 4. Redpanda is the largest new pod. Kind only would make this stage shorter and leave AWS for stage 4.

## Smaller choices (made here; easy to change)

- **Redpanda v26.3.2** (`redpandadata/redpanda`, latest, checked 2026-12-21), pinned by tag and multi-platform index digest, looked up again in step 1. Started with `redpanda start --mode dev-container --smp 1 --memory 1G --overprovisioned`, one Kafka listener inside the cluster at `redpanda:9092`, advertised under that name. The schema registry and HTTP proxy are left off. The admin API (9644) stays on for `rpk` and Console, behind the same network policy.
- **Pod limits.** Memory 1.5 GiB limit for the pod, of which Redpanda gets 1 GiB via `--memory` (Seastar needs headroom on top). Step 1 checks this holds, and step 8 measures it on AWS.
- **A volume.** A StatefulSet with one volume claim on the default storage class, like Dgraph, so messages survive a pod restart. In stage 4 Restate reads from where it left off, so losing the log on a restart would hide bugs.
- **One topic, `machine-updates`**, with 1 partition and 1 replica. Every machine writes to it, keyed by equipment ID. One partition keeps it simple and keeps the order the same across machines. Per-key order would hold with more partitions too. Topics aren't created automatically (`auto_create_topics_enabled: false`), so a typo can't make a new topic. `scripts/redpanda-topics.sh` creates it with `rpk` through `kubectl exec`, and running it twice is harmless.
- **Retention capped by size**, `retention.bytes` 256 MiB and 7 days, whichever comes first, so the log can't fill the server's disk. local-path storage ignores the volume's size, as stage 2 found with Dgraph.
- **Kafka client: franz-go** (`github.com/twmb/franz-go` v1.22.4, latest, checked 2026-12-21). Pure Go, no cgo, so the static distroless build still works. The first dependency outside the standard library, so the module gains a `go.sum`. The producer waits for the broker to confirm each message (`acks=all`, idempotent), so a "done" the simulator logged as sent really is on the topic.
- **One simulator program, four Deployments.** `cmd/machine-sim` reads `EQUIPMENT_ID` (`mixer-1` …) and `JOB_SECONDS` (5) from env vars. A kustomize patch per machine keeps the four Deployments short. Not a StatefulSet, since a pod's ordinal would then decide which machine it is.
- **The simulator's API.** `POST /jobs` with `{"jobOrder": "…"}` starts a job: 202 if accepted, 409 if it's already running one. `GET /status` returns its current state and job, for checking by hand. `/healthz` for the readiness probe. A job that's interrupted by the pod stopping is simply lost; the stall check (stage 11) is what notices that.
- **Publishing fails loudly.** If Redpanda doesn't confirm a message, the simulator logs it and retries a few times, then gives up and stays in its current state. A real machine doesn't wait for the network either.
- **Its own image**, `ghcr.io/mattjustfyi/factory-machine-sim`, built like the web app's: distroless, non-root, arm64 and amd64, by GitHub Actions on pushes to `main` that change its code. The Dockerfile and workflow are shared, with the program as a build argument, rather than copied. Kind gets a local build through `scripts/machine-sim-kind.sh`.
- **Network policies.** Redpanda accepts Kafka (9092) and admin (9644) traffic only from pods in `factory`. The simulators accept traffic on 8080 only from pods in `factory`. Curl by hand goes through `kubectl port-forward`, which bypasses the pod network.
- **Simulator pods.** Restricted security context, read-only root filesystem, no service account token, memory 16 MiB requested and 64 MiB limit.

## Message sketch

Assuming option A in open decision 1:

| Field | Example | Notes |
| --- | --- | --- |
| Key | `mixer-1` | The equipment ID, as in the graph |
| `equipment` | `mixer-1` | Same as the key, so a message makes sense on its own |
| `time` | `2026-12-21T14:25:01.042Z` | When the machine saw the change, UTC to the millisecond |
| `properties` | `{"state": "done", "jobOrder": "order-…-batch-03-mix"}` | Reading name → value, using the class property names from the graph. All values are strings for now |

The Go type lives in `internal/messages`, shared by the simulators now and the mini ISA-95 service in stage 4.

## Files

| File | What it is |
| --- | --- |
| `deploy/k8s/base/redpanda.yaml` | StatefulSet (1 replica, volume claim, readiness probe, memory limit) and ClusterIP Service on 9092 and 9644 |
| `deploy/k8s/base/redpanda-network-policy.yaml` | Who can reach Redpanda |
| `deploy/k8s/base/machine-sim.yaml` | The simulator Deployment and Service, used as the template for all four |
| `deploy/k8s/base/machine-sim-network-policy.yaml` | Who can reach the simulators |
| `deploy/k8s/base/kustomization.yaml` | Adds the above, with one patch per machine |
| `deploy/k8s/local/redpanda-console.yaml` | Console Deployment and Service (if decision 3 says so) |
| `cmd/machine-sim/main.go` | Reads its settings, starts the HTTP server and the Kafka producer, shuts down cleanly on SIGTERM |
| `internal/sim/` | The simulator: its state, the job timer and the HTTP handlers |
| `internal/messages/` | The machine update message type, with JSON tests |
| `build/go-service.Dockerfile` | Was `webapp.Dockerfile`, now builds any program in `cmd/` |
| `.github/workflows/images.yml` | Was `webapp-image.yml`, now builds the web app and the simulator |
| `scripts/redpanda-topics.sh` | Creates `machine-updates` with its settings |
| `scripts/machine-sim-kind.sh` | Builds the simulator image locally, loads it into kind and restarts the four pods |
| `README.md` | Running Redpanda and the simulators, and watching the messages |

## Steps

1. **Check the images.** Redpanda v26.3.2 and Console v3.15.0 (latest, checked 2026-12-21): confirm both are built for arm64, look up their multi-platform index digests, and check Redpanda runs under the restricted security level with a read-only root filesystem. `rpk` writes its config to `/etc/redpanda` on start, so that likely needs an `emptyDir` as well as the data volume. Run Redpanda once with Docker in dev-container mode and note its memory at rest.
2. **Redpanda on kind.** The StatefulSet, Service, network policy and `redpanda-topics.sh`. Apply, wait for it to be ready, create the topic, then produce and consume a test message with `rpk` through `kubectl exec`. Delete the pod and check the message is still there.
3. **Message type.** `internal/messages` with its JSON tests.
4. **Simulator.** `cmd/machine-sim` and `internal/sim`, with tests for the state changes (idle → running → done, 409 while running) using a fake publisher.
5. **Image and pipeline.** Turn the web app's Dockerfile and workflow into shared ones and add the simulator. Build both images on the VM, check the web app's is unchanged in size and user. The workflow only pushes from `main`, so, as in stage 2, the digest pin for AWS follows in a second PR.
6. **Simulators on kind.** The four Deployments, their Services and network policy, and `machine-sim-kind.sh`. Port-forward to `mixer-1`, start a job with curl, and watch `rpk topic consume machine-updates` show *running* then *done* with key `mixer-1`. Repeat for all four, two at once, and check a second start while running gets 409.
7. **Console** (if decision 3 says so). Deploy it, port-forward and find the same messages.
8. **On AWS** (if decision 4 says so). Deploy with `aws-deploy.sh`, create the topic over the tunnel, and repeat step 6. Check from outside that 9092 and 9644 don't answer, and that the public subdomain has no route to Redpanda or the simulators. Measure memory with `kubectl top` and note it under "Things to know".
9. **Docs.** README sections and the layout table.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Talk to Redpanda with `rpk`.** `kubectl exec` into the Redpanda pod, then `rpk cluster info`, `rpk topic list`, `rpk topic describe machine-updates`. Produce a message by hand with a key, and consume it from the start.
- **Start a job by hand.** Port-forward to a simulator, `curl -X POST …/jobs`, and watch `rpk topic consume machine-updates -f '%k %v\n'` in another terminal. Try starting a second job while the first runs.
- **See the key at work.** Start jobs on two machines at once and look at the partition, offset and key of each message. Think about what stage 4's "one update at a time per machine" will do with them.
- **Kill Redpanda mid-job.** Delete the Redpanda pod while a simulator is running a job, and see what the simulator logs and whether the *done* message arrives.
- **Read the consumer's position.** Consume with a group name (`-g matt`), stop, start a job, consume again and see it pick up only the new messages. Then `rpk group describe matt`. This is what Restate does for you in stage 4.
- **Optional:** browse the same messages in Redpanda Console.

## Things to know

- **Redpanda has no auth here.** No SASL, no TLS: anything that reaches port 9092 can read, write or delete topics, and the admin API (9644) can change the broker's settings. That's fine inside the cluster behind the network policy, as with Dgraph. It must never be on the ingress or a NodePort.
- **Advertised address.** Kafka clients connect to whatever address the broker advertises, not the one they first dialled. It advertises `redpanda:9092`, a name that only works inside the cluster, so a client on the VM through `kubectl port-forward` would connect once and then fail. Use `rpk` inside the pod, or run the client in the cluster. A second listener for port-forwarding could be added if it's needed.
- **Dev-container mode trades safety for speed.** It turns off `fsync` on every write, among other things, so a crash of the server (not just the pod) can lose the last few messages. Fine for a demo; stage 15's "crash a pod mid-order" should crash a pod, not the node.
- **Memory.** Redpanda takes the memory it's given up front, rather than growing into it, so `kubectl top` shows close to 1 GiB from the start. Dgraph uses about 0.25–0.4 GiB on AWS and the node at 2 GiB of 8 (stage 2), so Redpanda fits, but Restate in stage 4 is the next large pod.
- **The simulators don't check the graph.** They accept any job ID, real or not. Checking that a job exists and is for that machine is the data hub's job, from stage 4.
- **Nothing reads the topic yet.** Messages pile up until the retention limit drops the oldest. Stage 4's Restate subscription can start from the beginning or the end; that's its choice to make.

## Out of scope for this stage

- Restate, and anything reading the topic (stage 4).
- Machine state in the graph changing (stage 4) and rules (stage 5).
- Showing simulator activity on the page (stages 7 and 9).
- Raw tag names and value conversion (stage 13); the dispatch topic (stage 12).
- Redpanda's schema registry, HTTP proxy, TLS and SASL.
- Helm.
