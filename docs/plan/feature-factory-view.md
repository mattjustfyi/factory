# Feature: factory view

Dec 28, 2026 · detailed plan for the factory view in the [working plan](working-plan.md#features)

This feature shows how a custom frontend can be built on top of Rhize, for viewing and managing factory operations. It's a live drawing of the factory: batches moving through the machines, problems that need fixing, ingredients left, and what each batch was made from. It's for the people working there, so it uses their words (batch, dough, ingredients), not ISA-95's. [Stage 3](#stage-3-a-clearer-layout) changes this for the drawing.

## Additional work: tabs

The factory app as a whole has different purposes:

- Show the ISA-95 model under the hood, such as recipes, lots and job responses.
- Show the services under the hood: Redpanda, Restate, the hub and Dgraph.
- Show custom frontends built on Rhize, such as this one.

These need to be kept separate, so this feature also adds tabs to the page. The existing content goes in one tab, and this new view in a second. The [AI chatbot](feature-ai-chatbot.md) stays where it is, as a panel on the existing page.

## Stages

- ✅ **[Stage 1](#-stage-1-tabs)** adds the tabs. It merged first, on its own, so other features can use them.
- ✅ **[Stage 2](#-stage-2-the-factory-view)** builds the factory view in its tab.
- **[Stage 3](#stage-3-a-clearer-layout)** rearranges it, so it reads from top to bottom.

## Decisions

Decided (Matt, 2026-12-28), after trying a prototype:

- **Tabs keep the under the hood parts apart from the frontends.** Each frontend gets its own tab for now. The chatbot is the exception: it stays on the page it's on, in the *Data hub* tab (changed while building stage 1).
- **Keep from the prototype:** loaves visibly moving through the factory, tracing, total ingredients, working on a phone, and being ready for two lines.
- **Change:** the machines should look like factory equipment, but still be recognisable.
- **Leave out:** the 60-second timeline, and *Behind the scenes*.
- **Leave out Line 2** until it's switched on.
- **Tabs are isolated, in the page and in the code.** They share only the title and the row of tabs, so any *Order* button sits inside a tab. This can change later.
- **Each tab does its own refreshing, and only while it's open**, for performance.
- **Each tab is its own page**, for the first version. Leaving a page stops its refreshing, with no code to do it.
- **Today's page stays unchanged** below the row of tabs, as the *Data hub* tab.
- **The factory view opens first**, once it exists. Until then, *Data hub* does.
- **Tracing only goes backwards for now**, from bread to dough to ingredients.

## ✅ Stage 1: tabs

**Done when:** the page has working tabs, on kind and on AWS, and a new tab can be added without touching the others' code.

- ✅ The title stays at the top, then a row of tabs, then the open tab's content.
- ✅ Two tabs to start with: *Data hub* (today's page, including the chat) and *Factory view* (a line saying it's being built).
- ✅ **Each tab is its own page**, at `/data-hub` and `/factory-view`, and the tabs are ordinary links. `/` goes to the default tab.
- ✅ **Each has its own folder** of HTML, CSS and JavaScript, in `internal/web/tabs/`. The title and row of tabs come from one shared template, which the web app adds to every page. A new tab is a new folder and a line in `tabs.go`.
- ✅ The row of tabs scrolls sideways on a phone, once there are too many to fit.
- ✅ Plain HTML, CSS and JavaScript, as now. A framework isn't needed for this, and one tab could use one later without affecting the others.
- ✅ **On AWS**, deployed 2026-12-28 (images 1.0.61).

**Things to know:**

- Switching tabs loses the chat's conversation, and cuts off an answer still being written, as the page doesn't keep the chat ([idea](#additional-ideas)).
- The chat is on the public site too, and has [no limits yet](feature-ai-chatbot.md#limits-and-cost). Only the monthly spend limit protects the bill.

**Matt tests:** switch tabs, refresh, use the back button, ask the chat a question, and try it on a phone. In the browser's network panel, check that the *Data hub* requests stop when you leave its tab.

## ✅ Stage 2: the factory view

**Done when:** you can follow an order from waiting to finished on the drawing, and trace any of its batches, on kind and on AWS.

### What it shows

- **The line:** waiting batches → mixer → dough → oven → finished. Numbered batches move along it, changing from ticket to dough to loaves.
- **Each machine:** its state, its batch and how far through the job it is. A job past its time shows as *overdue*, before the hub's check at 30 seconds. It counts from when the job first started, so a job that's sent again shows as *overdue* until it's done.
- **Stuck machines**, with the *Send job again* button.
- **An *Order 1,000 loaves* button** of its own, so you can start an order and watch it without leaving the tab.
- **The order:** loaves finished out of 1,000, and the orders waiting behind it.
- **Ingredients:** kilograms left, and how many more orders that covers. Numbers rather than filling tanks, as an order uses only 0.1% of the stock and a tank would never seem to move.
- **Tracing:** pick a batch to see its bread lot, dough lot and ingredient lots, with the machines and times.

### How it works

- **Almost all the data is in the graph already.** The view gets its own Go package, query and address, rather than adding to the *Data hub* tab's. It reads the same things plus each machine's line, job start times and stock. Tracing has a second address, called when a batch is picked.
- **The buttons call the addresses that exist today**, so the queue and rate limits still apply.
- **It checks for updates every second**, where the *Data hub* tab checks every two. It pauses while the browser tab is in the background. Jobs take 5 seconds, so animating between checks looks live enough without SSE or the change feed.
- **A batch slides to wherever it is now.** A check can miss a step, so the drawing can't assume it sees every one.
- **Lines come from the data**, with a list in `factoryview.go` of which to show. Switching on Line 2 then means adding it to the list, not changing the drawing.
- **The server works out how long each job has been running**, so *overdue* isn't wrong on a device whose clock is off.
- **Orders go by the last 4 characters of their ID**, such as *K3F9*, as the full one is too long to read out.
- **Its tab comes first in the row**, as it's the one that opens first.
- **The machines are simple side-on drawings**, like a control room screen: an industrial spiral mixer and a deck oven, in greys, keeping strong colours for problems.

### Steps

1. ✅ **Redraw the machines** in the prototype, and show Matt before building the rest.
2. ✅ **The data:** the view's query and the tracing address, with Go tests.
3. ✅ **The view**, on its tab, which becomes the one that opens first.
4. ✅ **The README.**
5. ✅ **On AWS**, deployed 2026-12-29 (images 1.0.69). One order ran from start to finish on the public site, and its last batch traced back to its ingredients.

### What Matt will test

- Place two orders and follow a batch from start to finish.
- Pick a finished batch and trace it. Pick a waiting one, which has nothing to trace yet.
- Restart Oven 1 during a job: it goes *overdue*, dough builds up, it goes *stuck*, and *Send job again* fixes it.
- Try it on a phone.

## Stage 3: a clearer layout

From Matt's notes after trying stage 2 (2026-12-29).

**Done when:** the page reads from top to bottom in the order things happen, and it's clear which orders are queued and which batches belong to the current order, on kind and on AWS.

### What's wrong now

- **The *Waiting* section mixes two things:** the current order's batches, and the orders behind it.
- **The hierarchy is wrong.** The current order's name and progress sit outside the grey drawing area, while the next orders are inside it. That makes the next orders look like part of the current one.
- **Ingredients are at the bottom**, but they come first in the flow.

### The new order, top to bottom

1. **Ingredients left.**
2. **The *Order 1,000 loaves* button.**
3. **Orders:** the current one with its progress, and the queued ones, side by side as equals.
4. **The drawing:** the current order's queued batches → Line 1 → finished. No orders in here.
5. **Genealogy:** what the picked batch was made from.

### ISA-95 terms

The drawing's labels change to ISA-95 terms. These are the ones [we use](../research/isa-95.md):

| On the page now | ISA-95 term |
| --- | --- |
| Order | Operations request |
| Batch | Work request |
| A batch's mix or bake | Job order |
| What a batch was made from | Genealogy (Rhize's word for tracing lots) |

### Maybe: trace forwards from an ingredient

Pick an ingredient lot in the genealogy, and see the other loaves made from it, as a recall would need.

There's only one lot each of flour, water and yeast in the seed data, so for now every loaf comes from the same three and the answer would always be every batch. To be useful, it needs more lots, and orders that move on to the next one.

### To decide when starting this stage

- Whether to include tracing forwards, with the extra lots it needs, or leave it for later.
- How far the ISA-95 terms go: only the queued batches, or the orders and genealogy too. And whether they replace the everyday words or sit beside them, such as *Batches (work requests)*.

### What Matt will test

- Place three orders: the current one and the two queued are easy to tell apart, and the drawing shows only the current order's batches.
- Pick a finished batch and see its genealogy.
- Try it on a phone, where the drawing now starts further down.

## Additional ideas

- **An ISA-95 tab:** follow one order through the model, from operations request to work requests, job orders, job responses and lots, beside the recipe. Nothing shows this yet.
- **A services tab:** messages moving through Redpanda, Restate, the hub and Dgraph. Needs the [activity feed](working-plan.md#additional-ideas).
- **Line 2**, once it's [switched on](working-plan.md#additional-ideas).
- **Keep the chat when switching tabs.** The web app already holds each chat for 30 minutes, so the page could load it again, with a new address to fetch it from. Or switch tabs with JavaScript instead, with each tab starting and stopping its own refreshing.
- **Instant updates:** the web app reads Dgraph's change topic, from the activity feed, and pushes changes to the page (SSE).
