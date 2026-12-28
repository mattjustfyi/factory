# Industry research

How factories work in general, limited to what helps us understand Rhize and build this demo. Rhize itself is in [rhize.md](rhize.md), and the ISA-95 data model is in [isa-95.md](isa-95.md).

Checked 22 December 2026, [Governance](#governance) on 23 December, [PackML](#packml) on 26 December, and silent machines on 27 December. *(inferred)* marks our own reading. *(vendor)* marks a claim from a company selling something related. The eCFR pages block automated checks, so their text was read through eCFR's API instead.

## In short

- The business system (ERP) decides **what** to make. The factory floor decides **how and when**, and reports back what happened.
- The layer between them is the least standard part: a bought MES, a home-grown one, or paper. That gap is where Rhize sits.
- Laws ask for records, not for particular software.
- Most of the difficulty is in the joins between systems, and in data that doesn't match what physically happened *(inferred)*.

## The layers

The **Purdue model** sorts factory systems into levels. It began in the 1990s as a map of how data flows, and is now mostly used to plan network security ([Software Toolbox](https://softwaretoolbox.com/resources/what-is-purdue-model), *vendor*). ISA-95 grew out of it ([NIST](https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-82r3.pdf), D.1.5.1).

| Level | System | Does | Doesn't |
| --- | --- | --- | --- |
| 4 | **ERP** | Orders, purchasing, stock value, finance | Know what a machine is doing right now |
| 3 | **MES / MOM** | Sends out jobs, tracks lots, records what was made | Control machines, or do the accounts |
| 3 | **Historian** | Stores years of time-stamped readings | Decide or start any work |
| 2 | **SCADA / HMI** | Shows operators live state and alarms, sends commands down | Manage orders or trace lots |
| 1 | **PLC** | Runs a machine, in millisecond cycles | Know why it's running |
| 0 | **Sensors, motors, valves** | Measure and move the physical product | Decide anything |

Sources: [Software Toolbox](https://softwaretoolbox.com/resources/what-is-purdue-model) and [Palo Alto Networks](https://www.paloaltonetworks.com/cyberpedia/what-is-the-purdue-model-for-ics-security) for the levels, [Ignition](https://inductiveautomation.com/blog/node/3560) for MES and SCADA (all *vendor*). The "doesn't" column is partly *(inferred)*.

- **MES or MOM?** MES covers production. MOM adds quality, maintenance and inventory ([ISA](https://www.isa.org/web/acom/article/mes-mom-do-you-know-difference), *vendor author*). People often use them interchangeably *(inferred)*.
- **DCS** does the job of SCADA and PLCs together, for one site. It's common in refineries, chemicals and pharma ([NIST](https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-82r3.pdf), 2.3).
- **Levels describe jobs, not products.** Sources disagree on the edges: [ISA's own page](https://www.isa.org/standards-and-publications/isa-standards/isa-95-standard) puts PLCs at level 2 and SCADA at level 3, one higher than most.
- **Level 4 shouldn't talk directly to levels 0–2** ([NIST](https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-82r3.pdf), 5.2.3.1). Traffic between business and plant networks often has to stop in a buffer zone, nicknamed level 3.5.

**Specialist systems** often sit alongside: LIMS (lab results), QMS (quality), CMMS (maintenance), WMS (warehouse) and PLM (product design).

### PackML

PackML is a standard set of machine states and tag names, from ISA-TR88.00.02. It began in packaging. Machines that use it report the same state numbers, whoever built them. The ones that matter here:

| State | Meaning | [OPC's PackML spec](https://reference.opcfoundation.org/specs/OPC-30050/full) (table B.1) | [Rhize's simulator](https://github.com/libremfg/PackML-MQTT-Simulator/blob/master/src/packml-model.js) |
| --- | --- | --- | --- |
| **Idle** | Ready, waiting to start | 4 | 1 |
| **Execute** | Running | 6 | 6 |
| **Complete** | Finished | 17 | 17 |

- **Use 4 for idle.** The OPC spec follows the standard. In it, 1 means Clearing. The simulator's list, last changed in October 2024, looks like a mistake *(inferred)*.
- **Tag names:** the simulator reports the state as a number in `Status/StateCurrent` and takes `Command/Start` ([README](https://github.com/libremfg/PackML-MQTT-Simulator#readme)). We found no tag there for a text job ID.

## The ERP handoff

The exchange is small and much the same everywhere. Microsoft's [MES integration](https://learn.microsoft.com/en-us/dynamics365/supply-chain/production-control/mes-integration) is a clear public example:

- **Down:** released production orders, plus reference data such as recipes.
- **Up:** order started, good and bad quantities, materials used, time spent, order ended.

## What's required and what's common

| | |
| --- | --- |
| **Needed to run** | Machines with some kind of control. An automated line needs PLCs or similar *(inferred)* |
| **Required by law** | Records, which vary by industry. Paper can be enough *(inferred)* |
| **Very common** | ERP, SCADA or HMI, spreadsheets *(inferred)* |
| **Common in larger or regulated plants** | MES, historian, LIMS *(inferred)* |

**How many plants have an MES?** It depends who's asked. IoT Analytics estimates [8% of plants](https://iot-analytics.com/mes-vendors-replace-pen-paper-spreadsheets/) use a commercial one, and that about half run on paper and spreadsheets. A [Rockwell survey](https://www.manufacturingtomorrow.com/news/2026/07/14/93-of-manufacturers-have-mes-but-only-23-have-fully-integrated-it-new-rockwell-automation-report-finds-/27900/) *(vendor)* says 93% of manufacturers have one somewhere, but only 28% have it company-wide.

**Tracing food,** the rules closest to our bakery:

- **EU:** a business must know its direct suppliers and customers. Linking ingredient lots to finished lots inside the factory is [encouraged, not required](https://food.ec.europa.eu/system/files/2016-10/gfl_req_guidance_rev_8_en.pdf).
- **US:** records must identify the source of each ingredient in every finished lot, as far as that information is [reasonably available](https://www.ecfr.gov/current/title-21/section-1.345).

**Pharma** is stricter: electronic records need validated systems and time-stamped audit trails ([21 CFR Part 11](https://www.ecfr.gov/current/title-21/part-11)).

### Audit trail or historian?

Both are time-stamped history, but they answer different questions (checked 28 December 2026):

| | Audit trail | Historian |
| --- | --- | --- |
| **Holds** | Changes to records: [who, when, why, and the old and new values](https://www.parsec-corp.com/blog/audit-trails-vs-operational-history) *(vendor)* | [High-volume readings from the plant floor](https://rhize.com/blog/industrial-historians-and-time-series-databases-an-honest-discussion/) *(vendor)* |
| **Example** | A lot's quantity corrected from 500 to 450 kg | Oven temperature every second |
| **Used for** | Trusting the records | Watching and analysing the process |

- **One doesn't replace the other.** A full production history can still not say [who changed a record](https://www.parsec-corp.com/blog/audit-trails-vs-operational-history) *(vendor)*.
- **Tracing is a third thing:** which lots went into which. It follows materials, not edits to records (same source).

How Rhize does each is in [rhize.md](rhize.md#audit-trail-and-solace).

## Governance

In general, governance is about **who may decide what, and how you check they did**. It's wider than any product: tools can enforce the rules, but people have to set them *(inferred)*. The word covers several things:

| Kind | Means | In a factory |
| --- | --- | --- |
| **Data governance** | [Authority and control](https://dama-rmc.wildapricot.org/news/13242927) over data: planning, monitoring and enforcing. Covers policy, quality standards and oversight | Who owns the recipe, and what counts as a finished job *(inferred)* |
| **Change control** | Changes to recipes, PLC programs or MES settings are [assessed, approved, tested and released](https://www.symestic.com/en/blog/change-control-in-manufacturing) *(vendor)* | A new recipe can't reach a mixer until it's approved |
| **AI governance** | [Policies, procedures and accountability](https://www.cyber.gov.au/sites/default/files/2025-12/principles-for-the-secure-integration-of-artificial-intelligence-in-operational-technology.pdf) for decisions AI makes (section 3.1) | What an agent may change, and who answers for it |

- **Recipes are the clearest factory case.** A recipe moves from draft to approved, effective and retired. The usual failure is that [the recipe that ran isn't the one that was approved](https://sgsystemsglobal.com/glossary/master-recipe-governance/) *(vendor)*.
- **Pharma puts parts of it in law:** [21 CFR 11.10](https://www.ecfr.gov/current/title-21/section-11.10) requires limited access, authority checks, and audit trails that don't hide earlier values.
- **For AI in plants,** guidance from CISA and other agencies asks for clear responsibilities, regular audits, logs of inputs and outputs, and [people involved in critical actions](https://www.cyber.gov.au/sites/default/files/2025-12/principles-for-the-secure-integration-of-artificial-intelligence-in-operational-technology.pdf) (sections 3.1 and 4.1).
- **For AI agents,** OWASP advises few tools, narrow permissions and human approval for high-impact actions. The check should be made [outside the model](https://genai.owasp.org/llm2026/llm032026-excessive-agency/), not left to it.
- **App builders sell this too.** Tulip, a no-code factory app platform, also pitches [balancing governance with letting staff build apps](https://tulip.co/ebooks/the-guide-to-balancing-citizen-development-governance/) *(vendor)*.

**Compared with Rhize:** its [use of the word](rhize.md#governance) fits, but is narrower. It covers the controls a platform can enforce (schema, access, audit, review), and says little about the human side: who owns each kind of data, who approves changes and how disputes are settled *(inferred)*.

## Real combinations

| Company | Stack |
| --- | --- |
| **AriZona Beverages** | SAP, with Sepasoft MES on Ignition SCADA ([Ignition](https://inductiveautomation.com/blog/node/3560), *vendor*) |
| **Moderna, in 2019** | SAP, Syncade MES, DeltaV DCS, PI historian, LabVantage LIMS, joined by Boomi ([AWS talk](https://d1.awsstatic.com/events/reinvent/2019/Modernizing_pharmaceutical_manufacturing_with_IoT_and_AIML_MFG203.pdf)). It now uses Rhize for [batch records](https://rhize.com/use-cases/) |
| **BlueScope Steel** | Dynamics 365, with its own apps on [Rhize](https://rhize.com/use-cases/) |

**Why companies are choosing now:** SAP's older factory products, ME and MII, leave mainstream support at the end of 2027 and extended support at the end of 2030 ([LeverX](https://leverx.com/de/blog/sap-me-mii-wartungsende), in German). Rhize [targets these customers](https://rhize.com/blog/rhize-is-the-best-replacement-for-sap-me-and-mii).

## What newcomers miss

**Data from machines**

- **A short signal can be missed.** Many connections sample a value at intervals, so a "done" that flicks on and off [between samples](https://reference.opcfoundation.org/specs/OPC-10000-4/5.13.1.2) is never seen. One common fix is a [handshake](https://tallrain.blogspot.com/2023/02/mes-plc-handshaking-methods-mes-in.html): each side holds its signal until the other confirms.
- **A reading is more than a number.** OPC UA sends a quality status and timestamps with each value, and says to [check the status](https://reference.opcfoundation.org/specs/OPC-10000-4/7.11) before using it. A broken sensor isn't a zero.
- **A silent machine and a slow job are different problems.** A [heartbeat](https://industrialmonitordirect.com/blogs/knowledgebase/watchdog-timer-wdt-technical-reference-plc-scan-process-monitoring-and-communication-heartbeats) *(vendor)* shows the connection is alive. A separate timer on the job catches one that takes too long. The same guide suggests 20–30% over the normal time. In MQTT Sparkplug, a common way to publish plant data, the broker [announces when a connection drops](https://www.hivemq.com/blog/decoding-operational-behavior-mqtt-sparkplug-iiot/) *(vendor)*. We found no general rule for what an MES does when a job's *done* never comes (checked 27 December 2026).

**Records and reality**

- **"Materials used" is often calculated, not measured.** Backflushing multiplies the recipe by the output, so it can [hide scrap](https://learn.microsoft.com/en-us/dynamics365/business-central/production-how-to-flush-components-according-to-operation-output).
- **"Monday" needs a definition.** Night shifts cross midnight, and some systems count the [whole shift](https://support.ofsystems.com/the-concept-of-a-day-in-ofs) on the day it started. Clock changes have [broken reports](https://status.machinemetrics.com/incidents/nm7w47ldj9gl) too.
- **OEE scores rarely compare.** This common measure of machine productivity depends on what each plant counts as [planned downtime and full speed](https://evocon.com/articles/top-8-oee-calculation-mistakes/) *(vendor)*.

**Keeping running**

- **The line can't wait for the network.** Time-critical functions [stay on site](https://www.isa.org/web/acom/article/architecting-resilient-mes), and systems [queue messages](https://www.siemens.com/en-gb/content/architecture-hub/op-center/) *(vendor)* until the other system is back.
- **Equipment lasts 10–15 years,** and outages are planned days or weeks ahead ([NIST](https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-82r3.pdf), table 1). Expect old, mixed equipment and few chances to change it.
- **Safety is separate.** Safety systems are often [independent of other controls](https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-82r3.pdf) (2.3.7), so a data hub should never be what keeps people safe *(inferred)*.

**Projects**

- **The last 20% takes most of the work.** Rhize's CTO describes a simple MES project that spent [80% of its time](https://itotinsider.substack.com/p/industrial-dataops-7-with-rhize-geoff) on the 20% that didn't fit the product *(vendor)*.
- **A shared message broker isn't a shared model.** The popular *unified namespace* puts live plant data in one place, but without an agreed structure it [becomes a mess](https://itotinsider.substack.com/p/industrial-dataops-7-with-rhize-geoff) *(vendor)*.

## In a real bakery

From [Fabrico's guide to bakery systems](https://www.fabrico.io/blog/mes-for-bakeries/) *(vendor)*:

- **Dough can't wait.** It keeps rising after mixing, so a 12-minute stop can ruin the next batch.
- **The oven sets the pace.** Short stops earlier in the line show up later as gaps in the oven.
- **Allergens affect the schedule.** Products share lines, so the order they run in and the cleaning between them matter.
- **Lot tracing usually lives in the ERP or a full MES,** and recipes in the system that weighs ingredients.
