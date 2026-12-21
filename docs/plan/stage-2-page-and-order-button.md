# Stage 2: a page and an order button

Dec 20, 2026 · detailed plan for stage 2 of the [working plan](working-plan.md)

## Goal

A small Go web app in its own pod, on kind and on AWS, in place of the placeholder page. The page shows the machines, the newest order with its batches, and a list of earlier orders, refreshing every second or two. An *Order 1,000 loaves* button writes a new order, its 10 waiting batches and their 20 jobs straight to Dgraph, and the new order becomes the one shown. Orders build up over time, as in a real factory: nothing is cleared.

**Done when:** pressing the button makes the new order and its 10 batches appear on the page, on kind and at the public subdomain, with the previous order moved to the list of earlier ones, without Dgraph itself becoming reachable from the internet.

## Decisions

### Decided

From the working plan and earlier stages:

- **One Go web app, one pod, a plain Kubernetes file.** Helm comes later.
- **The image goes to GitHub Container Registry, built for arm64** so the k3s server can pull it. kind loads it directly.
- **Three labelled sections on the page:** ERP at the top (order button and order status), the data hub in the centre (machines, orders and batches), shop floor and logs at the side or bottom. The ERP section's code is kept apart (`internal/web/erp`), so it could become its own app later.
- **Polling, not pushing.** Every second or two the page asks the web app for the latest data; the web app runs one GraphQL query against Dgraph and returns plain JSON. It does nothing in between. Live updates (SSE) come in stage 9.
- **The order button writes straight to Dgraph.** No Restate yet: stage 6 moves this into a start order workflow.
- **ISA-95 names in the graph.** The order is an `OperationsRequest`, each batch a `WorkRequest` and each job a `JobOrder` pointing at its work master. A batch's progress is read from its two job orders, not stored. Job orders aren't sent to a machine yet, so their `equipment` stays empty.
- **Every pod passes the restricted pod security level**, and every image is pinned by tag and digest (stage 1c). The web app gets a memory limit, since the server has no swap.
- **Only the web app is public.** Dgraph stays a ClusterIP service behind its network policy. The web app talks to it inside the cluster.

Decided for this stage:

- **No login yet, and one overall limit on orders.** On AWS, anyone with the link can press *Order*. The data is throwaway, so the harm is small. Per-visitor orders and caps on orders were left out: a real data hub has none of them, so they'd distract from the point of the factory and could get in the way of later stages. Logins, or something simpler, come in stage 8 of the working plan (see the [decision log](../decisions.md)).
- **The order button is rate-limited: 10 orders a minute, burst 10, for everyone together.** Added after step 9 put the button on the internet. A person pressing it never gets near the limit, but a script in a loop could otherwise grow the graph until the server's disk fills (Dgraph's volume is k3s local-path storage, which ignores the volume's size). The limit is one total for the whole site, not per visitor, and covers only `POST /api/erp/orders`: the page's own polling of `/api/state` (30 requests a minute per open tab) stays unlimited.
- **No Reset button: orders build up.** A new order takes the place of a reset: the page shows the newest order, and older ones stay in the graph as history, as they would in a real factory. The next visitor sees a fresh order, not an empty page. `scripts/graph-reset.sh` still clears everything by hand when needed.
- **Images are built by GitHub Actions**, on each push to `main` that changes the web app's code, its Dockerfile or the Go module files. Doc-only pushes build nothing. Each build makes one image for arm64 and amd64 (so kind on an Intel machine works too), pushes it to GHCR and tags it with the commit. It's free for a public repo. GitHub gives each run a short-lived token for the push, so no long-lived token sits on anyone's machine. kind still gets a local build for trying things out.
- **The image is public on GHCR.** The repo is public, so the image holds nothing that isn't already visible. The server pulls it with no pull secret, and public packages are free.

## Smaller choices (made here; easy to change)

- **Go 1.27.5** (latest, checked 2026-12-20), module `github.com/mattjustfyi/factory`. Standard library only: `net/http` for the server and for talking to Dgraph, `embed` for the page and the GraphQL query files, `encoding/json` for the rest. No GraphQL client library: the queries are short `.graphql` files next to the code, posted as JSON, as the scripts already do.
- **Plain HTML, CSS and JavaScript**, embedded in the binary, with no build step and no framework. The page fetches `/api/state` with `fetch` every 2 seconds and redraws three lists. Easy to replace when stage 9 brings the live drawing.
- **The web app's API** is two routes: `GET /api/state` (machines, the newest order with its batches and each batch's progress, and the earlier orders), `POST /api/erp/orders` (the order button). The browser never sends GraphQL: the web app only runs its own fixed queries and mutations, so the public site can't be used as a way into Dgraph.
- **One mutation per order.** The order, its 10 work requests and 20 job orders go in one nested `addOperationsRequest` mutation, which Dgraph runs as one transaction: an order is never half written.
- **IDs from the clock, with a random tail.** `order-20261220-142501.042-k3f9` (UTC to the millisecond, then 4 random letters and digits), with work requests `order-…-batch-03` and job orders `order-…-batch-03-mix` and `-bake`. Readable, sorted by time, and stage 3's simulators can echo them back. The tail makes two presses in the same millisecond all but certain to get different IDs. If Dgraph still says the ID exists, the web app tries once more with a new tail, then shows an error.
- **Batch progress.** Worked out in the web app from the two job orders' `dispatchStatus`: both Waiting → *waiting*; mix Running → *mixing*; mix Completed and bake Waiting → *mixed*; bake Running → *baking*; bake Completed → *done*. Everything is *waiting* in this stage, but the code is ready for stage 5.
- **Newest order and earlier ones.** `/api/state` asks Dgraph for the newest operations request with its work requests and job orders, and the 10 before it with just their ID, label and state. Since IDs start with the time, sorting by ID gives the newest. Step 2 checked that Dgraph sorts on the `id` field (`order: {desc: id}`), so the schema needs no `startTime` for this. The page shows the newest order in full and the earlier ones as a short list.
- **The web app replaces the placeholder.** The placeholder's Deployment, Service and ConfigMap go; the ingress (renamed `webapp`) points at the web app's Service. The redirect to HTTPS and the certificate stay as they are. kind reaches it with a port-forward on `localhost:8081`, as the placeholder was.
- **Image.** Built from `golang:1.27.5` into `gcr.io/distroless/static-debian13:nonroot`: a static binary, no shell, runs as uid 65532. Both pinned by tag and multi-platform index digest (`golang:1.27.5`, `static-debian13:nonroot`, checked 2026-12-21). Go cross-compiles on the build machine's platform for each target, so the arm64 build needs no emulation. The web app's image is tagged with the commit (`ghcr.io/mattjustfyi/factory-webapp:<sha>`) and pinned by digest in the Kubernetes file too.
- **Pod.** One replica, port 8080, restricted security context, read-only root filesystem, no service account token, readiness probe on `/healthz`, memory 32 MiB requested and 128 MiB limit. `DGRAPH_URL` is an env var, `http://dgraph:8080` by default.
- **The rate limit is a Traefik middleware**, `rateLimit` with `average: 10`, `period: 1m`, `burst: 10`, keyed on a fixed header so every visitor shares one allowance (Traefik's default is per client IP). A `headers` middleware just before it sets `X-Factory-Rate-Bucket: orders` on every order request, replacing anything the client sent. Traefik's `requestHost` option would have been simpler, but it keys on the Host header exactly as sent, while the ingress matches the host whatever its case or port, so a script could get a fresh allowance per spelling (`FACTORY.example.com`, `factory.example.com:443`). k3s v1.37.4+k3s1 bundles Traefik 3.8.1 (checked 2026-12-21), which has all these settings. Allowance comes back gradually, about one order every 6 seconds, rather than all at once each minute. It sits on a second ingress, `webapp-orders`, for the path `/api/erp/orders` only, alongside the HTTPS redirect; the existing ingress keeps serving everything else. Over the limit, Traefik answers 429 and the page shows its usual error. AWS only: kind has no Traefik, and there the page is reached by port-forward.
- **A network policy for the web app.** It accepts traffic only on 8080, from Traefik on AWS (the `kube-system` namespace) and from inside `factory`. Dgraph's own policy already lets it in, since it's in `factory`.
- **GitHub Actions versions** (latest, checked 2026-12-21): `actions/checkout` v7.0.1, `actions/setup-go` v7.1.0, `docker/setup-buildx-action` v4.4.1, `docker/login-action` v4.8.0, `docker/metadata-action` v6.2.0, `docker/build-push-action` v7.4.0. Each pinned by commit SHA in the workflow, with the version in a comment. No QEMU: the Dockerfile cross-compiles and its arm64 stage only copies files, so nothing runs as arm64.
- **Pull requests build, `main` pushes.** A pull request that touches the web app builds both platforms without pushing, in a job with no packages permission. Only the job for pushes to `main` can write to GHCR.

## Files

| File | What it is |
| --- | --- |
| `go.mod` | The Go module |
| `cmd/webapp/main.go` | Starts the server: reads `DGRAPH_URL` and the port, wires up the three sections, shuts down cleanly on SIGTERM |
| `internal/graph/` | A tiny GraphQL client: posts a query with variables to Dgraph and decodes the result or its errors |
| `internal/web/erp/` | The ERP section: the order button's handler and the order mutation |
| `internal/web/hub/` | The data hub section: the state query, batch progress and the earlier orders |
| `internal/web/floor/` | The shop floor and logs section: empty for now, a heading on the page until stage 3 |
| `internal/web/static/` | `index.html`, `app.js`, `style.css`, embedded in the binary |
| `build/webapp.Dockerfile` (now `go-service.Dockerfile`) | Two-stage build into distroless, multi-platform |
| `.dockerignore` | Sends the build only `go.mod`, `cmd/` and `internal/` |
| `.github/workflows/webapp-image.yml` (now `images.yml`) | Builds and pushes the image when the web app changes |
| `deploy/k8s/base/webapp.yaml` | Deployment and ClusterIP Service |
| `deploy/k8s/base/webapp-network-policy.yaml` | Who can reach the web app |
| `deploy/k8s/base/placeholder.yaml` | Removed |
| `deploy/k8s/aws/webapp-ingress.yaml` | Was `placeholder-ingress.yaml`, now pointing at the web app |
| `deploy/k8s/aws/webapp-orders-ingress.yaml` | The rate-limit middlewares and an ingress for `/api/erp/orders` that uses them |
| `deploy/k8s/local/kustomization.yaml` | Swaps the GHCR image for the locally built one, which kind loads |
| `scripts/webapp-kind.sh` | Builds the image locally, loads it into kind and restarts the pod |
| `README.md` | Running the web app locally and on AWS; layout table updated |

## Steps

1. ✅ **Go.** Check the latest Go release (go1.27.5, checked 2026-12-21) and install it on the VM (ask first). `go mod init`, then a web app that serves the empty three-section page and `/healthz`. Run it on the VM and open it.
2. ✅ **Read the graph.** The GraphQL client and the state query. With kind's Dgraph forwarded on 8080, run the web app on the VM and check `/api/state` returns the four machines and no orders.
3. ✅ **The page.** The three sections, polling `/api/state` every 2 seconds and listing machines and orders. Change a machine's state with a mutation by hand and watch the page follow.
4. ✅ **Order button.** The ERP section and its mutation. Press it, check the page shows the order with 10 waiting batches, and query the graph to check 1 operations request, 10 work requests and 20 job orders, each pointing at its work master.
5. ✅ **Order history.** Press Order twice in a row and check two separate orders in the graph, the newest shown in full and the other in the list of earlier ones. Make more than 11 and check the list stops at 10. (IDs were to the second, so orders made in the same second sorted by their random tail, and the page could show an older one as the newest. IDs now carry milliseconds.)
6. ✅ **Image.** Write the Dockerfile, with both base images' latest tags and multi-platform digests looked up. Build it on the VM, check it runs as non-root and is small. (Done ahead of steps 3–5, which don't change the build: 16 MB, uid 65532, no shell; amd64 cross-builds too.)
7. ✅ **On kind.** `webapp.yaml`, its network policy and `webapp-kind.sh`; remove the placeholder. Apply, check the pod passes restricted with no warning, port-forward to `localhost:8081`, and repeat steps 4 and 5 through the pod. (kind v0.33.0 still the latest, checked 2026-12-21. Applied with no pod security warning; two presses through the pod added 2 orders, 20 work requests and 40 job orders, each job pointing at `mix-dough` or `bake-bread`; the newest was shown in full with the other first among 10 earlier ones. A pod in `default` timed out reaching the web app. The AWS overlay isn't deployable again until step 9 switches its ingress.)
8. ✅ **Build pipeline.** The GitHub Actions workflow, with a path filter so doc-only pushes build nothing, making the GHCR package public. Check the pushed image's index has arm64 and amd64, and pin the AWS image by digest. (The workflow only pushes from `main`, so this step lands in two PRs: the workflow first, then, once it has pushed an image and the package is public, the digest pin. The first push from `main` made `factory-webapp:7bb68d6…`; GHCR serves it without a login, so the package is public, and its index holds arm64 and amd64 images plus their build provenance. `webapp.yaml` now pins it by tag and index digest; the local overlay still swaps in `factory-webapp:local`, with no digest.)
9. ✅ **On AWS.** Switch the ingress to the web app and deploy with `aws-deploy.sh`. Check the page loads over HTTPS at the subdomain and the order button works. Check again that Dgraph isn't reachable: `/graphql`, `/admin` and `/alter` on the subdomain reach the web app's 404, not Dgraph. (The ingress and its certificate secret are now `webapp` and `webapp-tls`. `aws-deploy.sh` only applies, so the placeholder's ingress, Deployment, Service and certificate secret were deleted by hand first. Applied with no pod security warning, and Dgraph's pod wasn't restarted. Let's Encrypt issued the new certificate in under 10 seconds; `http://` redirects to `https://`. `/graphql`, `/admin`, `/alter`, `/api/graphql` and `/query` give the web app's 404, and a POST to `/graphql` its 405. Two presses on the public page made two orders, the newest shown in full with 10 waiting batches and the other first among the earlier ones.)
10. ✅ **Rate-limit the order button.** The `rateLimit` middleware and the `webapp-orders` ingress, deployed with `aws-deploy.sh`. Check the k3s Traefik version supports the settings used. Send 15 quick orders with curl and check the first 10 succeed and the rest get 429, then that a single order succeeds again about 6 seconds later. Check that the page keeps refreshing while the limit is hit, and that other paths aren't limited. The test orders stay, as history like any other. (Traefik 3.8.1 on the server. 15 quick orders gave 10 × 201 then 5 × 429, and one more succeeded 7 seconds later. A capitalised host, a host with `:443`, a client-sent `X-Factory-Rate-Bucket` and path variants (`?x=1`, `//`, `/./`, `%6f`, a trailing slash) all got 429 while the bucket was empty; `/API/…` reaches the web app's 405, which makes no order. `/api/state` gave 15 × 200 while orders got 429. The deploy reported Dgraph's StatefulSet as configured, but its pod and rollout revision didn't change.)
11. ✅ **Memory.** `kubectl top pod` for the web app on AWS, noted under "Things to know". (5 MiB idle, 7 MiB after 300 quick `/api/state` reads; see "Memory on AWS".)
12. ✅ **Docs.** README sections on running the web app on kind and on AWS, and the layout table.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Read the state query** in `internal/web/hub/` and run it yourself in Altair against `localhost:8080/graphql`. Then compare with what `/api/state` returns: the same data, reshaped for the page.
- **Watch the page follow the graph.** With the page open, set `mixer-1`'s `state` to `running` in Altair and see it change within 2 seconds. Set it back.
- **Press Order, then find it in the graph**: query the newest operations request with its work requests and job orders, and follow one job order to its work master.
- **Load an image into kind by hand**: `docker build`, `kind load docker-image`, `kubectl rollout restart`, and watch the new pod replace the old one. Then `kubectl exec` fails, since distroless has no shell: see why that's a feature.
- **Look at the image** with `docker buildx imagetools inspect ghcr.io/mattjustfyi/factory-webapp:<sha>`: one tag, two platforms, each with its own digest.
- **Try to reach Dgraph through the web app** on the public site (`/graphql`, `/admin`, `/api/graphql`) and see each one fail.

## Things to know

- **The web app has full admin rights on Dgraph.** Dgraph has no login, and the network policy lets every `factory` pod in. So the web app, the first public pod, could drop the graph if it had a bug or were taken over. It only ever runs its own fixed queries, and the browser never sends GraphQL, which keeps the risk small. Dgraph's ACL login (stage 1c's "Dgraph's admin API has no login") would let the web app have a read-and-write-only account; worth doing before the graph holds anything worth keeping.
- **Polling costs little.** One open page sends one small query every 2 seconds. Ten open pages is still nothing for Dgraph, but the rate isn't limited by anything other than how many people have the page open.
- **Nothing on the page deletes.** With no Reset, the web app only reads and adds. The worst a stranger can do is add orders, and the rate limit caps that at about 14,400 a day (some 450,000 records). How much disk that takes hasn't been measured.
- **The rate limit is shared.** Since it's one allowance for everyone, a script hitting it also blocks real visitors from ordering until it stops. That's the trade for keeping it simple; per-visitor limits would need the visitor's real IP, which k3s's load balancer may hide from Traefik.
- **The graph grows, slowly.** Each order adds 31 records (1 order, 10 batches, 20 jobs). Even thousands of orders are tiny for Dgraph, and the page only reads the newest 11.
- **Stock will run out once orders use it.** The starting flour lot covers 10 orders. In this stage nothing uses stock, but from stage 5 each finished order does, so stage 5 needs deliveries of new stock (new lots), as a real factory has, rather than a reset.
- **Memory on AWS: the web app uses almost nothing.** Measured with `kubectl top` on 2026-12-21, with the web app 39 minutes old and the graph holding the orders from steps 9 and 10. The web app used 5 MiB at rest. After 300 reads of `/api/state` on the public site, 10 at a time (all 200), it used 7 MiB. Its request is 32 MiB and its limit 128 MiB, so both have plenty of headroom and could come down later. Dgraph has grown since stage 1c: Alpha was at 171 MiB at rest and 323 MiB just after the reads, with Zero steady at 73 MiB. The node reported 2038 Mi (26%), up from 1758 Mi in stage 1c, mostly Dgraph. Redpanda, Restate and the simulators still have plenty of room. Alpha's growth under reads is the number to watch, not the web app's.
- **kind and imagePullPolicy.** A locally loaded image must not be pulled: the local overlay uses a fixed local tag with `imagePullPolicy: IfNotPresent`, and `webapp-kind.sh` restarts the Deployment after each load.

## Out of scope for this stage

- Restate, Redpanda and the simulators: nothing moves after an order is written.
- Live updates (SSE) and the factory drawing (stages 7 and 9).
- Logins for the site (stage 8), and per-visitor orders, per-visitor rate limits or caps.
- Dgraph's ACL login and a tighter network policy for Dgraph.
- Helm.
