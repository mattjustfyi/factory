# Stage 1c: the graph on AWS

Dec 20, 2026 · detailed plan for stage 1c of the [working plan](working-plan.md)

## Goal

Dgraph running on the factory server's k3s, with the schema and starting data loaded, reached from the Mac only through the SSH tunnel. The same Kubernetes files as the kind cluster, so local and AWS stay alike.

**Done when:** stage 1a's example queries return the factory from Dgraph on AWS through the tunnel, in curl and a GraphQL client; the data survives the Dgraph pod restarting and the server stopping and starting; and from outside the server, Dgraph's ports don't answer and the public subdomain has no route to it.

## Decisions

### Decided

From the working plan:

- **The AWS overlay includes the base**, as the local one does. Same image, same 2 GB memory limit, volume on k3s's local-path storage.
- **Dgraph is never public.** It stays a ClusterIP service: never on the ingress, never a NodePort or LoadBalancer, and its ports stay closed in the AWS firewall. The only way in is `kubectl port-forward` over the SSH tunnel to the Kubernetes API.
- **Load with the existing scripts.** `scripts/graph-load.sh` and `graph-reset.sh` already take `DGRAPH_URL`, so they work unchanged through the port-forward.
- **A different local port for AWS.** Dgraph on AWS is forwarded to `localhost:18080`, the kind cluster's to `localhost:8080`, so both can be open at once and it's clear which one you're talking to.

Decided for this stage:

- **Dgraph passes the restricted pod security level**, and the `factory` namespace enforces restricted. The Dgraph images run as root only because their Dockerfiles never switch user, not because Dgraph needs it. Dgraph runs as a non-root user, can't gain privileges, drops all Linux capabilities and uses the default seccomp profile, with the volume made writable for that user (`fsGroup`). This is what a security-minded team, or a customer on OpenShift, would expect. Every later pod (web app, simulators, Redpanda, Restate) has to pass restricted too.

  In practice: `runAsNonRoot: true`, a fixed `runAsUser` and `runAsGroup`, `allowPrivilegeEscalation: false`, `capabilities.drop: [ALL]` and `seccompProfile: RuntimeDefault`, plus `fsGroup` with `fsGroupChangePolicy: OnRootMismatch` so the volume isn't re-chowned on every start. Beyond what restricted asks: `automountServiceAccountToken: false`, since Dgraph never talks to the Kubernetes API, and `readOnlyRootFilesystem: true` if Zero and Alpha only write to `/dgraph` (with an `emptyDir` for `/tmp` if they need one).
- **Dgraph shuts down cleanly, as two containers from the official image.** The `dgraph/standalone` image's `/run.sh` doesn't pass SIGTERM on to Zero and Alpha (see stage 1a's "Things to know"), so every pod restart, and on AWS every `aws-stop.sh`, was a crash that Dgraph recovered from using its write-ahead log. The standalone image is also labelled quickstart-only. So the pod runs two containers, `zero` and `alpha`, from the `dgraph/dgraph` image, each with `dgraph zero` or `dgraph alpha` as its command. That's how Dgraph's own single-server Kubernetes example and Helm chart run it. Each process is PID 1 in its container, so Kubernetes sends it SIGTERM directly and restarts it if it dies, with no start script of our own. They share the `/dgraph` volume and reach each other on localhost. Alpha's `DGRAPH_ALPHA_SECURITY` is set as an env var, still allowing admin from any address as `/run.sh` did. Applies to kind too.

- **A network policy guards Dgraph.** Inside the cluster, any pod could reach Alpha on any port, including its internal 7080, and admin operations are allowed from any address. A NetworkPolicy in the base lets only pods in the `factory` namespace reach Dgraph, and only on 8080 and 9080. k3s enforces network policies out of the box, and so does kind's default network (kindnet, since kind v0.24), so it can be checked locally first. `kubectl port-forward` isn't affected, since it doesn't go through the pod network.

  It's coarse on purpose: every pod in `factory` gets full admin rights on Dgraph, including the web app and simulators later. Narrowing it by pod label (only the pods that need the graph), a default-deny for the rest of the namespace, and egress rules are left for when there are more pods.

- **Images are pinned by digest as well as tag**, e.g. `dgraph/dgraph:v25.5.2@sha256:…`. A tag is a label the publisher can move; a digest is a fingerprint of the exact contents, so the cluster runs exactly what was tested and refuses anything re-pushed under the same tag. The digest is the multi-platform one (the image index), so arm64 and amd64 both still work. This applies to both images in the repo, Dgraph and nginx, and to every image added later. On each version bump the agent looks up the new digest along with the version, and CLAUDE.md says so. A bot such as Renovate can take this over once there are more images.

### Smaller choices (made here; easy to change)

- **Dgraph v25.5.2.** It came out on 2026-12-19 as a security release (three fixes, no other changes), and is built for arm64. The base moves to it, so kind gets it too.
- **Namespace in the base.** The AWS overlay's own `namespace.yaml` goes, as its comment says, and its pod security labels move to the base's namespace. kind then gets the same labels, so a pod that AWS would refuse is refused locally first.
- **A port-forward script.** `scripts/aws-graph-forward.sh` runs `kubectl port-forward` with the `factory-aws` context, on `127.0.0.1:18080` only, so nothing else on your network can reach it, and says which cluster it forwards to. `kubectl port-forward` binds to localhost by default; the script must never pass `--address 0.0.0.0`.
- **AWS data is throwaway, for now.** Like kind, the graph on AWS can be reset and reloaded from `graph/` at any time. That changes once later stages keep orders worth keeping; backups are out of scope here.
- **Deploying.** `aws-deploy.sh` stays as it is: `kubectl kustomize` follows the overlay into `../base`, and its domain replacements don't touch the Dgraph files.

## Files

| File | What it is |
| --- | --- |
| `deploy/k8s/base/dgraph.yaml` | Image moves to v25.5.2, pinned by digest, and a security context that passes restricted. Then two containers, Zero and Alpha, from `dgraph/dgraph` in place of `dgraph/standalone` |
| `deploy/k8s/base/namespace.yaml` | Gets the pod security labels from the AWS overlay, with `enforce` raised to restricted |
| `deploy/k8s/base/network-policy.yaml` | Lets only pods in the `factory` namespace reach Dgraph, on 8080 and 9080 |
| `deploy/k8s/aws/kustomization.yaml` | Includes `../base` in place of `../base/placeholder`. Comment updated |
| `deploy/k8s/base/placeholder.yaml` | nginx image pinned by digest. Moved from `aws/` so kind runs the same page (first to `base/placeholder/`, folded into the base in step 5); its ingress stays in `aws/placeholder-ingress.yaml` |
| `CLAUDE.md` | One line: pin images by tag and digest, and look up the digest on every bump |
| `deploy/k8s/aws/namespace.yaml` | Removed: the base brings the namespace |
| `scripts/aws-graph-forward.sh` | Port-forwards Dgraph on AWS to `127.0.0.1:18080`, through the tunnel |
| `README.md` | "Running it on AWS" gets a section on Dgraph: forwarding, loading, querying |

## Steps

1. ✅ **Image and digests.** Move the base to `dgraph/standalone:v25.5.2` (latest, checked 2026-12-20), pinned by digest. Pin the placeholder's `nginx:1.30.9-alpine` by digest too (still the latest stable, checked 2026-12-20). Look the digests up from the registry (Docker Hub's API or `docker buildx imagetools inspect`) and check each is the multi-platform index with an arm64 build. Add a line to CLAUDE.md's "Dependencies and versions": pin images by tag and digest, and look up the new digest on every bump. Apply on kind, rerun the example queries, and check the data from before the upgrade is still there.
2. ✅ **Restricted.** Move the namespace labels into the base and raise `enforce` to restricted. Give Dgraph a security context that passes it. Apply on kind and check there's no pod security warning, `id` in the pod isn't root, Zero and Alpha start (with a read-only root filesystem, nothing fails writing logs or temporary files outside `/dgraph`; add an `emptyDir` where something does), the existing data (written as root) is still readable, the queries run and a pod restart keeps the data. If `/run.sh` or the old files get in the way, a fresh volume is fine: kind's data is throwaway.
3. ✅ **Clean shutdown.** Switch the StatefulSet to two containers, `zero` and `alpha`, from `dgraph/dgraph:v25.5.2` (latest, checked 2026-12-20), pinned by its multi-platform digest, with the same security context, a `/tmp` `emptyDir` each, and memory split between them within the 2 GB. On kind, check the pod passes restricted, the existing volume's data is still there, and the queries run. Delete the pod and check it stops in a few seconds rather than 30, both containers end `Completed`, and Zero's and Alpha's logs show them shutting down. Crash Alpha, then Zero, and check each container restarts and the queries still run. Optionally, try `whitelist=127.0.0.1` in `DGRAPH_ALPHA_SECURITY`: a port-forward arrives on the pod's own loopback, so admin through the tunnel may still work. It would also block the web app in stage 2, so it's a test, not a change.
4. ✅ **Network policy.** Write the policy and add it to the base. Apply on kind and check the queries still run through the port-forward. (Planned as "check nothing changes, kind doesn't enforce it"; kind turned out to enforce it, so it was checked there too: see "Things to know".)
5. ✅ **Deploy to AWS.** Point the AWS overlay at the base in place of `../base/placeholder`, fold `base/placeholder/` into the base, and drop the overlay's `namespace.yaml`. Look at `kubectl kustomize deploy/k8s/aws` first, then deploy with `aws-deploy.sh`. Wait for the pod, and check its volume is bound on `local-path`.
6. ✅ **Load.** Write `aws-graph-forward.sh`. With it open, run `DGRAPH_URL=http://localhost:18080 scripts/graph-load.sh`, then run it again to check nothing doubles.
7. ✅ **Query.** Run the four example queries with curl against `localhost:18080/graphql`, and open the same endpoint in a GraphQL client.
8. ✅ **Lock-down check.** From outside the server, with the VPN off, check that 8080, 9080, 5080 and 6080 don't answer, and that `https://<subdomain>/graphql`, `/admin`, `/alter` and `/health` don't reach Dgraph. Check the Dgraph Service is still ClusterIP and no Ingress points at it. Inside the cluster, check the network policy: a throwaway pod in another namespace can't reach `dgraph.factory:8080`, and one in `factory` reaches 8080 but not the pod's 5080, 6080 or 7080.
9. **Persistence.** Delete the Dgraph pod and rerun the queries. Then stop and start the server with the scripts and rerun them again, and check Dgraph's logs for whether it was stopped cleanly or killed.
10. **Memory.** With the graph loaded, check how much memory Dgraph and the server use (`kubectl top pod`, `kubectl top node`, `free -h` over SSH). Note the numbers under "Things to know", with what that leaves for later stages.
11. **Docs.** README section on Dgraph on AWS: forwarding, loading, resetting, querying, and the local port to use.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Read the rendered overlay.** `kubectl kustomize deploy/k8s/aws` and see the base's Dgraph next to the placeholder and issuers, and which domain values `aws-deploy.sh` will replace.
- **Check a pod is refused.** Before Dgraph has its security context, try `kubectl apply` on kind with `enforce: restricted` and read why the pod is refused. Then `kubectl exec` into the running pod and run `id` to see it isn't root.
- **Deploy and watch it come up** on AWS: `kubectl --context factory-aws -n factory get pods -w`, then `kubectl get pvc` and see the volume on `local-path`. Over SSH, find where local-path keeps it on disk (`/var/lib/rancher/k3s/storage/`).
- **Load the graph through the tunnel**, and point a GraphQL client at `localhost:18080/graphql` while kind's Dgraph is open on `localhost:8080`. Change a machine's state in one and see the other doesn't change.
- **Try to reach Dgraph from outside**: `nc -vz <IP> 8080`, `curl https://<subdomain>/graphql`. Both should fail, and it's worth seeing how.
- **Stop and start the server**, then query again and see the data is still there.
- **Look at memory** with `kubectl top` and `free -h`, and compare with the 8 GB the later stages have to share.

## Things to know

- **Two clusters, one set of scripts.** The graph scripts talk to whatever `DGRAPH_URL` points at, and default to `localhost:8080` (kind). A reset with the wrong URL drops the wrong graph. Both are throwaway for now, but check the URL before a reset.
- **The tunnel carries everything.** The port-forward goes through the Kubernetes API, which goes through the SSH tunnel. If either drops, the port-forward stops with an error and needs restarting after the tunnel is back.
- **Port-forward isn't a firewall gap.** It runs inside the Kubernetes API connection, so it needs the tunnel and the kubeconfig. Nothing new is opened on the server.
- **Dgraph's other ports.** Zero runs with `--bindall=false`, so its 5080 and 6080 listen on localhost only: Alpha reaches them inside the pod, and nothing outside it can, network policy or not. On kind, another pod got connection refused on both. Alpha's internal 7080 listens on the pod's IP. The Service only exposes 8080 and 9080, the AWS firewall blocks all of them, and the network policy lets only `factory` pods reach 8080 and 9080.
- **A server stop may still be a crash.** Stopping the server shuts down k3s, but k3s doesn't stop its pods when its service stops, so on a server stop the OS may kill Dgraph rather than Kubernetes sending SIGTERM. Step 9 checks which happens. If it's a crash, Dgraph recovers from its write-ahead log on start; draining the node in `aws-stop.sh` first would make it clean.
- **Dgraph's admin API has no login, on purpose.** Admin operations are allowed from any address that reaches 8080, and `/alter` can drop everything. That's accepted for this stage because only the port-forward and `factory` pods can reach it. Revisit (Dgraph's ACL login, TLS, a tighter whitelist) before a second program uses the graph or it holds data worth keeping.
- **Probes.** Zero and Alpha each have a readiness probe and no liveness probe. Alpha's is an HTTP probe on `/health`. Zero's runs `curl` on `localhost:6080/health` inside its container, because an HTTP probe comes in on the pod's IP, which Zero doesn't listen on. Kubernetes restarts a container whose process dies; a liveness probe would only add restarts for a hung process. Left out until that happens.
- **kind enforces the network policy too.** kind v0.33's kindnet applies network policies (it has since v0.24), so the policy works locally, not only on AWS. On kind, a throwaway pod in `default` timed out on `dgraph.factory:8080`; one in `factory` got 200 from 8080 on the Service and the pod IP, and timed out on the pod's 7080 and 6080 (6080 is localhost-only anyway). Queries through `kubectl port-forward` still ran. Step 8 repeats the check on k3s.
- **Dgraph runs as uid 1000, and its volume must be writable for that user.** kind's `standard` storage class and k3s's `local-path` both make hostPath volumes, and Kubernetes doesn't apply `fsGroup` to those. A new volume starts world-writable, so that's fine, but a volume written by the root Dgraph from before step 2 isn't readable (Zero stops with `open w/wal.meta: permission denied`). On kind the fix was a fresh volume and a reload. AWS starts fresh. `fsGroup` stays in the StatefulSet for storage that does apply it.
- **Dgraph stops in under a second.** On kind, deleting the pod took 0.6 seconds and both containers ended `Completed` (exit 0). Alpha logs `Server shutdown. Bye!`, Zero `Raft WAL closed with err: <nil>` and `All done. Goodbye!`. Both get SIGTERM at the same moment, and that was fine. The grace period is 60 seconds, as in Dgraph's single-server example, as headroom for a busy Alpha (Dgraph's Helm chart uses 60 for Zero and 600 for Alpha, sized for big clusters).
- **A crashed process restarts on its own.** Crashing Alpha, then Zero (SIGQUIT; PID 1 ignores SIGKILL sent from inside its own container) restarted just that container, and the queries still ran. Alpha logs `unable to find any servers` and Zero `Unable to connect with localhost:7080` for a few seconds at start, while the other comes up: the containers start in no fixed order and retry.
- **A clean start and a crash recovery look alike in the logs.** Zero and Alpha reread their Raft log on every start (`Restarting node for group: 1`, `found N entries`), so the sign of a clean stop is in the old pod's shutdown lines, not the new pod's start.
- **`--security` can now be set.** Stage 1a noted `/run.sh` overwrote `DGRAPH_ALPHA_SECURITY`. Without `/run.sh` it's an ordinary env var on the `alpha` container. The optional `whitelist=127.0.0.1` test wasn't run.
- **Memory split.** Zero gets 128 MiB requested and a 512 MiB limit, Alpha 896 MiB and 1.5 GiB: the same 1 GiB request and 2 GiB limit as before, in total. With the graph loaded on kind, Zero used about 50 MB and Alpha about 145 MB.
- **Logs go to `/tmp`.** Zero and Alpha write their log files there, so with a read-only root filesystem each container has its own `/tmp` `emptyDir` (128 MiB for Zero, 256 MiB for Alpha). They're cleared when the pod restarts; `kubectl logs -c zero` or `-c alpha` still shows what each prints.
- **First deploy to AWS.** `aws-deploy.sh` created Dgraph's Service, StatefulSet and network policy with no pod security warning, under `enforce: restricted`. The placeholder Deployment was updated too, since the nginx digest pin from step 1 hadn't been deployed to AWS before. `dgraph-0` reached `2/2 Running` in under a minute with no restarts, and its 5 GiB volume `data-dgraph-0` is bound on `local-path`.
- **AWS needs its own kubeconfig.** The `factory-aws` context lives in `~/.kube/factory-aws.yaml`. `aws-deploy.sh` passes it with `--kubeconfig`; plain `kubectl --context factory-aws` only finds it with `KUBECONFIG=~/.kube/config:~/.kube/factory-aws.yaml` set, as the README says.
- **Loading on AWS.** `scripts/aws-graph-forward.sh` forwards Dgraph to `127.0.0.1:18080`, and `DGRAPH_URL=http://localhost:18080 scripts/graph-load.sh` loaded the schema and seed through it unchanged: 1 site, 2 lines and 4 machines (7 equipment), 5 materials, 3 lots and 2 work masters. A second run reported `numUids: 0` for every mutation, since the upserts matched what was already there, and the equipment count stayed at 7. The tunnel and the forward each hold a terminal open until Ctrl-C, so the load and queries run in a third. The forward script refuses to start if nothing listens on the tunnel's `127.0.0.1:6443`.
- **Don't export `DGRAPH_URL`.** `graph-reset.sh` drops everything at `DGRAPH_URL` with no prompt, so a `DGRAPH_URL=http://localhost:18080` left exported in a shell turns a routine kind reset into an AWS one. Set it inline on each command, as above. A confirmation for non-default URLs is worth adding once AWS holds data worth keeping, when `graph-load.sh` overwriting the seed records matters too.
- **Local programs and web pages can reach the forward.** Binding to `127.0.0.1` keeps other machines out, but any process on the same machine can reach `localhost:18080`, and so can a web page in the browser: a cross-origin `POST` to `/alter` with a simple content type needs no CORS preflight, and DNS rebinding is possible. Accepted for this stage, since the forward is only open while in use and the data is throwaway. Dgraph's ACL login and a tighter whitelist, listed under "Dgraph's admin API has no login", would close it.
- **Querying on AWS.** With the tunnel and forward open, Alpha's `/health` on `localhost:18080` reported v25.5.2 as healthy, and all four example queries returned the seeded factory with no errors, in curl and in Altair. Altair's snap is amd64 only, so on the arm64 VM it runs as the Firefox add-on (or the arm64 AppImage from its GitHub releases). With kind's Dgraph forwarded to `localhost:8080` at the same time, changing Mixer 1's state on kind with `updateEquipmentProperty` (filter `id: {eq: "mixer-1-state"}`) left AWS showing `idle`: the two graphs are separate, and the port is what tells them apart.
- **Locked down from outside.** From outside the server with the VPN off, 8080, 9080, 5080 and 6080 all timed out: the firewall drops them rather than refusing. `https://<subdomain>/graphql`, `/admin`, `/alter` and `/health` each got nginx's 404: the placeholder's ingress sends every path on the subdomain to nginx, so none reaches Dgraph. The Dgraph Service is `ClusterIP`, and the only Ingress is the placeholder's.
- **The network policy holds on k3s.** A throwaway `curlimages/curl` pod in `default` couldn't reach `dgraph.factory:8080`; one in `factory` got 200 from it, and couldn't reach the pod's 7080, 5080 or 6080. Unlike kind, where blocked connections time out, k3s refuses them straight away (curl exit 7): its network policy controller rejects rather than drops. A pod in `factory` needs a security context that passes restricted, so `kubectl run` alone is refused there; the check used a small pod file, then `kubectl exec … curl`.
- **The VPN and SSH don't mix.** SSH is only allowed from `SSH_ALLOWED_CIDR`, so turning the VPN off (or reconnecting it, which gives a new address) blocks the tunnel. At first `aws-tunnel.sh` printed "Tunnel open" before `ssh` connected, so it looked open while `ssh` hung and kubectl got connection refused on `127.0.0.1:6443`. It now waits until 6443 answers, and if `ssh` can't connect it stops with an error pointing at `SSH_ALLOWED_CIDR`. Fix: update `SSH_ALLOWED_CIDR` and run `scripts/aws-tf.sh apply`, which changes only the SSH rule. The README's "When your IP changes" section has the steps.
- **Data lives on the server's disk.** local-path keeps the volume under `/var/lib/rancher/k3s/storage/` on the 30 GB disk. It survives stops, starts and reboots, but not `terraform destroy` or replacing the server. The disk is encrypted at rest (`encrypted = true` in Terraform).

## Out of scope for this stage

- Backups of the graph on AWS.
- Exposing anything new to the internet. The web app (stage 2) is the first thing besides the placeholder on the ingress.
- Dgraph's login (ACL) and TLS inside the cluster (see "Things to know" for when to revisit).
- Helm, Restate, Redpanda and the Go services.
