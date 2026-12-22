# ✅ Stage 1a: the factory in a graph

Dec 17, 2026 · detailed plan for stage 1a of the [working plan](working-plan.md)

## Goal

A kind cluster on the Mac running Dgraph as one pod, with an ISA-95-style GraphQL schema and the factory's starting data loaded. You can query the factory through Dgraph's GraphQL endpoint.

**Done when:** the example queries below return the factory from `http://localhost:8080/graphql`, and the data survives the Dgraph pod being deleted and recreated.

## Decisions

These shape the schema, and the schema shapes every later stage. The working plan's "Words used in this plan" table maps the everyday words (order, batch, job) to the ISA-95 names used here.

### Decided

- **The order is an operations request.** The 1,000-loaf order stands for what an ERP sends: what to make, not how. The factory then turns it into work requests. In this stage that's just the schema; the split itself is done by the start order workflow (written straight to the graph in stage 2, moved into Restate in stage 6).
- **Each batch is a work request with two job orders.** A mix job order runs on a mixer and a bake job order on an oven. Each job order is one step on one machine, with a simple dispatch status (waiting, running, completed). A batch's progress (*waiting → mixing → mixed → baking → done*) is read from its two job orders rather than stored.
- **The recipe goes in the graph now**, as two work masters: Mix dough and Bake bread. Each says which kind of machine it runs on and what goes in and comes out, per loaf. Each job order points at one work master.
- **Machine readings are named values defined by the machine type.** Each machine type lists the readings its machines have ("a mixer has `state` and `jobOrder`"), with each reading's data type and unit. Each machine stores one value per reading. The code that handles machine updates only ever does "set reading X on machine Y to Z", and rules point at a reading on the type ("when a mixer's `state` becomes done"). A new reading, such as oven temperature, is a data change, not a schema or code change. This keeps the mini ISA-95 service (stage 4) and its rules (stage 5) generic instead of hard-coded to mixers and ovens, which is how the data hub works. The cost is wordier queries.

  This still normalises the data: the reading names and data types are set once per machine type, and every machine of that type uses them. The mini ISA-95 service refuses any reading that isn't on the machine type's list. Translating a controller's own tag names and values (`MX1_STS = 3`) into the standard ones is left to a later stage (data source bindings).

- **Stick to ISA-95 and the data hub.** Every type and field should be in ISA-95 or in the data hub's schema. Add our own only if we really need it for our use case, and avoid that.

## Smaller choices (made here; easy to change)

- **IDs.** Every type gets `id: String! @id` with readable values (`mixer-1`, `flour`, `flour-lot-0001`), plus a `label` for display. Simulators key Redpanda messages by equipment ID in stage 3, so these IDs need to be stable and human-readable rather than Dgraph's own uids.
- **Equipment hierarchy.** One `Equipment` type with an `equipmentLevel` (Site, ProductionLine, WorkUnit) and parent/children links, rather than a type per level. Site → line → machine, skipping ISA-95's Enterprise and Area levels until something needs them.
- **Genealogy.** Lots don't link to each other directly. A job response records *material actuals*: which lots it consumed and which it produced. "What went into this bread lot?" goes bread lot → job response that produced it → lots it consumed → and so on. This is the ISA-95 shape, and the plan already says genealogy hangs off job responses.
- **No versioning.** ISA-95 (and the data hub) version definitions like equipment and work masters. Left out.
- **Field names.** PascalCase types and camelCase fields, following ISA-95 names where they exist (`equipmentLevel`, `materialUse`, `dispatchStatus`, `requestState`), and the data hub's names where ISA-95 has none (`label`, `baseUnitOfMeasure`, `quantity` on orders and jobs).

## Schema sketch

The real schema goes in `graph/schema.graphql`.

| Type | Key fields | Notes |
| --- | --- | --- |
| `Equipment` | id, label, equipmentLevel, equipmentClass, parent, children, properties | Site, lines and machines |
| `EquipmentClass` | id, label, equipment, properties | Mixer, Oven |
| `EquipmentClassProperty` | id, label, equipmentClass, dataType, unitOfMeasure | A reading a machine type has: `state` and `jobOrder` on each class. Rules attach here later |
| `EquipmentProperty` | id, equipment, classProperty, value | One per machine per reading. Holds the live value. Data source bindings attach here later |
| `MaterialDefinition` | id, label, baseUnitOfMeasure, lots | Flour, water, yeast, dough, bread |
| `MaterialLot` | id, materialDefinition, quantity, unitOfMeasure, status | Starting stock now; dough and bread lots later |
| `WorkMaster` | id, label, equipmentClass, materialSpecifications | Mix dough, Bake bread |
| `MaterialSpecification` | id, workMaster, materialDefinition, materialUse, quantity, unitOfMeasure | `materialUse` is Consumed or Produced. The quantity is for one unit of a job order's quantity (one loaf), so nothing in the schema says "loaf" |
| `OperationsRequest` | id, label, quantity, requestState, workRequests | The order from ERP. Written from stage 2 |
| `WorkRequest` | id, label, operationsRequest, quantity, jobOrders | A batch. No batch number: that's ISA-88, not ISA-95. The id and label ("Batch 3") are enough |
| `JobOrder` | id, workRequest, workMaster, equipment, quantity, dispatchStatus, jobResponse | A mix or bake job. `equipment` is the machine it was sent to, empty until then |
| `JobResponse` | id, jobOrder, equipment, startTime, endTime, materialActuals | What a job order actually did |
| `MaterialActual` | id, jobResponse, materialLot, materialUse, quantity, unitOfMeasure | Genealogy edges |

Enums: `EquipmentLevel`, `MaterialUse`, `DispatchStatus`, `RequestState`, `LotStatus`, `PropertyDataType`. Status values are a subset of ISA-95's (Waiting, Running, Completed), and data types use ISA-95's names (string, integer, float, boolean). Two-way links use `@hasInverse`. Fields that pages and rules filter on (ids, states, levels) get `@search`.

Only equipment, classes, materials, lots and work masters get data in this stage. The order, batch and job types exist so stage 2 can write to them.

## Starting data

| What | Data |
| --- | --- |
| Site | `bakery` |
| Lines | `line-1`, `line-2` (children of `bakery`) |
| Equipment classes | `mixer`, `oven`, each with class properties `state` (a string: idle, running or done) and `jobOrder` (a string) |
| Machines | `mixer-1` and `oven-1` under `line-1`; `mixer-2` and `oven-2` under `line-2`. Each with `state = idle` and an empty `jobOrder` |
| Materials | `flour`, `water`, `yeast` (kg); `dough` (kg); `bread` (loaves) |
| Stock lots | `flour-lot-0001` 500,000 kg, `water-lot-0001` 350,000 kg, `yeast-lot-0001` 10,000 kg: enough for 1,000 orders (raised from 10 orders' worth on 2026-12-22, so stock doesn't run out before there's a way to deliver more) |
| Work masters | `mix-dough` on `mixer`: consumes 0.5 kg flour, 0.35 kg water, 0.01 kg yeast, produces 0.86 kg dough. `bake-bread` on `oven`: consumes 0.86 kg dough, produces 1 loaf. Quantities are per loaf of the job order |

Whether lots actually go down as they're used is a stage 5 question; the schema just has a `quantity`.

## Files

| File | What it is |
| --- | --- |
| `deploy/kind/cluster.yaml` | kind cluster config: one node, named `factory` |
| `deploy/k8s/base/namespace.yaml` | The `factory` namespace |
| `deploy/k8s/base/dgraph.yaml` | Dgraph StatefulSet (1 replica, volume claim, readiness probe, memory limits) and a ClusterIP Service on 8080 (HTTP) and 9080 (gRPC) |
| `deploy/k8s/base/kustomization.yaml`, `deploy/k8s/local/kustomization.yaml` | So `kubectl apply -k deploy/k8s/local` brings it all up. Kustomize is built into kubectl, and the existing base/local/aws folders suit it. AWS gets its own overlay in stage 1b |
| `graph/schema.graphql` | The GraphQL schema |
| `graph/seed/*.json` | Starting data as GraphQL mutations, one file per group (equipment, materials, work masters) |
| `graph/queries/*.graphql` | The example queries below |
| `scripts/graph-load.sh` | Posts the schema to `/admin/schema`, waits for it to apply, then runs the seed mutations |
| `scripts/graph-reset.sh` | Drops all data and schema, then runs `graph-load.sh` |
| `README.md` (or a short section in it) | How to bring the cluster up and load the graph |

The volume uses the cluster's default storage class (`standard` in kind, `local-path` in k3s), so the same base file works in both.

The seed mutations use `upsert: true`, so loading twice doesn't create duplicates.

## Steps

1. ✅ **Check the image.** The latest Dgraph release is v25.5.1 (checked 2026-12-17). Confirm `dgraph/standalone:v25.5.1` exists for arm64 (both the Mac and the EC2 server are ARM). Run it once with Docker and post a tiny schema to `/admin/schema` to confirm GraphQL works in v25. While it's running, check how extra Alpha flags reach the standalone image (stage 7 needs CDC turned on), so that stage doesn't force a switch away from standalone.
2. ✅ **Cluster.** Install kind (latest is v0.33.0, checked 2026-12-17; defaults to Kubernetes v1.37.0) and create the cluster from `deploy/kind/cluster.yaml`.
3. ✅ **Dgraph.** Write the namespace, StatefulSet, Service and kustomization files. Apply them and wait for the pod to be ready.
4. ✅ **Schema.** Write `graph/schema.graphql` and post it through a port-forward.
5. ✅ **Seed.** Write the seed files and `graph-load.sh`. Load, then load again to check nothing doubles.
6. ✅ **Queries.** Write the example queries and run them.
7. ✅ **Persistence.** Delete the Dgraph pod, let the StatefulSet recreate it, rerun the queries.
8. ✅ **Reset.** Write `graph-reset.sh` and check a reset ends in the same state as a fresh load.
9. ✅ **Docs.** README section on running it locally.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Create the cluster and run Dgraph.** `kind create cluster`, `kubectl apply -k`, then `kubectl get pods -w`, `kubectl describe pod` and `kubectl logs` to watch it come up.
- **Port-forward and post the schema** by hand with curl, before using the script. Then open `/graphql` in a GraphQL client (Altair, Insomnia or similar) and look at what Dgraph generated from it: the `query…`, `get…`, `add…` and `update…` operations.
- **Write one query yourself**, e.g. every machine on line 2 with its class and current state.
- **Write one mutation yourself**, e.g. set `mixer-1`'s `state` property to `running`, query it, then set it back. This is exactly what the mini ISA-95 service will do in stage 4.
- **Kill the pod** (`kubectl delete pod`) and check the data is still there afterwards. Then try `kind delete cluster` and see that it isn't: that's why the load script exists.
- **Optional:** look at the same data in DQL, Dgraph's own query language, to see how the GraphQL types map to predicates underneath.

## Example queries

These go in `graph/queries/` and are the "done when" check.

- **Factory layout:** the site, its lines, and each line's machines with class and property values.
- **One machine:** `mixer-1` with its line, class and current `state`.
- **Materials and stock:** every material definition, with its lots and quantities.
- **Recipe:** each work master with its equipment class and material specifications.

## Things to know

- **Dgraph has no auth here.** The standalone image has no login, and `/admin` can drop everything. It's fine behind a port-forward. On AWS (stage 1b) it must stay a ClusterIP service, never on the ingress.
- **Schema changes aren't migrations.** Posting a new GraphQL schema replaces the old one but leaves existing data in place. Renaming or retyping a field leaves the old data behind under the old name. While the schema is settling, reset and reload rather than patching.
- **Admin access from outside the pod.** The standalone image's start script (`/run.sh`) sets `DGRAPH_ALPHA_SECURITY='whitelist=0.0.0.0/0'`, so admin operations are allowed from any address. Port-forwarding works, and so does any pod in the cluster: another reason Dgraph must never be exposed.
- **Extra Alpha flags.** `/run.sh` just runs `dgraph zero &` then `dgraph alpha`, and Alpha reads any flag from a `DGRAPH_ALPHA_<FLAG>` environment variable. So stage 7 can turn on CDC with an env var on the pod, e.g. `DGRAPH_ALPHA_CDC='kafka=redpanda:9092'` (v25.5.1 still has the `--cdc` superflag). No need to leave the standalone image. The one flag you can't set this way is `--security`, because `/run.sh` overwrites it.
- **Slow, unclean shutdown.** `/run.sh` is a bash script running as the container's main process, and it doesn't pass SIGTERM on to Zero and Alpha. Deleting the pod waits the full 30-second grace period, then Kubernetes kills it and the old pod shows `Error`. Dgraph recovers from its write-ahead log on start, so the data survives (checked in step 7), but every restart is a crash. If it starts to matter, replace `/run.sh` with a start command that passes SIGTERM on and sets `DGRAPH_ALPHA_SECURITY` itself.
- **Image.** `dgraph/standalone:v25.5.1` is built for both linux/amd64 and linux/arm64.
- **Memory.** The EC2 server has 8 GB shared with Redpanda, Restate and the Go services. Give Dgraph a limit around 2 GB from the start, so local runs show early whether that's enough.
- **kind data is throwaway.** `kind delete cluster` deletes the volume too. Anything that matters lives in `graph/`, not in the database.

## Out of scope for this stage

- Orders, batches and job data (stage 2 writes them).
- Lot quantities going down as they're used (stage 5).
- AWS (stage 1b), Helm (later), the Ratel UI, backups.
