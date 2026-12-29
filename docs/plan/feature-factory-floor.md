# Feature: factory floor

Dec 29, 2026 · detailed plan for the factory floor in the [working plan](working-plan.md#features)

A live view of the simulated factory itself: the machines, what each one is doing, and buttons that make things go wrong. It gets its own tab, *Factory floor* *(Claude's idea)*.

It isn't an app built on the data hub. It reads the machines directly and shows what is physically happening, so the rest of the project can be compared against it. It keeps working when Dgraph, Restate or Redpanda is down *(Claude's idea)*.

| | [Factory view](feature-factory-view.md) | Factory floor |
| --- | --- | --- |
| **Shows** | Orders and batches, as the data hub knows them | Machines, as they really are |
| **Reads from** | The graph | The machine simulators |
| **For** | People working in the factory | Demonstrating the rest of the project |

## Where the ideas came from

Matt asked for:

- A view of the machines on the factory floor itself, independent of Rhize, showing the project's internals to help demonstrate other things in it.
- Statuses read straight from the machines.
- Buttons to simulate issues.
- A look like a real factory floor, perhaps like a factory designer's layout drawing or a simple 3D rendering.

Feature ideas that came from Claude, the AI that wrote this plan, are marked *(Claude's idea)*. *How it works* and the build steps are implementation, so they aren't marked.

## Stages

- ✅ **[Stage 1](#-stage-1-see-the-floor)**: the floor, drawn and live.
- **[Stage 2](#stage-2-break-things)**: buttons that simulate problems.

## The look

Decided (Matt, 2026-12-29): isometric, chosen from the options Claude offered.

A factory floor drawn in isometric view (a 3D-looking drawing with no perspective), in SVG:

- A floor with painted lane markings, and two lines side by side. *(Claude's idea)*
- Each machine as a solid block shape, recognisably a spiral mixer or a deck oven.
- A stack light on each machine, as real factories have: green running, amber finished and waiting, red jammed, off when there's no power. *(Claude's idea)*
- Line 2 is drawn too, since its machines exist, marked as not in use. *(Claude's idea)*

Click a machine to open its panel. *(Claude's idea)*

The drawing shows the state too: the mixer's spiral turns and the oven glows while running, and bread stays in a finished oven until its next job. *(Claude's idea)*

No materials or stock are drawn (Matt, 2026-12-29): the view leaves out anything that belongs to the data hub.

SVG keeps the plain HTML, CSS and JavaScript the other tabs use, with no new library, and works on a phone.

| Other options | Why not |
| --- | --- |
| Top-down plant layout drawing | Simplest, and close to how layouts are drawn, but looks like a diagram more than a place |
| True 3D (Three.js) | Can rotate and zoom, but adds a large library, and labels, clicking and phones take more work |

## What a machine's panel shows

Only what the machine itself knows. Showing its status is Matt's idea; this list of what to show is Claude's.

- Its state and the job ID it was given. It doesn't know about orders or recipes.
- How far through the job it is.
- Jobs finished since it was switched on.
- The last messages it sent, as sent, and whether Redpanda confirmed each one.
- Which faults are on.

## How it works

- **The page asks the web app, which asks each simulator.** Nothing comes from Dgraph, Restate, Redpanda or the hub. Checks every second, as the factory view does.
- **The simulators get a second port, 8081, for this.** It serves status and faults only. Port 8080, which starts jobs, stays open to the hub alone, so the public web app still can't start a job. 8081 has no route that does, and a Go test checks that `/jobs` there answers 404.
- **The network policy** lets the web app reach 8081.
- **`GET /status` gives more:** when the job started, how long it takes, the job count, recent messages and faults. The page is public, so a message carries only what it does today: the machine, time, state and job ID.
- **Its own code:** `internal/web/factoryfloor/` and `internal/web/tabs/factory-floor/`. The existing `internal/web/floor/` is the *Send job again* button and stays as it is.
- **The list of machines and where they stand is in the page**, not read from the graph.

## ✅ Stage 1: see the floor

**Done when:** an order placed on another tab can be watched running on the floor, and the floor still updates with Dgraph stopped, on kind and on AWS.

1. ✅ A mock-up of the drawing for Matt to look at, before the rest is built.
2. ✅ The panel port, the fuller status and the network policy, with Go tests. On kind, check the web app's pod reaches 8081 and not 8080.
3. ✅ The web app's address for the floor, and the tab.
4. ✅ README, then AWS.

**Matt will test:** place an order and watch the mixer and oven; open a machine's panel; stop Dgraph and see the floor carry on; try it on a phone.

## Stage 2: break things

Buttons that simulate issues are Matt's idea. Which four, and what each does, are Claude's.

The buttons belong to a machine: clicking it opens its panel, with its buttons (Matt, 2026-12-29).

**Done when:** each button produces the result below, and the factory recovers, on kind and on AWS.

The buttons come with the faults in `GET /status` and the panel's list of them, and the red light for a jam.

| Button | The machine | The data hub should show |
| --- | --- | --- |
| **Restart** | Forgets its job | *Stuck*, with *Send job again* |
| **Power off / on** | Stops answering, and has forgotten its job when it comes back | *Not responding*, then *stuck* or carries on |
| **Jam / clear** | Stops partway, still saying *running* | *Taking longer than expected*, until cleared |
| **Unplug / plug in network** | Keeps working, but can't be reached and its messages are lost | *Not responding*, then finds the finished job by asking |

The simulator fakes each one itself. A button is a `POST`, and only a known machine and one of these faults are accepted. No pod is restarted, so the web app needs no access to Kubernetes. The hub already handles all four ([stage 6b](stage-6b-stuck-machine.md)), so it shouldn't need changes.

- **Jobs take only 5 seconds**, so *Restart* or *Jam* pressed while a machine is idle waits, and applies partway through its next job.
- **The buttons are public**, like the others. Faults clear themselves after 2 minutes, on a timer in the simulator so a closed browser can't leave one on, so one visitor can't leave the line broken, and the buttons get a rate limit on AWS. *(Claude's idea)*
- **A *Fix everything* button** clears all faults. *(Claude's idea)*

**Matt will test:** each button during an order, watching the floor and the *Data hub* tab side by side.

## Additional ideas

All of these are Claude's ideas. Some build on ideas already in the working plan.

- **Things moving on the floor:** dough tubs waiting beside the oven.
- **Machine readings:** oven temperature and mixer speed, which could later feed a time-series database.
- **Quality faults** (burnt loaves, forgotten yeast), once a batch can fail ([simulating problems](working-plan.md#additional-ideas)).
- **Other equipment as it arrives:** the SCADA-like controller from the [dispatch topic](working-plan.md#additional-ideas) idea could stand on the floor too.

## Things to know

- **Two open pull requests change nearby files** (29 December): [audit trail](https://github.com/mattjustfyi/factory/pull/158) and [observability stage 2](https://github.com/mattjustfyi/factory/pull/159). Expect small conflicts in `cmd/webapp/main.go`, `tabs.go`, the README and the working plan.
- **Faults are held in the simulator's memory**, so a real pod restart clears them.
- **The floor tab doesn't depend on the hub, but it does depend on the web app.**
