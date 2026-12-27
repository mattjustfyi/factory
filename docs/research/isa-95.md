# ISA-95 for this project

A simplified reference to the parts of ISA-95 this project uses, so the graph and plans stay close to it. It isn't a summary of the whole standard. How Rhize works is in [rhize.md](rhize.md).

Checked 22 December 2026. The standard itself is paid, so this comes from public sources:

- **[Rhize's ISA-95 guide](https://docs.rhize.com/isa-95/how-to-speak-isa-95/):** what the terms mean and how Rhize uses them.
- **[B2MML](https://github.com/MESAInternational/B2MML-BatchML):** MESA's XML version of ISA-95, used here for exact field names and allowed values.
- **[OPC UA for ISA-95 job control](https://reference.opcfoundation.org/specs/OPC-10031-4/4.1):** used here only for what the job terms mean.

*(inferred)* marks our own reading.

## What it is

ISA-95 is a shared vocabulary and data model for what a factory has, what it's asked to do and what it did. It covers level 3 (running the factory: MES, the data hub) and its exchange with level 4 (the business: ERP).

It doesn't cover how machines talk. Machines report simple values, and the data hub turns them into ISA-95 records.

**A handy rule:** names starting with "operations" are the business's view (level 4). Names starting with "work" or "job" are the factory's view (level 3).

## The main pattern

Work is described three times: how it should be done, what was asked for and what happened. Each has its own word for the resources involved.

| | Definition | Request | Result |
| --- | --- | --- | --- |
| **Business (level 4)** | Operations definition | Operations request | Operations response |
| **Factory (level 3)** | Work master | Work request → job order | Work response → job response |
| **Resources are called** | Specifications | Requirements | Actuals |
| **Bakery example** | Mixing takes 500 g of flour per loaf | Mix batch 3 on Mixer 1 | Mixer 1 used 50 kg of flour lot 1 |

## Equipment

- **Equipment** is defined by its role in production. Pieces of equipment are made up of other equipment, which gives the hierarchy.
- **Equipment class** groups equipment with the same purpose, such as Mixer.
- **Properties** are values. A class property says what every member has, and an equipment property holds one machine's value and maps to the class property.
- **Levels** run Enterprise → Site → Area → work center → work unit. *Work center* and *work unit* are general terms, with specific kinds for each type of production. A production line is a kind of work center.
- **Work units** are the lowest level here, and typically run one order at a time. PLCs and other controls sit below this model.

**Here:** Site → ProductionLine → WorkUnit. We skip Enterprise and Area.

Source: [equipment](https://docs.rhize.com/isa-95/resources/equipment/)

## Materials

- **Material definition:** a kind of material, such as flour or dough. Intermediates count too.
- **Material lot:** a uniquely identifiable amount of one definition, such as flour lot 1.
- **Material class** (groups of definitions) and **sublots** (identifiable parts of a lot) exist, but we don't use them.

A lot has two separate condition fields:

| Field | Says | Values |
| --- | --- | --- |
| **Status** | The lot's condition, such as a quality result | No fixed list in B2MML |
| **Disposition** | Whether it can be used | Planned (doesn't exist yet), In-Process, Restricted, UnRestricted, Closed (used up, sold or disposed of) |

**Material use** says what a job does with a material. The values that matter here:

- **Consumed:** used up, and tracked by lot.
- **Produced:** made by the job.
- **Consumable:** used, but not tracked by lot, such as a pallet.

By-products, co-products, yield and samples have values too.

**Genealogy** (which lots went into which) can be recorded two ways:

- **Through jobs:** a job response's material actuals list the lots it consumed and produced.
- **Directly:** a lot is "assembled from" other lots. Rhize's [genealogy guide](https://docs.rhize.com/use-cases/genealogy/), which uses a baking example, follows this link: `isAssembledFromMaterialLot` goes back to the ingredients. The database fills in the opposite link, `isComponentOfMaterialLot`, which goes forward to what a lot ended up in. The guide's quick template for the forward direction uses the backward link, but its worked example uses `isComponentOfMaterialLot`, which is almost certainly right *(inferred: it matches the guide's own definitions)*.

**Here:** we record it through jobs only.

Sources: [material](https://docs.rhize.com/isa-95/resources/material/), [genealogy](https://docs.rhize.com/use-cases/genealogy/), [work masters](https://docs.rhize.com/isa-95/models-of-work/work-masters/)

## Defining work

- **Work master:** the resources and instructions for one unit of work, such as mixing dough. It holds specifications for materials, equipment and people, plus parameters such as mixing time.
- **Work directive:** a copy of the work master for one particular job, made when the job is dispatched. Changes for that job, such as a substitute ingredient, go in the copy.
- **Process segment:** a step as the business sees it, such as "mixing", shared by many products. Work masters can point to one.

**Here:** two work masters, Mix dough and Bake bread. No work directives or process segments.

Sources: [work masters](https://docs.rhize.com/isa-95/models-of-work/work-masters/), [process segments](https://docs.rhize.com/isa-95/models-of-work/process-segments/)

## Asking for work

1. **Operations request:** what the business wants made. In the standard, the material and quantity sit in *segment requirements* inside it.
2. **Work request:** a group of job orders that makes something. Often there's one per operations request, but an order can be split: OPC's example runs an order for 1,000,000 bottles as four work requests of 250,000.
3. **Job order:** the smallest scheduled piece of work. It names a work master and lists its material and equipment requirements.

Schedules sit above both kinds of request. We don't use them.

**Here:** the 1,000-loaf order is an operations request, each batch of 100 is a work request, and each batch has a mix and a bake job order.

### Statuses

| Applies to | Field | Values |
| --- | --- | --- |
| Operations request, work request | Request state | Forecast, Released, **Waiting**, Ready, **Running**, **Completed**, Cancelled, Aborted, Held, Suspended, Closed |
| Job order | Dispatch status | **Waiting**, Pending, Ready, Dispatched, **Running**, **Completed**, Cancelled, Aborted, Held, Suspended, Closed |
| Job response | Job state | Waiting, Ready, Running, Completed, Aborted, Held, Paused, Suspended, Closed |

We use the ones in bold. Others that could come up in later stages *(inferred meanings)*:

- **Ready:** everything the job needs is in place, so it could start.
- **Dispatched:** sent to the machine or its control system, but not reported as running yet.
- **Held:** stopped by a problem, such as missing materials.

## Recording what happened

- **Job response:** what happened for one job order: start and end times, job state, and actuals.
- **Equipment actual:** the machine that really did it.
- **Material actual:** a lot really used or made, with its material use and quantity.
- **Work response and operations response:** the same idea for a whole work request, and for what's reported back to the business. We don't use them.

**Here:** a job response has times, the machine and its material actuals.

Source: [B2MML work performance](https://github.com/MESAInternational/B2MML-BatchML/blob/master/Schema/B2MML-WorkPerformance.xsd)

## Where our graph is simpler

These differences are simplifications, compared with [the schema](../../graph/schema.graphql):

| Our graph | ISA-95 |
| --- | --- |
| A quantity directly on orders, batches and jobs | Quantities sit in material requirements |
| An order doesn't say what it's for, since we only make bread | A material requirement names the material |
| A job order links straight to its machine | An equipment requirement |
| A work master links straight to an equipment class | An equipment specification |
| A job response links straight to its machine | An equipment actual |
| Job orders point at the work master | Dispatching makes a work directive |
| A batch's progress is worked out from its jobs | Work requests have a request state |
| A lot has one status: Available or Consumed | Status and disposition are separate, and neither value is an ISA-95 disposition. The closest are UnRestricted and Closed |
| Nothing is versioned | Equipment, materials and work masters have versions |
| A job order has a problem field of our own (late, stuck or not responding) | The closest is the `Held` dispatch status, which would replace waiting or running |

## Left out on purpose

These parts of ISA-95 don't matter here yet: people, physical assets (the physical machine filling an equipment role), maintenance, quality and inventory operations, capability and capacity, schedules, work calendars and events.
