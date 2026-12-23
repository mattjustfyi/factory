# Stage 4: Restate connects the two halves

Dec 22, 2026 · detailed plan for stage 4 of the [working plan](working-plan.md)

## Goal

Restate runs as one pod, and a new Go program, the hub, runs as another. When a machine reports in, Restate takes the message from Redpanda and hands it to the mini ISA-95 service inside the hub, which writes the machine's new state to the graph. The page already shows machine state from the graph, so it changes by itself.

This finishes the "up" direction: machine → message log → Restate → mini ISA-95 service → graph. Rules and workflows that react to the change come later (stage 6).

**Done when:** starting a job by hand on any simulator turns that machine to *running* and then *done* on the page, on kind and on AWS, and updates sent while the graph is down arrive once it's back.

## Decisions

### Decided

From the working plan and earlier stages:

- **Restate is installed from its public Helm chart**, as a single node.
- **The mini ISA-95 service and the workflows share one Go program** for now: `cmd/hub`. Splitting them later is easy.
- **One update at a time per machine.** Messages are keyed by equipment ID, and Restate uses the key as the virtual object key.
- **The service only ever does "set reading X on machine Y to Z"**, and refuses a reading that isn't on the machine type's list (stage 1a). Nothing in it is specific to mixers or ovens.
- **Working out which machine and which reading a message is about happens in one place**, so stage 13 can swap it for a lookup of the machine's own tag names.
- **Machine messages stay simple.** The hub turns them into ISA-95 records; machines don't send ISA-95.
- **Every pod passes the restricted pod security level**, every image is pinned by tag and index digest, and every pod has a memory limit.
- **Only the web app is public.** Restate has no login on its ports either.
- **Kind first, then AWS.**

Decided for this stage (Matt, 2026-12-22):

- **Restate reads Redpanda itself**, through its built-in Kafka subscription. [Restate's docs](https://docs.restate.dev/services/invocation/kafka) call this the old support, to be removed in a future release (no date given), and recommend a [separate container](https://docs.restate.dev/services/integrations/kafka) instead. But nothing here is built for the long term, and a separate container teaches or shows nothing extra, especially as we'd have to build it ourselves: every published tag is amd64 only (checked 2026-12-22), and our server is ARM.
- **An update for a job the graph doesn't know is recorded, with a warning in the log.** The machine really is running, so the graph says so, and jobs typed by hand such as `test-job-1` work. The other option was to refuse it, which would show a busy machine as idle. Checking that a job was meant for *that* machine has to wait: a job order's machine is empty until something sends it (stage 5).

## Smaller choices (made here; easy to change)

- **Restate v1.8.2** (server image and Helm chart, latest, checked 2026-12-22), built for arm64 and amd64, index digest `sha256:e36a85cb39cd009da34614ed548fc1047b990e1dbb62ad8fe6dfb81858c9f458`. **Go SDK v1.2.1** (`github.com/restatedev/sdk-go`, latest, checked 2026-12-22). Look both up again in step 1.
- **Restate goes in the `factory` namespace**, so the existing pod security level and network policy style apply to it. The chart is installed by a script with a values file, not by `kubectl apply -k`, much as cert-manager is on AWS.
- **Memory: 2 GiB limit, and a 250m CPU request.** The chart asks for 8 GiB and 4 CPUs, but Restate's [v1.6.0 release notes](https://github.com/restatedev/restate/blob/v1.8.2/release-notes/v1.6.0.md) say that's "sized for production workloads". Before that the chart's limit was 3 GiB, which the notes still offer for development. Start with 512 MiB for its database (`RESTATE_ROCKSDB_TOTAL_MEMORY_SIZE`; anything under 256 MiB is raised to that), 256 MiB for its query engine, 128 MiB for its log cache and 256 MiB for the part that calls handlers. That's about 1.1 GiB, leaving about 900 MiB for everything else. Nobody seems to have published figures for a small, quiet server, so step 1 measures it. If 2 GiB is tight, go to 3 GiB.
- **4 partitions instead of 24.** Restate splits its work into partitions, and its docs suggest about 2 per CPU core; the server has 2 cores. This can't be changed later without starting Restate from empty, so set it before the first start.
- **Telemetry off** (`RESTATE_DISABLE_TELEMETRY=true`). Restate sends usage data to its makers by default, and this server has no reason to.
- **A 5 GiB volume**, where Restate keeps its queue and history. Finished calls are kept for 24 hours (the default), which is handy for looking back at what happened.
- **One virtual object, `Equipment`, with one handler, `Update`.** It reads the machine and its allowed readings from the graph, checks the message, then writes. Each graph call is its own recorded step (`restate.Run`), so both show up in Restate's page.
- **The service hands back what changed.** For each reading, `internal/isa95` returns the old and new value to the `Update` handler, which logs them (`mixer-1 state: running → done`). Nothing acts on them in this stage. Stage 6's rules need both to tell a change from a repeat, as [Rhize's rules do](../research/rhize.md#one-event-end-to-end).
- **No state kept in Restate.** The graph is the only place machine state lives. Restate only holds the queue and the history.
- **Two kinds of failure.** If the graph can't be reached, return a normal error and Restate keeps retrying. If the message itself is bad (unknown machine, unknown reading, broken JSON, key and equipment that don't match), return a *terminal* error: it's logged, shown as failed in Restate, and the next message goes ahead. Otherwise one bad message would hold up that machine for good.
- **Read the topic from the beginning** (`auto.offset.reset=earliest`) with a fixed group name, so nothing sent before Restate was set up is missed. Old test messages get replayed in order, and the last one wins.
- **A setup script, `scripts/restate-setup.sh`**, tells Restate where the hub is, and where Redpanda is, and creates the subscription. It uses the `restate` command inside the Restate pod, as `redpanda-topics.sh` uses `rpk`. Running it twice must not make a second subscription.
- **The hub's image**, `ghcr.io/mattjustfyi/factory-hub`, uses the shared Dockerfile and workflow, and joins the pin job.
- **Our own HTTP server around the SDK.** The SDK's own `Start` speaks only HTTP/2, and Kubernetes health checks use HTTP/1.1. The hub uses the SDK's handler in a server that allows both, with a clean shutdown like the other programs. The SDK already answers `/health`.
- **Network policies:**

  | Pod | Lets in |
  | --- | --- |
  | Redpanda | Adds Restate, on the Kafka port (9092) only, not the admin port |
  | Restate | No other pod yet. Stage 5 adds the web app, on 8080. The admin port (9070) stays closed to every pod |
  | Hub | Restate only, on 9080 |
  | Machine simulators | Still nobody (see below) |

- **The simulators stay closed in this stage.** The working plan said to let Restate reach them here. But Restate never calls a machine: it calls the hub's handlers, and the hub makes the HTTP request. Nothing does that until start order hands out the first job, so stage 5 lets the *hub* in. The working plan now says so.

## Files

| File | What it is |
| --- | --- |
| `deploy/restate/values.yaml` | Helm settings: pinned image, memory, volume, security context |
| `scripts/restate-install.sh` | Installs or upgrades the chart at a pinned version, on the cluster named by `KUBE_CONTEXT` |
| `.github/renovate.json5` | Tracks Restate's image and chart version |
| `scripts/restate-setup.sh` | Registers the hub and Redpanda with Restate and creates the subscription |
| `deploy/k8s/base/restate.yaml` | Restate's network policy, and a service account with no Kubernetes API token |
| `deploy/k8s/base/redpanda-network-policy.yaml` | Lets Restate in on 9092 |
| `deploy/k8s/base/hub.yaml`, `hub-network-policy.yaml` | The hub's Deployment, Service and network policy |
| `cmd/hub/main.go` | Reads its settings, starts the server, stops cleanly |
| `internal/isa95/` | The mini ISA-95 service: finding the machine and reading, checking, writing. Plain Go with no Restate in it, so it's tested without a server |
| `.github/workflows/images.yml`, `scripts/pin-images.sh`, `.github/renovate.json5` | Add the hub's image |
| `deploy/k8s/local/kustomization.yaml`, `scripts/hub-kind.sh` | Local build of the hub for kind |
| `README.md` | Running Restate and the hub, and watching an update go through |

## Steps

1. ✅ **Check Restate on its own.** Look up the latest versions again. Run the server once with Docker, as the chart does (uid 1000, read-only root filesystem, no capabilities), with the memory settings above. Note its memory at rest and after a few hundred calls, check the partition setting took effect (`RESTATE_DEFAULT_NUM_PARTITIONS`, a name worked out from the pattern of the others), and check that the `restate` command works inside the container with a read-only filesystem.

   *Result (2026-12-22):*
   - v1.8.2 and Go SDK v1.2.1 are still the latest, and the image's index digest matches the one above.
   - Ran with Docker on the VM (arm64) as the chart does: user 1000, group 3000, volume owned by group 2000, read-only root filesystem, an empty `/tmp`, no capabilities, a 2 GiB limit and 2 cores. It started with no warnings or errors.
   - **All the settings took effect**, under these names (checked with `restate-server --dump-config`): `RESTATE_DEFAULT_NUM_PARTITIONS=4` (4 partitions were running), `RESTATE_ROCKSDB_TOTAL_MEMORY_SIZE=512Mi`, `RESTATE_ADMIN__QUERY_ENGINE__MEMORY_SIZE=256Mi`, `RESTATE_BIFROST__RECORD_CACHE_MEMORY_SIZE=128Mi` and `RESTATE_WORKER__INVOKER__MEMORY_LIMIT=256Mi`. Their defaults are 24, 2 GiB, 1 GiB, 250 MiB and 1.5 GiB.
   - **Memory:** 82 MiB at rest, 93 MiB after 500 calls, 171 MiB after 5,500, and 160 MiB two minutes later. The highest point was 188 MiB. The calls went to a throwaway virtual object with two recorded steps, spread over 4 keys, and all succeeded. The data volume held 204 MB afterwards.
   - `restate` works inside the container with the read-only filesystem: registering a deployment, listing services and running a SQL query. It also has `kafka-clusters` and `subscriptions` commands, which the setup script needs.
   - The chart's template sets five env vars itself (`RESTATE_NODE_NAME`, `RESTATE_LOG_FILTER`, `RESTATE_ADVERTISED_ADDRESS` and the two they're built from). Replacing `env` keeps those, so step 2 only copies `RESTATE_LOG_FORMAT` and `RESTATE_CLUSTER_NAME`.
   - Not checked: the Kafka subscription, which adds some memory, and growth over days (see *Things to know*).
2. ✅ **Restate on kind.** The values file, install script, service account and network policies. Three things in the chart need care: setting `env` replaces its whole list, so copy over the entries it had; it doesn't set a seccomp profile, which the restricted level requires, and its own service account mounts a Kubernetes API token, so turn that account off and use ours. Check the pod is ready and its page opens through a port-forward, and that throwaway pods can't reach 8080 or 9070. Delete the pod and check it comes back with its data.

   *Result (2026-12-22):*
   - Restate runs on kind with the settings above and no warnings or errors, on 4 partitions, using 93 MiB at rest. The memory request is 512 MiB.
   - Throwaway pods can't reach 8080, 9070 or 5122. The page opens through a port-forward. From inside the Restate pod, Redpanda answers on 9092 and not on 9644. The pod has no Kubernetes API token.
   - A test Kafka cluster entry survived deleting the pod (then removed). Running the install script a second time left the pod alone.
   - A single node didn't need to let itself in on 5122 on kind. Step 7 checks that on k3s.
   - **The image is pinned by digest, with the tag as a separate setting.** The chart puts the tag in a Kubernetes label, so `tag@digest` would be refused. Renovate would then move the tag and leave the digest, so it has its own rule for the values file and for the chart version in the install script. Its patterns match the files, but Renovate itself hasn't run them yet.
3. ✅ **The mini ISA-95 service.** `internal/isa95`, with tests against a fake graph: a good update, an unknown machine, an unknown reading, a job the graph doesn't know (recorded, with a warning), the graph being down, and the same update twice. Both readings in a message are written together, and the old and new value of each is returned. The same update sent again returns old and new values that match.

   *Result (2026-12-22):*
   - `Read` checks an update and returns what would change, and `Write` sets it, so step 4 can record each as its own step.
   - The write is one mutation (an upsert of all the readings), because Dgraph runs one mutation as one transaction. A reading the machine has no value for yet is created.
   - Also run once by hand against a real Dgraph v25.5.2 with the schema and starting data: values changed with no duplicate readings, a repeat returned matching old and new values, and `mixer-9` was refused.
4. ✅ **The hub program and its image.** `cmd/hub`, with a test that a bad message gives a terminal error and a graph failure doesn't. Add the hub to the image build. Merging this publishes the first image, so step 5 can pin a real version from the start.

   *Result (2026-12-22):*
   - `cmd/hub` serves the `Equipment` object on 9080, over HTTP/1.1 and unencrypted HTTP/2. It reads `PORT` and `DGRAPH_URL`. Go SDK v1.2.1 is still the latest.
   - The build workflow now builds `factory-hub` too. The pin job still pins only the web app and the simulator until step 5.
   - A message that isn't a readable update needs no code of ours: the SDK fails it for good when it can't decode it.
   - Run once with Docker on the VM, with the hub's image, Restate v1.8.2 and Dgraph v25.5.2, calling the handler over HTTP (not through Redpanda). A good update changed the graph. An unknown machine, a key for another machine and broken JSON each failed once with a 400. With Dgraph stopped, an update was retried and then recorded once Dgraph was back.
   - The SDK logs each retry as `ERROR Invocation panicked`, though nothing panicked. Expect that in step 6.
5. ✅ **Connect it on kind.** The hub's Deployment, Service and network policy, pinned to step 4's image (check the new package can be pulled without a login), plus the pin job, `hub-kind.sh` and `restate-setup.sh`. Start a job with curl and watch the machine change on the page. Do all four at once. Run the setup script twice and check there's still one subscription.

   *Result (2026-12-23):*
   - The base pins `factory-hub:1.0.14`, which pulls without a login. kind runs a local build. Restate v1.8.2 and Go SDK v1.2.1 are still the latest.
   - Restate reaches the hub on 9080, and a connection from the Redpanda pod times out.
   - Registered and subscribed by hand, then started a job: the machine went *running*, then *done*, on the page. The 27 older messages on the topic were replayed first, with a warning for each job the graph doesn't know.
   - The setup script created the Kafka cluster and subscription from nothing, and a second run left one subscription. The recreated subscription kept the group's place in the topic.
   - With `restate` v1.8.2, `--yes` must come before the `key=value` arguments of `create`, or it's read as one of them.
   - The pin job now pins the hub too. It fills files an older `bot/pin-images` branch doesn't have from `main`, so the open pin PR doesn't break it.
6. ✅ **Break it on purpose, on kind.** Note what happens in each case:
   - Dgraph down during a job, then back.
   - The hub down during a job, then back.
   - Restate deleted during a job.
   - A message for a machine that doesn't exist, one that isn't JSON, and one with no key. The last matters most: check it can't stop Restate reading the whole topic.

   *Result (2026-12-23):* nothing was lost or stuck, and no code or settings needed changing.
   - **Dgraph down:** each machine's *running* update was retried, with its *done* waiting behind it, and one machine didn't hold up the other. Dgraph was off for about 13 minutes. All four updates were then written, in order for each machine. The last took up to a minute after Dgraph was back, waiting for its next retry.
   - **Hub down:** the *done* update was retried (`connect timeout`) and recorded once the hub was back.
   - **Restate deleted:** the machine finished while Restate was down. Restate was back within 10 seconds, read the message and kept its one subscription.
   - **`mixer-9`, not JSON, and no key:** each failed once with a 400 and shows as failed in Restate. A message with no key arrives with an empty key, which the hub refuses as not matching its machine. Later jobs went through, so none of them stops Restate reading the topic.
7. ✅ **On AWS.** Install Restate, deploy, run the setup script, and repeat step 5's check. Confirm from outside that 8080, 9070, 5122 and 9080 don't answer and the public site has no route to Restate or the hub. Measure memory with `kubectl top`.

   *Result (2026-12-23):* it works on AWS, with no code or settings changes.
   - Deployed `main` with `aws-deploy.sh`, then `restate-install.sh`, `redpanda-topics.sh` and `restate-setup.sh` with `KUBE_CONTEXT=factory-aws`. The hub is the pinned `factory-hub:1.0.14`. Restate v1.8.2 is still the latest.
   - A job on each of the four machines went *running*, then *done*, on the public page. Older messages on the topic were replayed first, with a warning for each job the graph doesn't know.
   - From outside, 8080, 9070, 5122, 9080, 9092 and 9644 don't answer, and the AWS firewall lets in only 80, 443 and SSH from one address. The only ingresses point at the web app. A connection from the Redpanda pod to Restate (8080, 9070, 5122) or the hub (9080) times out.
   - A single node didn't need to let itself in on 5122 on k3s either: no warnings or errors in Restate's log.
   - **Check ports with a real request.** From the VM on a VPN, every port appeared to accept a connection, including one nothing uses. Only a reply to a request shows something is there.
   - **Memory:** the server went from 2.1 GiB (26%) to 2.4 GiB (31%) a few minutes after. Restate used 90 MiB and the hub 31 MiB.
8. ✅ **Docs.** README sections and the layout table.

   *Result (2026-12-23):* the README covers running both on kind and AWS, registering by hand, following one update, breaking it on purpose and what to watch for. It's where the commands for *What you'll try yourself* are.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Register and subscribe by hand** before using the script: tell Restate where the hub is, then where Redpanda is, then create the subscription. These commands are the whole connection between the two halves.
- **Follow one message all the way.** Start a job with curl, then find it in `rpk topic consume`, in Restate's page (each recorded step is listed), and on the factory page.
- **Turn the graph off.** Scale Dgraph to zero, run a job, and watch Restate retry in its page. Scale it back up and see both updates arrive in order.
- **See the queue.** With the graph still off, start jobs on two machines. Each machine has its own queue, and one being stuck doesn't hold up the other.
- **Send a bad message** with `rpk topic produce`, for a machine called `mixer-9`, and find it as failed in Restate.

## Things to know

- **Don't upgrade Restate past the built-in subscription.** Read the release notes before each minor version bump, including Renovate's PRs. If the subscription is gone, stay on the old version or move to the separate container. The mini ISA-95 service wouldn't change: both pass the message key as the virtual object key and the value as the input.
- **Restate has no login here.** The admin port (9070) can register services, cancel work and read everything; port 8080 can call any handler. Reach them only through `kubectl port-forward`.
- **The hub trusts whoever calls it.** Anything that reaches port 9080 can run a handler without Restate, so its network policy matters. Restate can also sign its requests; left out for now.
- **Retries don't last for ever.** By default Restate retries 70 times, waiting up to a minute between tries, so about an hour in all. Then it *pauses* that update, and everything behind it for that machine waits until someone resumes it. Fine for a short outage. After a long one, look for paused calls in Restate's page.
- **A blocked connection just hangs.** If Restate can't reach Redpanda or the hub, check the network policies' labels first.
- **Registering is a step of its own.** Restate remembers which handlers the hub has. After adding or renaming one, run the setup script again. Restate normally wants each new version at a new address, so calls in progress can finish on the old code. We overwrite instead (`--force`), which is safe while handlers finish in moments. Stages 5 and 6 should look at this again once workflows run for longer.
- **After a graph reset, machines show idle** until they next report, even if one is running. Restate doesn't replay messages it has already handled.
- **Memory.** Before this stage the server used 2.2 GiB of 8 GiB at rest. Restate's database keeps its memory after a busy spell rather than giving it back, which its docs call normal. A [nearly idle three-node cluster](https://github.com/restatedev/restate/issues/5744) on v1.7.2 ran out of memory at 4 GiB after some weeks. Ours is far smaller, but check its memory again after it's been up for a while.

## Out of scope for this stage

- Rules, and marking jobs or batches as running or done (stage 6).
- Starting orders through Restate, and the hub starting jobs on machines (stage 5).
- Showing Restate's activity on the page (stage 7).
- Raw tag names and value conversion (stage 13).
- More than one Restate node, backups, and signed requests.
