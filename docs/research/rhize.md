# Rhize research

How Rhize works, from public sources, so this project stays close to it. How factories work in general is in [industry.md](industry.md).

Checked 22 December 2026 against the docs for Rhize 4.6.1, and [Governance](#governance) on 23 December against the new website too. Rhize's [public GitHub repos](https://github.com/libremfg) were checked on 26 December.

**How to read this:** anything unmarked is stated in Rhize's docs or release notes. *(inferred)* means it's our best guess. Numbers like (4.4.0) are the release whose notes mention it.

## In short

- An agent near the machines publishes raw value changes to Kafka/Redpanda.
- The ISA-95 service matches each value to a property of a piece of equipment in the graph.
- Rules on the equipment class decide whether a change starts a BPMN workflow.
- Workflows run durably on Restate and read and write the graph, RhizeDB.
- QuestDB keeps the history of equipment readings.
- People, apps and the ERP reach the data through one GraphQL API.

## Architecture

Solid lines are documented. The dashed line is inferred, and the docs don't settle it: see [how a matched rule starts a workflow](#how-a-matched-rule-starts-a-workflow). The Purdue levels (the usual way factories layer their networks, from machines at 0 to business systems at 4) are also inferred: the docs don't say which level Rhize runs at.

Rhize's own [service diagram](https://docs.rhize.com/images/arch/rhize-service-architecture.png) (November 2026) leaves out Kafka and sends the agent's readings straight to Restate. The diagram here follows the [install guide](https://docs.rhize.com/latest/deploy/install/services/), which puts Redpanda in front of Restate as a buffer.

The [platform page](https://rhize.com/platform/) has a newer, animated version of the service diagram (checked 27 December 2026). It shows nearly the same flows, and also leaves out the buffer. Its large "Broker" box is most likely the event broker below, not that buffer *(inferred)*: the agent's readings don't pass through it. One line differs: change data capture runs from the custom frontend to the broker, not from Rhize. The docs only describe CDC as coming from the database, so this may be a drawing slip *(inferred)*.

```mermaid
flowchart TB
    subgraph L4["Level 4: business systems"]
        ERP["ERP"]
        Apps["Custom apps, AI agents"]
        BI["Analytics: Grafana, Seeq"]
    end

    subgraph L3["Level 3: site operations (Rhize, on the customer's Kubernetes)"]
        UI["Admin UI and Portal"]
        API["GraphQL API"]
        DB[("RhizeDB<br/>ISA-95 graph")]
        TS[("QuestDB<br/>reading history")]
        ISA["ISA-95 service"]
        WF["Workflow service<br/>(BPMN)"]
        RS["Restate"]
        BUS["Kafka / Redpanda"]
        EB["Event broker<br/>(for example Solace)"]
        AUD[("Audit trail")]
    end

    subgraph L2["Level 2: supervisory"]
        AG["Rhize Agent"]
        SC["SCADA, OPC UA servers,<br/>MQTT brokers"]
    end

    subgraph L01["Levels 0 and 1: control and field"]
        PLC["PLCs, sensors, machines"]
    end

    PLC --> SC
    SC <-->|read / write| AG
    AG -->|value changes| BUS
    BUS --> RS
    RS -->|value changes| ISA
    RS <-->|runs steps| WF
    RS -->|commands| AG
    ISA --> DB
    ISA -->|history| TS
    ISA -.->|rule matched| RS
    ISA -->|rule events| EB
    EB <-->|messages| WF
    WF -->|reads and writes| API
    API --- DB
    DB -->|"change events (CDC)"| EB
    EB --> AUD
    ERP -->|orders| API
    Apps --> API
    UI --> API
    BI --> API
    EB -->|events| ERP
```

## One event, end to end

This is the example in [How Rhize works](https://docs.rhize.com/about-rhize/how-rhize-works/):

1. A piece of equipment publishes its status over MQTT.
2. A Rhize Agent sees the change and publishes it to the Kafka topic `TestResult`.
3. A BPMN process subscribes to that equipment's subtopic. When the status changes to `fail`, it publishes a maintenance order to the broker.
4. The ERP subscribes to the `maintenance` topic and prepares a document for the maintenance crew.

Step 3 is probably out of date *(inferred)*, because the docs disagree on whether a Kafka topic can start a workflow:

- **No:** the newer [workflow configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/workflow-configuration/) (October 2026) only takes these messages from MQTT or AMQP brokers, and [4.2.0](https://docs.rhize.com/releases/4-2-0/) says message starts moved off Kafka topics.
- **Yes:** [create workflow](https://docs.rhize.com/latest/how-to/bpmn/create-workflow/) says workflows can subscribe over MQTT, Kafka and OPC UA.

That example starts the workflow from a message. The other common route is a rule, from the [rule tutorial](https://docs.rhize.com/latest/how-to/publish-subscribe/create-equipment-class-rule/):

1. A data source has a topic, such as `Oven/OrderNumber`.
2. An equipment class has a property marked `BOUND`, and each piece of equipment ties that property to a topic.
3. A rule on the class names the property that triggers it, an expression, and the workflow to run. Expressions often compare the new value with the last one: `orderNumber.current.value != orderNumber.previous.value`.
4. If the expression is true, the workflow starts, and values can be passed to it. The first message on a topic doesn't trigger the rule, because there's no previous value yet.

The tutorial writes the expression with `OrderNumber`, but its property is `orderNumber` and it says matching is case-sensitive, so we've corrected it here.

### How a matched rule starts a workflow

The docs don't say outright, and their sources point two ways:

- **Through Restate:** almost certainly how it works now *(inferred)*. [4.6.0](https://docs.rhize.com/releases/4-6-0/) (November 2026) says timer-started workflows now run "on the same workflow engine as rule-started workflows", and [4.6.1](https://docs.rhize.com/releases/4-6-1/) (December 2026) left only the engine built on Restate. The [ISA-95 configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/) has a Restate address for calling other services but no setting for publishing to a broker, and workflow runs start with a [`CreateAndRun` call in Restate](https://docs.rhize.com/latest/deploy/maintain/manage-workflow-versions/).
- **Through a broker:** Rhize's [service diagram](https://docs.rhize.com/images/arch/rhize-service-architecture.png) shows the ISA-95 service sending rule events to a broker, and workflows taking commands from a queue on it. It doesn't say that the events are what start the workflows. The [rule tutorial](https://docs.rhize.com/latest/how-to/publish-subscribe/create-equipment-class-rule/) (written 2024, edited since) describes the `RuleTriggered` message as a sign that the rule *has been* triggered, so it's probably only a notification *(inferred)*.

The ISA-95 service handles the rules, but the workflow service may do part of the check *(inferred: [4.2.0](https://docs.rhize.com/releases/4-2-0/) lists rule evaluation work under both)*.

## Components

### Rhize Agent

- Collects data from the plant and publishes it to the message broker. It typically runs at the edge, outside the cluster.
- Reads OPC UA, MQTT, Kafka, Azure Service Bus and Azure Event Hubs.
- **Which "broker" the readings go to is probably Redpanda** *(inferred, checked 30 December 2026)*. The [install guide](https://docs.rhize.com/latest/deploy/install/services/) says the agent requires Redpanda "and an event broker service", and offers Solace for the second. But it says to check the agent works in the Redpanda UI, and Solace isn't one of the egress handlers below. Why the agent would need an event broker too isn't stated: it may be left over from when it required NATS.
- **The website lists four of these.** The Deployment card on the [platform page](https://rhize.com/platform/#ops) (the text shows when expanded; checked 28 December 2026) says "lightweight edge agents connect to your machines over OPC UA, MQTT, Kafka and Azure Event Hub". It leaves out Service Bus, probably just to keep it short *(inferred)*. Kafka and Event Hubs are message brokers, so with those the data most likely comes from another system that already collected it, not straight from a machine *(inferred)*.
- **Whether it holds readings during an outage isn't stated.** The [sizing guide](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/) gives the agent one persistent volume without saying what it's for. The [agent configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/) describes no local buffer (checked 28 December 2026). It does say a Kafka source resumes from the last message read after a restart, and that an MQTT broker only queues missed messages with MQTT 3.1.1 and a quality of service above 0.
- Each agent serves one data source. It reads what to subscribe to from that data source's record in RhizeDB, found by `datasource.id`.
- Publishes the value changes it sees to each configured "egress" handler: Kafka, HTTP or NATS. Small numeric changes can be filtered out first with a "deadband" (4.3.0). For Kafka, regex patterns can send different tags to different topics.
- Also takes commands: read a tag, write a value or call a method on a device. Callers reach it through Restate. MQTT sources only accept writes, and Kafka and Azure sources accept no commands.
- **Repeated messages: the docs disagree.** A data source topic has a [deduplication key](https://docs.rhize.com/latest/how-to/model/master-definitions/) (in the docs since 3.0.3), but the [agent configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/) (added for 4.5.1, October 2026) says "nothing downstream filters repeats" when MQTT delivers a message twice. The second is newer and more specific, so repeats probably do get through *(inferred)*.

Sources: [agent configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/), [connect a data source](https://docs.rhize.com/latest/how-to/publish-subscribe/connect-datasource/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/), [4.3.0](https://docs.rhize.com/releases/4-3-0/)

### Kafka / Redpanda

- Redpanda is what the install guide uses, "to buffer requests to Restate and connect to Agent".
- NATS used to be required by the agent and became optional for it in 4.2.0. The same release moved workflow tasks that use data sources from NATS to Restate. NATS is still the default destination for RhizeDB's change events.
- **Plain Apache Kafka: sources differ.** The [deployment wizard](https://github.com/libremfg/rhize-deployment-wizard/blob/main/src/data/deployment-config.ts) (March 2026) marks it unsupported as the platform's own broker and Redpanda as preferred. The [ISA-95 configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/) (October 2026) has general Kafka settings, with `redpanda` as the example. Kafka probably works, but Redpanda is what Rhize supports *(inferred)*.

Sources: [install services](https://docs.rhize.com/latest/deploy/install/services/), [4.2.0](https://docs.rhize.com/releases/4-2-0/), [BaaS configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/baas-configuration/)

### Restate

- Runs as its own server, with three copies recommended for high availability.
- The ISA-95 service, workflow service, TypeScript host and agents register with it, and it calls them. Agents on Kafka or Azure sources don't register, as they accept no commands.
- Rhize uses it for durable execution (each step is journaled, so work resumes from the last completed step), state, concurrency control, and decoupling: services talk through Restate, not directly to each other.
- Customers can write their own Restate handlers to add services.

Sources: [about Rhize services](https://docs.rhize.com/latest/deploy/about-rhize-services/), [install services](https://docs.rhize.com/latest/deploy/install/services/), [agent configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)

### ISA-95 service

- Holds the logic and schema for the ISA-95 model: versioning, property inheritance, event processing and the history of equipment properties.
- Gets value changes through Restate by default. It can also read them straight from Kafka, where the default topic is `ValueChange`.
- **Doesn't use a virtual object for machine readings by default.** [4.2.0](https://docs.rhize.com/releases/4-2-0/) (January 2026) moved "processing of agent data to restate service rather than virtual objects by default". A virtual object handles one call at a time per key, so the likely reason is speed *(inferred)*. This is about readings coming in. It says nothing about how jobs are given to machines.
- **Converts values with an expression.** A binding links an equipment property to a data source topic, with an optional expression, seen in Rhize's [import tool](https://github.com/libremfg/rhize-data-collection-import/blob/main/commands/equipment.go) (October 2025). The expression is probably JSONata, as the service needs a JSONata host *(inferred)*.
- **Number of copies: sources differ.** The [sizing guide](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/) (in the docs from 4.2.0 to 4.6.1) says one, as it doesn't support high availability. The [deployment wizard](https://github.com/libremfg/rhize-deployment-wizard/blob/main/src/data/deployment-config.ts) (March 2026) says 1–2. One is more likely: the guide gives a reason, and still said so in December 2026 *(inferred)*.

Sources: [about Rhize services](https://docs.rhize.com/latest/deploy/about-rhize-services/), [ISA-95 configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)

### Workflow service

- Runs workflows drawn in BPMN, a standard flowchart notation, in the Admin UI.
- A workflow can start four ways:
  - **API:** a GraphQL call, either waiting for the result or not (`createAndRunBpmnSync` or `createAndRunBpmn`).
  - **Message:** something is published to a topic on an MQTT or AMQP broker set up for the service. A message can also resume a waiting workflow. Many pages just say "the Rhize broker", without naming a product.
  - **Rule:** a bound equipment property changes and the rule's expression is true. The docs call this the typical choice for work that starts from level 1 and 2 systems.
  - **Timer:** once or on a schedule. A running workflow can also [pause for a set time](https://docs.rhize.com/latest/how-to/bpmn/bpmn-elements/).
- Steps can query and change the graph, call REST APIs, read and write data sources, write to Kafka, query PostgreSQL or BigQuery, and reshape JSON with JSONata.
- JSONata runs inside the workflow service by default, or in a separate TypeScript host service. The ISA-95 configuration marks that host's address as required, so it probably can't be left out *(inferred)*.
- A new engine, built on Restate 1.7, came in 4.5.1 with a "2-3x improvement under concurrent load". It was opt-in until 4.6.1 removed the old one.

Sources: [trigger workflows](https://docs.rhize.com/latest/how-to/bpmn/trigger-workflows/), [BPMN elements](https://docs.rhize.com/latest/how-to/bpmn/bpmn-elements/), [workflow configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/workflow-configuration/), [ISA-95 configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/), [4.5.1](https://docs.rhize.com/releases/4-5-1/), [4.6.1](https://docs.rhize.com/releases/4-6-1/)

### RhizeDB (also called BaaS or libreBaas)

- An ACID graph database with a GraphQL API and ISA-95 as its schema. It's built on Dgraph, whose settings it exposes. It's probably a fork *(inferred: its release notes change Dgraph's internals)*.
- Besides plant data, it stores the configuration that tells services how to respond to events.
- Recent additions: queries at a timestamp (4.4.0), read-only replicas (4.5.1), and mutations that read, compute and write in one all-or-nothing request, such as issuing the next lot number (4.6.0).
- We found no recursive query documented. Genealogy is [written out as nested GraphQL](https://docs.rhize.com/use-cases/genealogy/), one block for each level, and the only [query directives listed](https://docs.rhize.com/latest/how-to/gql/filter/) are `@cascade` and `@include`. It may support more than it documents (checked 2026-12-27).
- It can stream changes (change data capture, or CDC) to Kafka, Solace, NATS, HTTP or a file. Events carry only the new value, and leave out password fields, bulk loads and schema changes. After a crash or leader change, events can be repeated but not lost.

Sources: [about Rhize services](https://docs.rhize.com/latest/deploy/about-rhize-services/), [track changes](https://docs.rhize.com/latest/how-to/publish-subscribe/track-changes/), [BaaS configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/baas-configuration/), [4.4.0](https://docs.rhize.com/releases/4-4-0/), [4.5.1](https://docs.rhize.com/releases/4-5-1/), [4.6.0](https://docs.rhize.com/releases/4-6-0/)

### Event rules on the database

Rhize's [service diagram](https://docs.rhize.com/images/arch/rhize-service-architecture.png) and [platform page](https://rhize.com/platform/) draw "Event Rules" twice: on the ISA-95 service, and on the graph database and its GraphQL API. The first set is the [equipment class rules](#one-event-end-to-end). **The docs don't explain the second set** (checked 27 December 2026: the docs index and its pages, release notes, website, blog and public repos). None describes how to write one, what triggers it or what it can do.

**What is stated:**

- **The database service has event definitions.** [4.4.0](https://docs.rhize.com/releases/4-4-0/) added `EventDefinitions` to its admin API, with no further detail. They're Rhize's own: the name isn't in [Dgraph's source](https://github.com/dgraph-io/dgraph).
- **It can read its own changes back.** The same release added a "full CDC sink-and-source pipeline" for Solace, and an audit trail that takes change events from a Solace queue.
- **CDC doesn't filter.** It [publishes every mutation](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/baas-configuration/) to one destination, and we found no setting to choose which.
- **The website's description is broad.** "Event rules turn changes in the data into events." Its only example, an oven going above 240 °C, could be an ordinary equipment class rule.

**What it's probably for** *(inferred)*: reacting to any change in the graph, such as a new job order or a lot put on hold, not only to a machine reading. The database publishes each change to the broker, reads it back from a queue, checks it against the event definitions and publishes a named event that a workflow can start from. The queue would let changes wait if the service is down.

**Other explanations for the arrow from the queue:**

- **Writes sent through a queue:** possible, and it fits the label "Commands", but we found no mention of the database taking writes this way. The [`onEvent` subscription](https://docs.rhize.com/releases/4-6-0/) (4.6.0) also reads from a broker, but passes events to API clients. The diagram draws a separate line for subscriptions.
- **Filtering what CDC publishes:** unlikely, as the arrow goes into the rules, and CDC leaves the database on its own line.

**Other ways to react to a database change now:**

- **A workflow on the CDC topic.** Workflows can [start from an MQTT or AMQP message](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/workflow-configuration/), and CDC can publish to Solace, so this should work *(inferred)*. The workflow would have to ignore most messages, and CDC [doesn't include the old value](https://docs.rhize.com/latest/how-to/publish-subscribe/track-changes/).
- **`@lambdaOnMutate`.** This [schema directive](https://github.com/libremfg/rhize-docs/blob/main/content/latest/how-to/gql/directives.md) calls a JavaScript function when a type is added, updated or deleted. The page is an unpublished draft in Rhize's docs repo, so it may not be supported *(inferred)*. The directive comes from Dgraph, where [delivery isn't guaranteed](https://github.com/dgraph-io/dgraph/blob/main/graphql/resolve/webhook.go).

**Example (ours, not Rhize's):** a quality worker puts a flour lot on hold in an app. No machine reading changed, so no equipment class rule runs. A rule on the lot's status could start a workflow that holds the waiting mix jobs, whichever app, person or ERP made the change. Without it, every app that can change a lot would have to start that workflow itself.

### QuestDB

- The default time-series database, holding equipment property history. The install guide says another historian can take its place, but QuestDB is the only one the ISA-95 service has documented settings for.
- The ISA-95 service reads and writes it. A `historyQuery` field on `Equipment` runs SQL against it from GraphQL (4.4.0).
- Keeping it separate stops high-frequency readings from swamping the graph *(inferred)*.

Sources: [install services](https://docs.rhize.com/latest/deploy/install/services/), [ISA-95 configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/), [4.4.0](https://docs.rhize.com/releases/4-4-0/)

### External historians

A historian is the system many plants already use to store years of readings, such as AVEVA PI ([industry.md](industry.md)). Rhize says data can come in from one, but we found no description of how (checked 27 December 2026: the pages in the docs index and the website's sitemap, searched for "historian").

- **In from a historian:** the [home page](https://rhize.com/) says Rhize "takes in your data from ERP, MES and historian sources", and its diagram links a historian to the platform. An analyst's [write-up](https://tech-clarity.com/manufacturing-data-hub/22349) also lists historians among the systems that can connect.
- **No connector:** none is named for PI or any other historian. The agent's [documented sources](#rhize-agent) are general ones, so a historian would have to publish through one of those, or something would have to write to the API *(inferred)*.
- **Out to a historian:** an example in the [agent configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/) has an HTTP egress handler named `historian`, so the agent can probably send readings to one *(inferred)*.
- **Beside or instead:** Rhize's [post on historians](https://rhize.com/blog/industrial-historians-and-time-series-databases-an-honest-discussion/) (September 2024) recommends an open-source time-series database, but says some customers use a historian, or both. An older [use cases page](https://docs.rhize.com/use-cases/overview/) says Rhize can replace a historian or complement it.

### Audit trail and Solace

- The audit trail is an optional record of database changes. Rhize calls it tamper-proof. It's fed by CDC, so it has the limits listed under RhizeDB. This section was checked again on 28 December 2026.
- **What a record holds:** time, user, GraphQL operation, internal ID, attribute and [new value](https://docs.rhize.com/latest/how-to/audit/). The Admin UI filters by user and time, and there's a GraphQL query for it. We found no reason for the change and no old value.
- **How the user gets in isn't explained.** The [CDC events shown in the docs](https://docs.rhize.com/latest/how-to/publish-subscribe/track-changes/) have only a commit number, and open source Dgraph's [have no user or time either](https://github.com/dgraph-io/dgraph/blob/v25.5.2/worker/cdc.go). Rhize's version of the database probably adds them *(inferred)*.
- **It isn't the historian.** Readings from equipment go to [QuestDB](#questdb), or a plant's own [historian](#external-historians). The two are compared in [industry.md](industry.md#audit-trail-or-historian).
- **Where the records are kept is unclear.** Rhize's pages disagree:
  - **An object store:** [about Rhize services](https://docs.rhize.com/latest/deploy/about-rhize-services/) and the [platform page](https://rhize.com/platform/). [4.4.0](https://docs.rhize.com/releases/4-4-0/) added a route from RhizeDB to a Solace queue and on to an append-only Apache Iceberg table, which fits. This is probably the current design *(inferred: it's the newest)*.
  - **PostgreSQL:** the [install guide](https://docs.rhize.com/latest/deploy/install/services/), with changes arriving over NATS, and the [backup guide](https://docs.rhize.com/latest/deploy/backup/audit/).
  - **QuestDB:** the [archive guide](https://docs.rhize.com/latest/deploy/maintain/audit/).
  - **InfluxDB or PostgreSQL:** the [audit configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/audit-configuration/).
- Solace is an enterprise message broker. The install guide lists it as an optional event broker to use alongside the agent, and says any other could replace it. It's also one of the CDC destinations, which open source Dgraph [doesn't have](https://github.com/dgraph-io/dgraph/blob/v25.5.2/worker/sink_handler.go): that sends only to Kafka or a file.
- **So is the audit trail built from Solace messages?** In the 4.4.0 design, yes: from the database's change events, in a Solace queue. We found nothing saying that other messages on Solace, such as readings from machines, go into it.
- Support for Solace is unclear too: Rhize's [deployment wizard](https://github.com/libremfg/rhize-deployment-wizard/blob/main/src/data/deployment-config.ts) (March 2026) marks it as unsupported, and the sizing guide doesn't list it.

Sources: [audit](https://docs.rhize.com/latest/how-to/audit/), [install services](https://docs.rhize.com/latest/deploy/install/services/), [track changes](https://docs.rhize.com/latest/how-to/publish-subscribe/track-changes/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)

### Everything else

- **Admin UI:** where people model equipment and materials, draw workflows and manage access.
- **Portal:** a way in to Rhize sites and apps (4.5.1). Its Composer shows enterprises and their sites, and a canvas for how material flows through a site (4.6.0).
- **KPI service and work calendars (both optional):** [KPIs to the ISO 22400 standard](https://docs.rhize.com/latest/how-to/kpi-service/about-kpi-service/), in a separate chart you ask Rhize for, and [shifts and their overrides](https://docs.rhize.com/latest/how-to/work-calendars/about-calendars-and-overrides/).
  - It works from [three QuestDB tables](https://docs.rhize.com/latest/how-to/kpi-service/configure-kpi-service/), not the graph (checked 28 December 2026): `EquipmentState` (each change of a machine's state), `QuantityLog` (good, scrap and rework amounts) and `JobOrderState` (which job a machine is on, and its planned cycle time). Filling them is up to the customer: the page says what to record, not how.
  - You ask for a KPI, such as availability or OEE, for some equipment and a time range [through GraphQL](https://docs.rhize.com/latest/how-to/kpi-service/about-kpi-service/).
- **Sign-in:** Keycloak, or another OpenID Connect provider since [4.4.0](https://docs.rhize.com/releases/4-4-0/) ([4.5.1](https://docs.rhize.com/releases/4-5-1/) for the ISA-95 service). Services sign in with their own accounts. Access can be limited [row by row](https://docs.rhize.com/latest/deploy/install/row-level-access-control/).
- **Monitoring:** [Prometheus metrics](https://docs.rhize.com/latest/deploy/deploy-reference/observability-metrics/) from several services, with Grafana, Tempo and Loki ([cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)). Each workflow run gets its own trace, which can be followed step by step [in Tempo](https://docs.rhize.com/latest/how-to/bpmn/debug-workflows/).
  - **The website says more.** The [platform page](https://rhize.com/platform/#ops)'s "When something breaks" card (checked 28 December 2026) says logs, metrics and traces all go through OpenTelemetry, the open standard for this, so you can send them to your own tools and alert from there. It also says a failed workflow step keeps its context and can be retried once the cause is fixed. We found nothing on retrying by hand on the [debugging page](https://docs.rhize.com/latest/how-to/bpmn/debug-workflows/).
  - **What the docs show for OpenTelemetry is mainly traces:** the [agent](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/), [ISA-95 service](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/) and [workflow service](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/workflow-configuration/) each have an address to send them to. Metrics are [Prometheus endpoints](https://docs.rhize.com/latest/deploy/deploy-reference/observability-metrics/), and the agent writes logs to the pod's output. The [install guide](https://docs.rhize.com/latest/deploy/install/services/) adds Grafana Alloy, a collector that could probably pass all three on in OpenTelemetry form *(inferred)*.
  - **The [audit service](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/audit-configuration/) has one OpenTelemetry setting,** the address to send to (checked 28 December 2026). It's for the service's own telemetry, and separate from the [audit trail](#audit-trail-and-solace) it keeps. None of these pages mention sampling.
  - **Finding a failed step:** each step of a workflow has spans, and a failed one ends as `ABORTED` with the error in its events. A debug switch, for one run or for all, also records the workflow's variables ([debugging page](https://docs.rhize.com/latest/how-to/bpmn/debug-workflows/)).
  - **Retries are automatic.** If a workflow pod crashes or an API times out, [Restate tries again](https://docs.rhize.com/latest/deploy/maintain/bpmn-nodes/), waiting longer each time. That page doesn't mention retrying by hand either.
  - **The [dashboard templates](https://github.com/libremfg/rhize-templates/tree/main/dashboards)** cover workflow runs and times, Kubernetes, NATS and storage, all from Prometheus metrics.

## Where it runs

- On Kubernetes, installed with Helm charts, on the customer's own network or their preferred cloud. For high availability, at least three nodes.
- Details that suit locked-down company networks: OpenShift support and custom certificates (4.2.0), and proxy settings for reaching the sign-in provider (4.6.0).
- How many installations a company with several sites runs is unclear: see [Not known](#not-known).
- **High availability:** the [platform page](https://rhize.com/platform/#ops)'s card (checked 28 December 2026) says core services run as replicas across a three-node cluster, so the platform keeps running if one node fails. It also says a workflow step that fails partway is kept and can be retried.
  - The [ISA-95 service](#isa-95-service) is probably an exception, as the sizing guide says to run one copy. Readings would then wait while it restarts *(inferred)*.
  - [Agents](#rhize-agent) run outside the cluster, so its spare nodes don't cover them *(inferred)*.
  - A retried step that writes to a machine could write twice, if it failed before [Restate](#restate) recorded it as done *(inferred)*.

Sources: [How Rhize works](https://docs.rhize.com/about-rhize/how-rhize-works/), [install overview](https://docs.rhize.com/latest/deploy/install/overview/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/), [4.2.0](https://docs.rhize.com/releases/4-2-0/), [4.6.0](https://docs.rhize.com/releases/4-6-0/)

## Speed and scale

From the "Latency and scale" card on the [platform page](https://rhize.com/platform/#ops) (checked 28 December 2026):

- **Separate paths** for streaming machine readings, durable business transactions such as ERP orders, and quick request-and-reply calls from operator screens, so that a bulk load doesn't hold up a screen. The card doesn't name the services on each. They're probably Redpanda and Restate for readings, workflows for business work, and the GraphQL API for screens. All of them end up using RhizeDB, so the separation is likely only partial *(inferred)*.
- **Customer figures:** telemetry feeds of about 37,000 messages a second, and one customer capturing 12,000 tags sampled every 35 milliseconds. The second works out at about 343,000 samples a second. If both describe one feed, most samples aren't sent as separate messages *(inferred)*. The card gives no hardware, or how much of the data is checked against rules or saved.
- **Scaling** is by adding replicas. The [ISA-95 service](#isa-95-service), which processes the readings, is probably an exception, as the sizing guide says to run one copy *(inferred)*.

## Governance

Rhize's new website (checked 23 December 2026) leads with governance: speed for the people and AI agents building apps, with [control for the people who own the platform](https://rhize.com/). The main pages never define the word, and one blog post defines only data governance, loosely, as the [management and visibility of a data system](https://rhize.com/blog/the-key-to-systems-integration-after-ma-in-manufacturing). Its use of the word falls into three parts *(our grouping)*:

| Part | Question it answers | What Rhize points to |
| --- | --- | --- |
| **Data** | Does everyone mean the same thing by "job order"? | One ISA-95 schema shared by [every app](https://rhize.com/blog/the-application-platform-for-organizations-individuals-and-agents) |
| **Platform** | Will IT approve this app for production? | Security, backups, monitoring and access control [built in](https://rhize.com/) |
| **AI agents** | What can this agent read and change? | Its own identity, limited permissions, human approval, [audit](https://rhize.com/blog/the-application-platform-for-organizations-individuals-and-agents) |

Earlier posts mostly mean the first part, such as [ISA-95 as a way to enforce data governance](https://rhize.com/blog/manufacturing-context-is-deep). The other two get their emphasis from people building apps with AI: Rhize's worry is duplicate apps, silos and [unsafe changes](https://rhize.com/blog/the-application-platform-for-organizations-individuals-and-agents).

The [solutions page](https://rhize.com/solutions) shows the idea as a "governance gate". An agent that makes its own tables and gives itself full access is rejected. One that uses the ISA-95 schema, has a role that can only write job orders, commits to Git and passes review is deployed.

### Claims compared with the docs

"Docs" here means the current docs and the release notes up to 4.6.1.

| Claim | What the docs show |
| --- | --- |
| **Access control by type of data** ([platform](https://rhize.com/platform)) | Documented. Rules join a role, actions (query, mutation, delete), resources and a [hierarchy scope](https://docs.rhize.com/latest/deploy/install/row-level-access-control/), such as one contract manufacturer |
| **Each agent and app has its own identity** ([blog](https://rhize.com/blog/the-application-platform-for-organizations-individuals-and-agents)) | Partly. Rhize's own services use [service accounts](https://docs.rhize.com/releases/4-4-0/). Nothing specific to AI agents |
| **Policies can require human approval** ([blog](https://rhize.com/blog/the-application-platform-for-organizations-individuals-and-agents)) | No description found. The database has types for [signatures and signature reasons](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/baas-configuration/), but the docs don't say how they're used |
| **The audit log records every query, write and approval** ([blog](https://rhize.com/blog/the-application-platform-for-organizations-individuals-and-agents)) | The documented records only cover changes: [who, when, what and the new value](https://docs.rhize.com/latest/how-to/audit/). The [platform page](https://rhize.com/platform) also says data changes. See [audit trail](#audit-trail-and-solace) |
| **Apps, models and workflows live in Git** ([platform](https://rhize.com/platform)) | Unclear. The docs show models and workflows being made [in the Admin UI](https://docs.rhize.com/latest/how-to/publish-subscribe/create-equipment-class-rule/) |
| **Backups are built in** ([home](https://rhize.com/)). The [platform page](https://rhize.com/platform/#ops)'s Backup and restore card adds scheduled full and incremental backups to S3-compatible storage or volumes, with your own schedule, retention and recovery targets | Partly (checked 28 December 2026). **The graph database can be backed up on a schedule:** its [Helm chart](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/baas-configuration/) can create Kubernetes CronJobs for full and incremental backups (Dgraph's enterprise backups), to a file path or S3. We saw no retention setting there. The [backup guides](https://docs.rhize.com/latest/deploy/backup/) for the graph database, Keycloak, the audit database and Grafana mostly describe backups run by hand. We found none for Redpanda or Restate. An app's data in the graph database would be covered by that database's backup *(inferred)* |
| **Monitoring is built in** ([home](https://rhize.com/)) | Partly (checked 27 December 2026). Services [provide metrics](https://docs.rhize.com/latest/deploy/deploy-reference/observability-metrics/), some only after configuration, and there are Grafana dashboard templates to add. We found no alert rules, and nothing on monitoring the apps you build |

### How access is limited

The docs describe one permission system, and nothing separate for AI agents. An agent would most likely be one more client of it *(inferred)*:

1. The agent gets a client and roles in Keycloak or another sign-in provider, and [requests a token](https://docs.rhize.com/latest/deploy/get-keycloak-token/) with its own credentials.
2. It sends that token with each GraphQL request.
3. RhizeDB checks the token's roles against the [scope map](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/baas-configuration/), a JSON document in the database's Helm settings. Each rule gives roles some actions (query, mutation, delete, subscription) on some GraphQL types, within some jurisdictions.

- **The default is one rule:** admin can do everything. Anything narrower has to be written.
- **The finest limit documented is a type,** such as `JobOrder`, plus a jurisdiction. We found no limits on single fields or values, such as "may reschedule a job but not change its quantity".
- **Workflows may be a way around it** *(inferred)*. The [4.4.0 upgrade steps](https://docs.rhize.com/releases/4-4-0/) put the workflow service's account in the admin group, so an agent allowed to start a workflow could cause changes its own role can't make.
- **MCP,** the common way to give an AI agent tools, appears only as a [demo with Apollo's MCP server](https://rhize.com/blog/is-your-data-ready-for-ai-why-rhize-is-the-key), not in the docs.

**Version states** are a governance feature the website barely mentions. Equipment, materials, workflows and other definitions have versions, each [draft, for review, approved, active or deprecated](https://docs.rhize.com/latest/how-to/gql/gql-types/). Approved and deprecated versions are meant to be locked: several releases [fix places](https://docs.rhize.com/releases/4-3-0/) where they could still be edited. Records of work point to the [version used](https://docs.rhize.com/latest/how-to/model/master-definitions/), not just the object, and a workflow started without naming a version runs the [active one](https://docs.rhize.com/latest/how-to/bpmn/trigger-workflows/). We found nothing on who may approve a version.

What the wider industry means by governance is in [industry.md](industry.md#governance).

## How it relates to an MES

An MES (manufacturing execution system) runs the factory's day: what to make next, how, and a record of what was made. Rhize overlaps with that but says it isn't one:

> "We don't provide an MES. We provide the data foundation that lets you build MES-like applications the way you need them."
>
> Geoff Nunan, Rhize's CTO, in [IT/OT Insider](https://itotinsider.substack.com/p/industrial-dataops-7-with-rhize-geoff)

Rhize isn't consistent about this: its [docs index](https://docs.rhize.com/llms.txt) calls the product a "database and MES platform".

It can sit in three places. Rhize describes all three, but which customers use which is *(inferred)*:

| Pattern | What happens | Likely customer |
| --- | --- | --- |
| **Beside an MES** | The MES runs the floor. Rhize joins its data with the ERP's and the machines'. | Has an established vendor MES |
| **Replacing an MES gradually** | Functions move to Rhize one at a time until the old system can be switched off. | Has an ageing or home-grown MES |
| **As the MES backend** | The customer builds its own screens on Rhize's API. | Has no MES, or a new site |

- **The docs** say the data hub can serve as a "knowledge graph, MES backend, and integrator of legacy systems" ([Manufacturing Data Hub](https://docs.rhize.com/about-rhize/manufacturing-data-hub/)).
- **Beside an MES,** Rhize [describes a scenario](https://rhize.substack.com/p/event-driven-integration-with-a-data) where a rule starts a workflow that updates a recipe in the MES, using data from SAP and the lab system. It doesn't name a customer.
- **On replacing old systems,** Rhize advises against doing it all at once. Run both, then replace the old one "in morsels instead of gulps" ([Coexist and Replace](https://rhize.com/blog/manufacturing-data-hub-as-a-legacy-integrator/)).
- **BlueScope Steel** split up a combined ERP and MES from the 1980s. Dynamics 365 took over as the ERP, and Rhize was chosen for building the MES applications and connecting Dynamics to the factories ([solutions page](https://rhize.com/solutions/)). Rhize's part was rolled out to multiple sites ([case study](https://rhize.com/case-studies/bluescope/)). The Dynamics project is wider than that one system and has run since 2016 ([iTnews](https://www.itnews.com.au/news/bluescope-continues-its-erp-modernisation-590273), [Microsoft](https://news.microsoft.com/en-au/features/bluescope-australia-consolidates-13-legacy-systems-into-a-customer-centric-erp-environment/)).
- **Common uses** are production orders and tracking, material genealogy, OEE, ERP and machine integration, and electronic batch records ([solutions page](https://rhize.com/solutions/)).
- **No operator screens:** Rhize is "headless", so customers build their own, in code or with low-code tools like Appsmith.

## Hard problems in this design

Problems this kind of system has to solve, with signs of some of them in Rhize's release notes. The links between the two are *(inferred)*.

- **Keeping the database and events in step.** Writing to a database and publishing an event separately can leave one without the other. Taking events from the database's own log avoids that, but events can repeat, so whatever reads them must cope with duplicates. [4.3.0](https://docs.rhize.com/releases/4-3-0/) fixes duplicate change events after a restart, and [4.4.0](https://docs.rhize.com/releases/4-4-0/) fixes ones left stranded when the log is trimmed.
- **Many brokers.** Kafka, Redpanda, NATS, Solace, AMQP and Azure's all appear, each with its own delivery and ordering guarantees.
- **Long-running workflows.** Both the workflow definitions and the engine's own code change while runs are in progress. Since [4.6.1](https://docs.rhize.com/releases/4-6-1/), each engine release is deployed as its own version, and a run finishes on the version that started it. Otherwise, a run resumed on new code can stop matching its journal and fail ([manage old workflow versions](https://docs.rhize.com/latest/deploy/maintain/manage-workflow-versions/)). Each version has its own Kubernetes Service, so Restate sees it as a separate address. Its pods stop once no run needs them, or after a time limit (24 hours by default). Before that, every version shared one address and its code was swapped in place (same guide, checked 26 December 2026). [4.6.0](https://docs.rhize.com/releases/4-6-0/) stops replaced versions of timer workflows from still firing, and fixes timers that drifted.
- **Large lists in the graph.** One machine linked to millions of records makes a very long list. 4.6.0 protects large indexed lists better against loss in a crash.
- **Changing a shared schema.** Every app depends on the ISA-95 model. 4.5.1 changed some relationships from one-to-one to one-to-many and needed a data migration.
- **Crossing network levels safely.** Plant networks shouldn't be open to business ones, which is why access rules, service accounts and the audit trail matter.

## Not known

- **How a matched rule starts a workflow:** almost certainly through Restate, but no page says so outright. See [above](#how-a-matched-rule-starts-a-workflow).
- **Where audit records are kept.** See [Audit trail and Solace](#audit-trail-and-solace).
- **Which product is the "broker" in Rhize's service diagrams.** Solace would fit best *(inferred)*: it has queues and topics, and [4.4.0](https://docs.rhize.com/releases/4-4-0/) sends CDC to it and reads the audit trail from a Solace queue. But the docs also describe MQTT, AMQP, Kafka and NATS brokers.
- **What the event rules on the database do.** The diagrams show them, but no page describes them. See [above](#event-rules-on-the-database).
- **How many installations a company with several sites runs:**
  - **One per site:** licences are sold per site, with an enterprise option ([FAQ](https://docs.rhize.com/latest/faq/)), and Rhize can deploy to multiple instances from a common configuration ([How Rhize works](https://docs.rhize.com/about-rhize/how-rhize-works/)).
  - **One shared by all sites:** a script can search all production sites ([How Rhize works](https://docs.rhize.com/about-rhize/how-rhize-works/)), and data from several plants can sit in one graph ([What is Rhize?](https://docs.rhize.com/about-rhize/introduction/)).
  - **A mix:** the [FAQ](https://docs.rhize.com/latest/faq/) mentions a hybrid model for multi-site deployments.
- **How AI agents are controlled in practice.** The website and blog promise limits and human approval, but the docs don't describe either. See [Governance](#governance).
- **How a full job is sent to a machine or its control system.** Workflows "release work to the line" ([platform page](https://rhize.com/platform/)). They can write values to a data source ([BPMN elements](https://docs.rhize.com/latest/how-to/bpmn/bpmn-elements/)) or call a method on it ([4.2.0](https://docs.rhize.com/releases/4-2-0/)), which the agent carries out. We haven't found a documented example of a full job dispatch, or of what stops two jobs going to one machine. The closest is Rhize's [PackML simulator](https://github.com/libremfg/PackML-MQTT-Simulator), which takes product and parameter values and a start command as separate MQTT topics ([PackML](industry.md#packml)).
- **How an ERP order becomes batches and jobs.** Orders arrive through the API, but the pages we read (the trigger and [use case](https://docs.rhize.com/use-cases/overview/) pages, checked 23 December 2026) don't say what splits them, or whether stock is checked first. A workflow probably does the splitting *(inferred)*: the [naming conventions](https://docs.rhize.com/latest/how-to/bpmn/naming-conventions/) use `START_MSG_InboundOrders` and `J_TRANSFORM_PO_to_JO` as examples. Checking stock there is our choice.
- **How a job that never finishes is noticed.** We found nothing on this in the docs index or the pages on triggers, BPMN elements, debugging, KPIs, metrics and the agent (checked 27 December 2026). A customer would probably build it as a timer workflow that looks for late jobs and reads the machine's state with a [Read Datasource](https://docs.rhize.com/latest/how-to/bpmn/bpmn-elements/) step *(inferred)*. That wouldn't work for MQTT, Kafka or Azure sources, which [can't be read on request](#rhize-agent). The nearest thing is in the [agent](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/): if a tag reports a bad status for too long (60 seconds by default), it renews its subscription.

## Other sources

- [Release notes](https://docs.rhize.com/releases/)
- [Tech-Clarity on the Manufacturing Data Hub](https://tech-clarity.com/manufacturing-data-hub/22349): an analyst's view. This page and the Microsoft one above block automated checks, so they weren't rechecked.
