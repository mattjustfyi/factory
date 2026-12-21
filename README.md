# Factory

A small, fake bread factory running on Kubernetes, with a mini manufacturing data hub in the middle. It's a hands-on way to learn the parts such a hub is built on (Dgraph, Redpanda, Restate) and how data and triggers move between them.

The goals, architecture and staged build plan are in [docs/plan/working-plan.md](docs/plan/working-plan.md).

So far the factory is a graph and a page: Dgraph, with an ISA-95-style GraphQL schema and the factory's starting data (two lines, four machines, materials, stock and the bread recipe), and a small Go web app that shows the machines and orders and has an *Order 1,000 loaves* button. Both run in a local kind cluster, and on a server on AWS running k3s, where the page is served over HTTPS at your own subdomain. On AWS, Dgraph is reachable only through an SSH tunnel.

## Running it locally

You need Docker, [kind](https://kind.sigs.k8s.io/), kubectl, curl and jq.

1. Create the cluster:

   ```bash
   kind create cluster --config deploy/kind/cluster.yaml
   ```

2. Run Dgraph and the web app, and wait for Dgraph to be ready:

   ```bash
   kubectl apply -k deploy/k8s/local
   ```

   ```bash
   kubectl -n factory rollout status statefulset/dgraph
   ```

3. In a separate terminal, forward Dgraph's HTTP port and leave it running:

   ```bash
   kubectl -n factory port-forward svc/dgraph 8080:8080
   ```

4. Load the schema and starting data:

   ```bash
   scripts/graph-load.sh
   ```

   Running it again is safe: the seed mutations are upserts, so nothing doubles.

## Querying the graph

The GraphQL endpoint is `http://localhost:8080/graphql`. Point any GraphQL client (Altair, Insomnia or similar) at it, or use curl. The example queries in [graph/queries/](graph/queries/) show the factory layout, one machine, materials and stock, and the recipe. To run one with curl:

```bash
jq -Rs '{query: .}' graph/queries/factory-layout.graphql | curl -sS -H 'Content-Type: application/json' --data-binary @- http://localhost:8080/graphql | jq
```

## The web app

On kind, the web app runs from an image built on your machine. Build it, load it into kind and restart the pod (run this again after each change to the code):

```bash
scripts/webapp-kind.sh
```

kind has no domain or HTTPS, so forward the page's port and open `http://localhost:8081`:

```bash
kubectl -n factory port-forward svc/webapp 8081:80
```

The page has three sections: the ERP at the top (the order button and the newest order's status), the data hub in the centre (machines, the newest order with its 10 batches, and earlier orders) and the shop floor and logs (empty until stage 3). It asks the web app for the latest state every 2 seconds. Each press of *Order 1,000 loaves* adds a new order, 10 waiting batches and their 20 jobs to the graph; nothing is ever cleared, as in a real factory. The graph needs loading first (step 4 above).

The web app reads `DGRAPH_URL` (the Dgraph service inside the cluster) and `PORT`. Its container is distroless: no shell, so `kubectl exec` into it fails by design. Run the Go tests with `go test -race ./...`.

## Starting over

To drop everything in Dgraph (including anything written since the last load) and load the starting data again:

```bash
scripts/graph-reset.sh
```

The data lives on a volume, so it survives the Dgraph pod restarting. It doesn't survive the cluster: `kind delete cluster --name factory` deletes the volume too, and you'd run steps 1 to 4 again.

Both scripts talk to `http://localhost:8080` by default. Set `DGRAPH_URL` to use another address.

## Things to know

- **Dgraph has no login here**, and its `/admin` endpoint can drop everything. Reach it only through a port-forward; never expose it.
- **Schema changes aren't migrations.** Posting a new schema leaves old data behind under the old field names. After changing [graph/schema.graphql](graph/schema.graphql), run `scripts/graph-reset.sh` rather than patching.

## Running it on AWS

One ARM server (`t4g.large`, 8 GB) in its own AWS account, running k3s, with a fixed IP and your subdomain pointing at it. Only ports 80 and 443 are open to everyone, plus SSH from your own IP. The Kubernetes API stays closed: you reach it through an SSH tunnel.

You need the AWS CLI, Terraform, kubectl, Helm and an SSH key just for this server.

### The settings file

Nothing specific to you is in the repo: no subdomain, region, IPs, account ID or email. They live in one settings file outside it, which every checkout and worktree shares:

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

`kubectl --context factory-aws` now reaches the server, and `kubectl config use-context factory-aws` makes it the default. Switch back to the kind cluster with `kubectl config use-context kind-factory`.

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

Install cert-manager once, with the Helm command at the top of [deploy/k8s/aws/cluster-issuer.yaml](deploy/k8s/aws/cluster-issuer.yaml). Then deploy the AWS overlay (the base, as on kind: Dgraph and the web app; plus the web app's ingress, the order button's rate limit and the Let's Encrypt issuers):

```bash
scripts/aws-deploy.sh
```

It fills in your subdomain and email from the settings file. On a new setup, deploy with `--staging` first: the certificate comes from Let's Encrypt's staging server, which browsers don't trust but which has loose rate limits. Once `kubectl -n factory get certificate` shows it ready, deploy again without the flag for the real one.

### The web app on AWS

The AWS overlay pulls the web app's image from GitHub Container Registry, pinned by tag and digest in [deploy/k8s/base/webapp.yaml](deploy/k8s/base/webapp.yaml), as the simulator's is in [deploy/k8s/base/machine-sim/template/machine-sim.yaml](deploy/k8s/base/machine-sim/template/machine-sim.yaml). [The build workflow](.github/workflows/images.yml) builds it, and the machine simulator's, for arm64 and amd64 and pushes them when anything under `cmd/` or `internal/` changes on `main`; the package is public, so the server pulls it without a login. After a new image is pushed, update the tag and digest in `webapp.yaml` (and the simulator's file, if its code changed) and run `scripts/aws-deploy.sh` again.

With the graph loaded (next section), the page is at `https://<your subdomain>`. Only the web app is on the ingress: `/graphql`, `/admin` and `/alter` on the subdomain reach the web app's 404, never Dgraph.

The order button is rate-limited at the ingress to 10 orders a minute, burst 10, shared by everyone, so a script can't fill the server's disk. Past that, ordering gets `429` until the allowance refills (about 6 seconds per order). The page keeps refreshing, and other paths aren't limited.

### The graph on AWS

Dgraph runs on the server just as on kind, but it has no login and its `/admin` endpoint can drop everything, so it's never on the internet: no ingress, no open port. The only way in is a port-forward through the tunnel.

With the tunnel open, forward Dgraph in another terminal and leave it running:

```bash
scripts/aws-graph-forward.sh
```

It forwards to `http://localhost:18080`, not 8080, so kind's Dgraph can stay forwarded to 8080 at the same time. The port is what tells the two apart. The forward only listens on `127.0.0.1`, and it stops when the tunnel drops or the Dgraph pod restarts: start it again once the tunnel or the pod is back.

In a third terminal, load the schema and starting data. Running it again is safe, as on kind:

```bash
DGRAPH_URL=http://localhost:18080 scripts/graph-load.sh
```

Query it the same way as on kind, with `localhost:18080` in place of `localhost:8080`. Point a GraphQL client at `http://localhost:18080/graphql`, or use curl:

```bash
jq -Rs '{query: .}' graph/queries/factory-layout.graphql | curl -sS -H 'Content-Type: application/json' --data-binary @- http://localhost:18080/graphql | jq
```

To drop everything on AWS and load the starting data again:

```bash
DGRAPH_URL=http://localhost:18080 scripts/graph-reset.sh
```

Set `DGRAPH_URL` on each command like this, and don't `export` it. `graph-reset.sh` doesn't ask before dropping everything, so a `DGRAPH_URL` left exported in a shell turns a routine kind reset into an AWS one.

The data lives on a volume on the server's disk (k3s's `local-path` storage). It survives the pod restarting and the server stopping and starting, but not `scripts/aws-tf.sh destroy` or the server being replaced.

### Starting and stopping

The server is meant to run only while you're working on it:

```bash
scripts/aws-stop.sh
```

```bash
scripts/aws-start.sh
```

The IP and the disk survive a stop, so the subdomain, k3s and the page come back by themselves, a minute or two after `aws-start.sh` finishes.

On a stop, Kubernetes stops the pods before the server shuts down, giving them up to 25 seconds (graceful node shutdown, set up by `k3s-install.sh`). If the server was set up before that, rerun the install script once to turn it on; it restarts k3s but not the pods.

### What it costs

Roughly $6 a month while stopped (the Elastic IP and the disk), plus about $0.07–0.08 for each hour it runs. Left running all month, it's about $55–65 plus tax. Prices vary by region; check the EC2 pricing page for yours.

### Things to know on AWS

- **When SSH or the tunnel stops working, your IP has probably changed.** See [When your IP changes](#when-your-ip-changes).
- **Never put Dgraph on the ingress.** It's reached only through a port-forward over the tunnel. Keep its Service `ClusterIP`, and keep 8080 and 9080 closed in the firewall.
- **Memory:** with the graph loaded, about 6.4 GiB of the server's 7.6 GiB is free. The web app itself uses 5–7 MiB. There's no swap, so a pod that runs out is killed rather than slowing down: give each new pod a memory limit, as Dgraph has.
- **Tearing it down:** `scripts/aws-tf.sh destroy` removes everything Terraform made. The Elastic IP is protected against that, so remove `prevent_destroy` from it in [deploy/aws/main.tf](deploy/aws/main.tf) first. Then delete the A record by hand, so your subdomain doesn't point at an IP AWS has handed to someone else.

## Layout

| Path | What's there |
| --- | --- |
| `deploy/kind/` | kind cluster config |
| `deploy/aws/` | Terraform for the AWS server, the k3s install script and the example settings file |
| `deploy/k8s/` | Kubernetes files: `base/` (Dgraph and the web app) plus a `local/` overlay (the web app's locally built image) and an `aws/` one (the base plus the web app's HTTPS ingress, the order button's rate limit and certificate issuers) |
| `cmd/webapp/` | The web app's `main.go` |
| `internal/graph/` | A small GraphQL client for Dgraph |
| `internal/web/` | The web app's sections: `erp/` (order button), `hub/` (state query), `floor/` (shop floor, empty for now) and `static/` (the page) |
| `build/` | The Dockerfile shared by the web app and the simulator |
| `.github/workflows/` | Builds and pushes the web app's and simulator's images, and runs the Go checks |
| `graph/` | GraphQL schema, seed data and example queries |
| `scripts/` | Load and reset scripts for the graph, `webapp-kind.sh` for the web app on kind, and the `aws-*` scripts for the server and for forwarding its graph |
| `docs/plan/` | Working plan and detailed stage plans |
| `docs/decisions.md` | Decision log |
