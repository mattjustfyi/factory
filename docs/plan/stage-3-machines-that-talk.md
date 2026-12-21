# Stage 3: machines that talk

Dec 21, 2026 · detailed plan for stage 3 of the [working plan](working-plan.md)

## Goal

Redpanda runs as one pod, and four machine simulators run as one pod each: Mixer 1, Oven 1, Mixer 2 and Oven 2. Each simulator has a "start job" endpoint. Called by hand with curl, it says it's running, waits 5 seconds, then says it's done, publishing each update to Redpanda keyed by its equipment ID. Nothing reads those messages yet. Stage 4 has Restate pass them to the mini ISA-95 service.

This is the "up" direction's first half: machine → message log. The other half, log → Restate → graph, is stage 4.

**Done when:** starting a job on each simulator by hand puts its messages on the topic, in order, keyed by the machine's ID, and you can see them with `rpk topic consume` (and in Redpanda Console on kind).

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

Decided for this stage:

- **One message per update, listing the readings that changed** (option A of three). For example `{"equipment": "mixer-1", "time": "…", "properties": {"state": "done", "jobOrder": "order-…-batch-03-mix"}}`. One message tells the whole story of a moment, so stage 4's service can do "set reading X on machine Y to Z" for each reading without piecing messages together. The other options were one message per reading (closest to real equipment, but the reader has to combine messages that can arrive in any order) and event messages like "job done" (clear to read, but each machine type then needs its own code). Moving to one message per reading later is in the working plan's additional ideas.
- **A simulator reports *running*, then *done*.** It sends *running* with the job ID as soon as it accepts a job, then *done* 5 seconds later, and stays *done* until it's given the next job, as many real machines stay "complete" until they're reset. So the data hub can see a job start as well as finish, which the page and the stall check (stage 11) need. Going back to *idle* is the data hub's business, if it's needed at all. Extra states such as *faulted* can come later.
- **Redpanda Console on kind only**, through a port-forward, as a learning aid. It costs the server nothing; on AWS, `rpk` inside the Redpanda pod is enough.
- **Kind first, then AWS.** Everything runs on kind first, then goes to AWS in this stage too, as stage 2 did, so memory problems on the 8 GB server show up now rather than in stage 4.

## Smaller choices (made here; easy to change)

- **Redpanda v26.3.2** (`redpandadata/redpanda`, latest, checked 2026-12-21), pinned by tag and multi-platform index digest, looked up again in step 1. Started with `redpanda start --mode dev-container --smp 1 --memory 1G --overprovisioned --rpc-addr 0.0.0.0:33145 --advertise-rpc-addr 127.0.0.1:33145`, one Kafka listener inside the cluster at `redpanda:9092`, advertised under that name. Topics are never auto-created (set by `redpanda-topics.sh`). The schema registry and HTTP proxy are left off. The admin API (9644) stays on for `rpk` and Console, behind the same network policy.
- **Pod limits.** Memory 1.5 GiB limit for the pod, of which Redpanda gets 1 GiB via `--memory` (Seastar needs headroom on top). Step 1 checks this holds, and step 8 measures it on AWS.
- **A volume.** A StatefulSet with one volume claim on the default storage class, like Dgraph, so messages survive a pod restart. In stage 4 Restate reads from where it left off, so losing the log on a restart would hide bugs.
- **One topic, `machine-updates`**, with 1 partition and 1 replica. Every machine writes to it, keyed by equipment ID. One partition keeps it simple and keeps the order the same across machines. Per-key order would hold with more partitions too. Topics aren't created automatically (`auto_create_topics_enabled` false, set by the script), so a typo can't make a new topic. `scripts/redpanda-topics.sh` creates it with `rpk` through `kubectl exec`, and running it twice is harmless.
- **Retention capped by size**, `retention.bytes` 256 MiB and 7 days, whichever comes first, so the log can't fill the server's disk. local-path storage ignores the volume's size, as stage 2 found with Dgraph.
- **Kafka client: franz-go** (`github.com/twmb/franz-go` v1.22.4, latest, checked 2026-12-21). Pure Go, no cgo, so the static distroless build still works. The first dependency outside the standard library, so the module gains a `go.sum`. The producer waits for the broker to confirm each message (`acks=all`, idempotent), so a "done" the simulator logged as sent really is on the topic.
- **One simulator program, four Deployments.** `cmd/machine-sim` reads `EQUIPMENT_ID` (`mixer-1` …) and `JOB_SECONDS` (5) from env vars. A kustomize patch per machine keeps the four Deployments short. Not a StatefulSet, since a pod's ordinal would then decide which machine it is.
- **The simulator's API.** `POST /jobs` with `{"jobOrder": "…"}` starts a job: 202 if accepted, 409 if it's already running one. `GET /status` returns its current state and job, for checking by hand. `/healthz` for the readiness probe. A job that's interrupted by the pod stopping is simply lost; the stall check (stage 11) is what notices that. The request body is capped at 1 KiB, `jobOrder` must be 1–128 characters of letters, digits, `-`, `_` and `.`, and unknown fields are refused (400), so a bad caller can't fill the topic with large messages.
- **Publishing fails loudly.** If Redpanda doesn't confirm a message, the simulator logs it and retries a few times, then gives up and stays in its current state. A real machine doesn't wait for the network either.
- **Its own image**, `ghcr.io/mattjustfyi/factory-machine-sim`, built like the web app's: distroless, non-root, arm64 and amd64, by GitHub Actions on pushes to `main` that change its code. The Dockerfile and workflow are shared, with the program as a build argument, rather than copied. Kind gets a local build through `scripts/machine-sim-kind.sh`.
- **Network policies, by pod label.** Redpanda accepts Kafka (9092) and admin (9644) traffic only from the simulators and, on kind, Console. The simulators accept traffic on 8080 from no pod yet. Stage 4 adds Restate to both lists. The web app, the one public pod, is left out of both, so a bug in it or a takeover of it can't write to Redpanda, change its settings or start jobs. Curl by hand goes through `kubectl port-forward`, which bypasses the pod network, and `rpk` runs inside the Redpanda pod itself. Like Dgraph's policy, each one must match its pods' labels, or it selects nothing and leaves them open.
- **Simulator pods.** Restricted security context, read-only root filesystem, no service account token, memory 16 MiB requested and 64 MiB limit.

## Message sketch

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
| `deploy/k8s/local/redpanda-console.yaml` | Console Deployment and Service |
| `cmd/machine-sim/main.go` | Reads its settings, starts the HTTP server and the Kafka producer, shuts down cleanly on SIGTERM |
| `internal/sim/` | The simulator: its state, the job timer and the HTTP handlers |
| `internal/messages/` | The machine update message type, with JSON tests |
| `build/go-service.Dockerfile` | Was `webapp.Dockerfile`, now builds any program in `cmd/` |
| `.github/workflows/images.yml` | Was `webapp-image.yml`, now builds the web app and the simulator |
| `scripts/redpanda-topics.sh` | Creates `machine-updates` with its settings |
| `scripts/machine-sim-kind.sh` | Builds the simulator image locally, loads it into kind and restarts the four pods |
| `README.md` | Running Redpanda and the simulators, and watching the messages |

## Steps

1. ✅ **Check the images.** Redpanda v26.3.2 and Console v3.15.0 (latest, checked 2026-12-21): confirm both are built for arm64, look up their multi-platform index digests, and check Redpanda runs under the restricted security level with a read-only root filesystem. `rpk` writes its config to `/etc/redpanda` on start, so that likely needs an `emptyDir` as well as the data volume. Run Redpanda once with Docker in dev-container mode and note its memory at rest.

   *Result (2026-12-21):* both images are multi-platform (arm64 and amd64).
   - Redpanda: `redpandadata/redpanda:v26.3.2@sha256:ba4172f2ca0b196344b96a41e0ce557ddd3fab46523b0724df313ab87886ecdd`
   - Console: `redpandadata/console:v3.15.0@sha256:aa055a971965606f89c00cc2367e38c95f93f0cb3a4ff96701cbb117af8e23f8`
   - Redpanda runs as uid 101 with a read-only root filesystem, all capabilities dropped and a 1.5 GiB limit, **with** an `emptyDir` on `/etc/redpanda`. It exits without it. Only the data directory (the volume) and `/etc/redpanda` need to be writable.
   - Startup needs `--rpc-addr 0.0.0.0:33145 --advertise-rpc-addr 127.0.0.1:33145`, since the internal address can't be left as 0.0.0.0. Fine for one broker.
   - Memory at rest in Docker: about 178 MiB, much less than the 1 GiB the plan expected. Step 2 shows what Kubernetes reports, and step 8 what AWS does.
2. ✅ **Redpanda on kind.** The StatefulSet, Service, network policy and `redpanda-topics.sh`. Apply, wait for it to be ready, create the topic, then produce and consume a test message with `rpk` through `kubectl exec`. Delete the pod and check the message is still there.

   *Result (2026-12-21):*
   - Works as planned: a keyed test message was still there after deleting the pod, and the topic has 1 partition, 1 replica and the retention limits. Running `redpanda-topics.sh` twice is harmless.
   - **Changed: auto-create is switched off by the script, not at startup.** `auto_create_topics_enabled` is a cluster setting, and the start command refuses `--set` for it. `redpanda-topics.sh` sets it with `rpk cluster config set`, which is kept in the volume. A typo'd topic is refused (`UNKNOWN_TOPIC_OR_PARTITION`).
   - **Changed: no `command:` in the pod.** The image's entrypoint turns `redpanda start …` into `rpk`'s wrapper, which knows `--mode`; overriding the command made it fail on that flag.
   - **Network policy:** Redpanda itself is on the allowed list too, as `rpk` inside the pod reaches the broker through its advertised `redpanda:9092` name. A throwaway pod labelled `app=webapp` timed out on 9092, and one labelled `app=machine-sim` got through.
   - Memory at rest on kind: about 188 MiB (cgroup), like Docker. Step 8 measures AWS.
   - `kubectl exec` needs `-i` to pipe a message into `rpk topic produce`.
3. ✅ **Message type.** `internal/messages` with its JSON tests.
4. ✅ **Simulator.** `cmd/machine-sim` and `internal/sim`, with tests for the state changes (idle → running → done, 409 while running) using a fake publisher.
5. ✅ **Image and pipeline.** Turn the web app's Dockerfile and workflow into shared ones and add the simulator. Build both images on the VM, check the web app's is unchanged in size and user. The workflow only pushes from `main`, so, as in stage 2, the digest pin for AWS followed in a second PR (see step 6).
6. ✅ **Simulators on kind.** The four Deployments, their Services and network policy, and `machine-sim-kind.sh`. Port-forward to `mixer-1`, start a job with curl, and watch `rpk topic consume machine-updates` show *running* then *done* with key `mixer-1`. Repeat for all four, two at once, and check a second start while running gets 409, and an oversized or malformed request gets 400. Check the web app's pod can't reach Redpanda or a simulator.

   *Result (2026-12-21):*
   - All four simulators ran from `deploy/k8s/base/machine-sim/`, started together with curl through `kubectl port-forward`. `rpk topic consume` showed *running* then *done*, five seconds apart, keyed `mixer-1`, `oven-1`, `mixer-2` and `oven-2`.
   - A second start while running got 409. A malformed body, an unknown field, a `jobOrder` with a space and `!`, and a 2,000-character one all got 400.
   - Throwaway pods in `factory` (labelled by hand) show the policies work: `app=machine-sim` reached Redpanda on 9092 and 9644, while `app=webapp` was blocked from both and from the simulators' 8080, as was `app=machine-sim` and an unlabelled pod. Redpanda's policy from step 2 already listed `app: machine-sim`.
   - **Changed: one directory per machine, not patches in the base kustomization.** kustomize patches can't copy a resource, so `base/machine-sim/template/` holds the Deployment and Service and `mixer-1/`, `oven-1/`, `mixer-2/` and `oven-2/` each patch in their name and `EQUIPMENT_ID` and add an `equipment` label (also on the Service's selector). All four keep `app: machine-sim`, which the policies select.
   - **Follow-up, done:** the base image was `factory-machine-sim:main`, unpinned, until the images workflow had pushed one from `main`. It's now pinned by commit tag and index digest (`02d0d5b…`, arm64 and amd64, checked 2026-12-21), as stage 2 did for the web app. The kind overlay still swaps in the local build.
   - Not checked: `kubectl top` (no metrics server on kind), so memory use is left for step 8.
7. ✅ **Console on kind.** Deploy it, port-forward and find the same messages.

   *Result (2026-12-21):*
   - Console v3.15.0 (still the latest) runs from `deploy/k8s/local/redpanda-console.yaml`, which only the kind overlay includes, so it never reaches AWS. Restricted security context, read-only root filesystem (uid 100), 256 MiB limit, config from a ConfigMap.
   - Its logs show it connected to the broker, with one topic, and loaded the cluster's licence through the admin API, so both 9092 and 9644 work through the network policy. A throwaway pod labelled `app=webapp` was still blocked from 9092, and (after review) from Console itself: Console has its own deny-all ingress policy, and a port-forward still works. It also has a liveness probe.
   - **Changed: the kind overlay now sets `namespace: factory`.** Without it the Console objects landed in `default`, since the base's namespace only covers the base's own resources.
   - Not checked by eye: the UI itself (the page served 200), so open `kubectl -n factory port-forward svc/redpanda-console 8082:8080` and browse to `http://localhost:8082` to see the messages. The simulators don't exist yet, so only the hand-made test messages are there.
8. ✅ **On AWS.** Deploy with `aws-deploy.sh`, create the topic over the tunnel, and repeat step 6. Check from outside that 9092 and 9644 don't answer, and that the public subdomain has no route to Redpanda or the simulators. Measure memory with `kubectl top` and note it under "Things to know".

   *Result (2026-12-21):*
   - `aws-deploy.sh` brought up Redpanda and the four simulators with no changes to the files. The images pulled from GitHub Container Registry by their pinned digests, and all pods were ready within about 30 seconds. `redpanda-topics.sh` made the topic over the tunnel.
   - Started all four jobs together with curl through `kubectl port-forward`. `rpk topic consume` showed *running* then *done* five seconds later for each, keyed `mixer-1`, `oven-1`, `mixer-2` and `oven-2`. A second start while running got 409, and a malformed body, an unknown field and a 2,000-character `jobOrder` all got 400.
   - From outside the server, ports 9092, 9644, 8080 and 33145 time out (like any closed port), and the public subdomain returns 404 for `/redpanda`, `/mixer-1`, `/jobs`, `/status` and similar. Nothing in the services or ingresses is public.
   - The network policies are enforced by k3s: throwaway pods labelled `app=webapp` were blocked from Redpanda (9092, 9644) and a simulator (8080), while `app=machine-sim` reached Redpanda and was blocked from the simulators.
   - **Memory** (`kubectl top`, nothing running): Redpanda 181 MiB, Dgraph 227 MiB, each simulator about 2 MiB, the web app 5 MiB. The whole node was at 2.2 GiB of 8 GiB (28%). Redpanda didn't take its 1 GiB up front, so the "Things to know" note below is updated.
9. ✅ **Docs.** README sections and the layout table.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Talk to Redpanda with `rpk`.** `kubectl exec` into the Redpanda pod, then `rpk cluster info`, `rpk topic list`, `rpk topic describe machine-updates`. Produce a message by hand with a key, and consume it from the start.
- **Start a job by hand.** Port-forward to a simulator, `curl -X POST …/jobs`, and watch `rpk topic consume machine-updates -f '%k %v\n'` in another terminal. Try starting a second job while the first runs.
- **See the key at work.** Start jobs on two machines at once and look at the partition, offset and key of each message. Think about what stage 4's "one update at a time per machine" will do with them.
- **Kill Redpanda mid-job.** Delete the Redpanda pod while a simulator is running a job, and see what the simulator logs and whether the *done* message arrives.
- **Read the consumer's position.** Consume with a group name (`-g demo`), stop, start a job, consume again and see it pick up only the new messages. Then `rpk group describe demo`. This is what Restate does for you in stage 4.
- **Optional:** browse the same messages in Redpanda Console.

## Things to know

- **Redpanda has no auth here.** No SASL, no TLS: anything that reaches port 9092 can read, write or delete topics, and the admin API (9644) can change the broker's settings. That's fine inside the cluster behind the network policy, as with Dgraph. It must never be on the ingress or a NodePort.
- **Advertised address.** Kafka clients connect to whatever address the broker advertises, not the one they first dialled. It advertises `redpanda:9092`, a name that only works inside the cluster, so a client on the VM through `kubectl port-forward` would connect once and then fail. Use `rpk` inside the pod, or run the client in the cluster. A second listener for port-forwarding could be added if it's needed.
- **Dev-container mode trades safety for speed.** It turns off `fsync` on every write, among other things, so a crash of the server (not just the pod) can lose the last few messages. Fine for a demo; stage 15's "crash a pod mid-order" should crash a pod, not the node.
- **Memory.** Measured on AWS at rest: Redpanda about 180 MiB (not the 1 GiB the `--memory` flag allows), Dgraph about 230 MiB, and the whole node 2.2 GiB of 8 GiB. It may grow under load. Restate in stage 4 is the next large pod.
- **The simulators don't check the graph.** They accept any job ID, real or not. Checking that a job exists and is for that machine is the data hub's job, from stage 4.
- **Nothing reads the topic yet.** Messages pile up until the retention limit drops the oldest. Stage 4's Restate subscription can start from the beginning or the end; that's its choice to make.

## Out of scope for this stage

- Restate, and anything reading the topic (stage 4).
- Machine state in the graph changing (stage 4) and rules (stage 5).
- Showing simulator activity on the page (stages 7 and 9).
- Raw tag names and value conversion (stage 13); the dispatch topic (stage 12).
- Redpanda's schema registry, HTTP proxy, TLS and SASL.
- Helm.
