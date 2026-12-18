# Factory

A small, fake bread factory running on Kubernetes, with a mini manufacturing data hub in the middle. It's a hands-on way to learn the parts such a hub is built on (Dgraph, Redpanda, Restate) and how data and triggers move between them.

The goals, architecture and staged build plan are in [docs/plan/working-plan.md](docs/plan/working-plan.md).

So far the factory is a graph: Dgraph in a local kind cluster, with an ISA-95-style GraphQL schema and the factory's starting data (two lines, four machines, materials, stock and the bread recipe).

## Running it locally

You need Docker, [kind](https://kind.sigs.k8s.io/), kubectl, curl and jq.

1. Create the cluster:

   ```bash
   kind create cluster --config deploy/kind/cluster.yaml
   ```

2. Run Dgraph and wait for it to be ready:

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

## Layout

| Path | What's there |
| --- | --- |
| `deploy/kind/` | kind cluster config |
| `deploy/k8s/` | Kubernetes files: `base/` plus a `local/` overlay (an `aws/` one comes later) |
| `graph/` | GraphQL schema, seed data and example queries |
| `scripts/` | Load and reset scripts for the graph |
| `docs/plan/` | Working plan and detailed stage plans |
| `docs/decisions.md` | Decision log |
