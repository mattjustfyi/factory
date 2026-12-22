# Rhize research

How Rhize works, from public sources, so this project stays close to it. How factories work in general is in [industry.md](industry.md).

Checked 22 December 2026 against the docs for Rhize 4.6.1.

**How to read this:** anything unmarked is stated in Rhize's docs or release notes. *(inferred)* means it's our best guess. Numbers like (4.4.0) are the release whose notes mention it.

## In short

- An agent near the machines publishes raw value changes to Kafka/Redpanda.
- The ISA-95 service matches each value to a property of a piece of equipment in the graph.
- Rules on the equipment class decide whether a change starts a BPMN workflow.
- Workflows run durably on Restate and read and write the graph, RhizeDB.
- QuestDB keeps the history of equipment readings.
- People, apps and the ERP reach the data through one GraphQL API.

## Architecture

Solid lines are documented. The dashed line is inferred: services talk through Restate, so a matched rule probably starts its workflow that way. The Purdue levels (the usual way factories layer their networks, from machines at 0 to business systems at 4) are also inferred: the docs don't say which level Rhize runs at.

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
    WF -->|reads and writes| API
    API --- DB
    DB -->|"change events (CDC)"| AUD
    ERP -->|orders| API
    Apps --> API
    UI --> API
    BI --> API
    BUS -->|events| ERP
```

## One event, end to end

This is the example in [How Rhize works](https://docs.rhize.com/about-rhize/how-rhize-works/):

1. A piece of equipment publishes its status over MQTT.
2. A Rhize Agent sees the change and publishes it to the Kafka topic `TestResult`.
3. A BPMN process subscribes to that equipment's subtopic. When the status changes to `fail`, it publishes a maintenance order to the broker.
4. The ERP subscribes to the `maintenance` topic and prepares a document for the maintenance crew.

That example starts the workflow from a message. The other common route is a rule, from the [rule tutorial](https://docs.rhize.com/latest/how-to/publish-subscribe/create-equipment-class-rule/):

1. A data source has a topic, such as `Oven/OrderNumber`.
2. An equipment class has a property marked `BOUND`, and each piece of equipment ties that property to a topic.
3. A rule on the class names the property that triggers it, an expression, and the workflow to run. Expressions often compare the new value with the last one: `OrderNumber.current.value != OrderNumber.previous.value`.
4. If the expression is true, the workflow starts, and values can be passed to it.

## Components

### Rhize Agent

- Collects data from the plant and publishes it to the message broker. It typically runs at the edge, outside the cluster.
- Reads OPC UA, MQTT, Kafka, Azure Service Bus and Azure Event Hubs.
- Each agent serves one data source. It reads what to subscribe to from that data source's record in RhizeDB, found by `datasource.id`.
- Publishes every value change it sees to each configured "egress" handler: Kafka, HTTP or NATS. For Kafka, regex patterns can send different tags to different topics.
- Also takes commands: read a tag, write a value or call a method on a device. Callers reach it through Restate. MQTT sources only accept writes, and Kafka and Azure sources accept no commands.

Sources: [agent configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/agent-configuration/), [connect a data source](https://docs.rhize.com/latest/how-to/publish-subscribe/connect-datasource/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)

### Kafka / Redpanda

- Redpanda is what the install guide uses, "to buffer requests to Restate and connect to Agent".
- NATS used to be required and became optional in 4.2.0.

Sources: [install services](https://docs.rhize.com/latest/deploy/install/services/), [4.2.0](https://docs.rhize.com/releases/4-2-0/)

### Restate

- Runs as its own server, with three copies recommended for high availability.
- The ISA-95 service, workflow service, TypeScript host and agents register with it, and it calls them.
- Rhize uses it for durable execution (each step is journaled, so work resumes from the last completed step), state, concurrency control, and decoupling: services talk through Restate, not directly to each other.
- Customers can write their own Restate handlers to add services.

Sources: [about Rhize services](https://docs.rhize.com/latest/deploy/about-rhize-services/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)

### ISA-95 service

- Holds the logic and schema for the ISA-95 model: versioning, property inheritance, event processing and the history of equipment properties.
- Gets value changes through Restate by default. It can also read them straight from Kafka, where the default topic is `ValueChange`.
- Runs as a single copy: the sizing guide says it doesn't support high availability.

Sources: [about Rhize services](https://docs.rhize.com/latest/deploy/about-rhize-services/), [ISA-95 configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)

### Workflow service

- Runs workflows drawn in BPMN, a standard flowchart notation, in the Admin UI.
- A workflow can start four ways:
  - **API:** a GraphQL call, either waiting for the result or not.
  - **Message:** something is published to a topic on the Rhize broker.
  - **Rule:** a bound equipment property changes and the rule's expression is true. The docs call this the typical choice for work that starts from level 1 and 2 systems.
  - **Timer:** once or on a schedule.
- Steps can query and change the graph, call REST APIs, read and write data sources, write to Kafka, query PostgreSQL or BigQuery, and reshape JSON with JSONata.
- JSONata runs inside the workflow service or in a separate TypeScript host service.
- The engine was reworked on Restate 1.7 in 4.5.1, for a "2-3x improvement under concurrent load".

Sources: [trigger workflows](https://docs.rhize.com/latest/how-to/bpmn/trigger-workflows/), [BPMN elements](https://docs.rhize.com/latest/how-to/bpmn/bpmn-elements/), [workflow configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/workflow-configuration/), [4.2.0](https://docs.rhize.com/releases/4-2-0/), [4.5.1](https://docs.rhize.com/releases/4-5-1/)

### RhizeDB (also called BaaS or libreBaas)

- An ACID graph database with a GraphQL API and ISA-95 as its schema. It's a fork of Dgraph *(inferred from the Dgraph commands and packages in the docs and release notes)*.
- Besides plant data, it stores the configuration that tells services how to respond to events.
- Recent additions: queries at a timestamp (4.4.0), read-only replicas (4.5.1), and mutations that read, compute and write in one all-or-nothing request, such as issuing the next lot number (4.6.0).
- It can stream every change (change data capture, or CDC) to Kafka, Solace, NATS, HTTP or a file. After a crash or leader change, events can be repeated but not lost.

Sources: [about Rhize services](https://docs.rhize.com/latest/deploy/about-rhize-services/), [track changes](https://docs.rhize.com/latest/how-to/publish-subscribe/track-changes/), [BaaS configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/baas-configuration/), [4.4.0](https://docs.rhize.com/releases/4-4-0/), [4.5.1](https://docs.rhize.com/releases/4-5-1/), [4.6.0](https://docs.rhize.com/releases/4-6-0/)

### QuestDB

- The default time-series database, holding equipment property history. Another historian can take its place.
- The ISA-95 service reads and writes it. A `historyQuery` field on `Equipment` runs SQL against it from GraphQL (4.4.0).
- Keeping it separate stops high-frequency readings from swamping the graph *(inferred)*.

Sources: [install services](https://docs.rhize.com/latest/deploy/install/services/), [ISA-95 configuration](https://docs.rhize.com/latest/deploy/deploy-reference/service-config/isa-95-configuration/), [4.4.0](https://docs.rhize.com/releases/4-4-0/)

### Audit trail and Solace

- The audit trail is an optional, tamper-proof record of every change: who, when, what and the new value.
- Since 4.4.0, changes can go from RhizeDB to a Solace queue and on to an append-only Apache Iceberg table.
- Solace is an enterprise message broker. The docs only show it in this CDC role, and it isn't in the install steps or sizing guide. It may also link sites together *(inferred: that's a common reason to buy it)*.

Sources: [audit](https://docs.rhize.com/latest/how-to/audit/), [4.4.0](https://docs.rhize.com/releases/4-4-0/)

### Everything else

- **Admin UI:** where people model equipment and materials, draw workflows and manage access.
- **Portal:** a way in to Rhize sites and apps (4.5.1). Its Composer shows enterprises and their sites, and a canvas for how material flows through a site (4.6.0).
- **KPI service and work calendars:** [KPIs to the ISO 22400 standard](https://docs.rhize.com/latest/how-to/kpi-service/about-kpi-service/), and [shifts and their overrides](https://docs.rhize.com/latest/how-to/work-calendars/about-calendars-and-overrides/).
- **Sign-in:** Keycloak, or another OpenID Connect provider since 4.4.0. Services sign in with their own accounts. Access can be limited [row by row](https://docs.rhize.com/latest/deploy/install/row-level-access-control/).
- **Monitoring:** [Prometheus metrics](https://docs.rhize.com/latest/deploy/deploy-reference/observability-metrics/) from the services, with Grafana, Loki and Tempo.

## Where it runs

- On Kubernetes, installed with Helm charts, on the customer's own network or their preferred cloud. For high availability, at least three nodes.
- Details that suit locked-down company networks: OpenShift support and custom certificates (4.2.0), and proxy settings (4.6.0).
- Probably one installation per site, with the Portal across them *(inferred from Composer's enterprise and site views)*.

Sources: [How Rhize works](https://docs.rhize.com/about-rhize/how-rhize-works/), [install overview](https://docs.rhize.com/latest/deploy/install/overview/), [cluster sizing](https://docs.rhize.com/latest/deploy/deploy-reference/cluster-sizing/)

## How it relates to an MES

An MES (manufacturing execution system) runs the factory's day: what to make next, how, and a record of what was made. Rhize overlaps with that but says it isn't one:

> "We don't provide an MES. We provide the data foundation that lets you build MES-like applications the way you need them."
>
> Geoff Nunan, Rhize's CTO, in [IT/OT Insider](https://itotinsider.substack.com/p/industrial-dataops-7-with-rhize-geoff)

It can sit in three places. Rhize describes all three, but which customers use which is *(inferred)*:

| Pattern | What happens | Likely customer |
| --- | --- | --- |
| **Beside an MES** | The MES runs the floor. Rhize joins its data with the ERP's and the machines'. | Has an established vendor MES |
| **Replacing an MES gradually** | Functions move to Rhize one at a time until the old system can be switched off. | Has an ageing or home-grown MES |
| **As the MES backend** | The customer builds its own screens on Rhize's API. | Has no MES, or a new site |

- **The docs** say the data hub can serve as a "knowledge graph, MES backend, and integrator of legacy systems" ([Manufacturing Data Hub](https://docs.rhize.com/about-rhize/manufacturing-data-hub/)).
- **On replacing old systems,** Rhize advises against doing it all at once. Run both, then replace the old one "in morsels instead of gulps" ([Coexist and Replace](https://rhize.com/blog/manufacturing-data-hub-as-a-legacy-integrator/)).
- **BlueScope Steel** replaced a combined ERP and MES from the 1980s with Rhize, across multiple sites ([case study](https://rhize.com/case-studies/steel-legacy-mes-replacement/)). It has also moved its ERP to Microsoft Dynamics 365 ([Microsoft](https://news.microsoft.com/en-au/features/bluescope-australia-consolidates-13-legacy-systems-into-a-customer-centric-erp-environment/)). These may be two halves of splitting up the same system *(inferred)*.
- **Common uses** are production orders and tracking, material genealogy, OEE and electronic batch records ([use cases](https://rhize.com/use-cases/)).
- **No operator screens:** Rhize is "headless", so customers build their own, in code or with low-code tools like Appsmith.

## Hard problems in this design

Problems this kind of system has to solve, with signs of each in Rhize's release notes. The links between the two are *(inferred)*.

- **Keeping the database and events in step.** Writing to a database and publishing an event separately can leave one without the other. Taking events from the database's own log avoids that, but events can repeat, so whatever reads them must cope with duplicates.
- **Many brokers.** Kafka, Redpanda, NATS, Solace, AMQP and Azure's all appear, each with its own delivery and ordering guarantees.
- **Long-running workflows.** Definitions change while runs are in progress. 4.6.0 stops replaced versions of timer workflows from still firing, and fixes timers that drifted.
- **Large lists in the graph.** One machine linked to millions of records makes a very long list. 4.6.0 protects large indexed lists better against loss in a crash.
- **Changing a shared schema.** Every app depends on the ISA-95 model. 4.5.1 changed some relationships from one-to-one to one-to-many and needed a data migration.
- **Crossing network levels safely.** Plant networks shouldn't be open to business ones, which is why access rules, service accounts and the audit trail matter.

## Not known

- Whether Solace does anything beyond CDC and audit.
- How a job is sent to a machine or its control system in practice. The agent can write values and call methods, but we haven't found a documented example of a full job dispatch.

## Other sources

- [Release notes](https://docs.rhize.com/releases/)
- [Tech-Clarity on the Manufacturing Data Hub](https://tech-clarity.com/manufacturing-data-hub/22349): an analyst's view. This page and the Microsoft one above block automated checks, so they weren't rechecked.
