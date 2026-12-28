# Decision log

This is the project owner's decision log, written by a human. It isn't a place for AI agents to record their own decisions.

- Each entry is a decision the owner made, in the owner's own words.
- Agents may suggest adding a decision, but only add or edit an entry when the owner asks, using only what the owner said.
- Don't edit existing entries unless asked.

Add new entries below in this format:

```markdown
## YYYY-MM-DD: Short title

What was decided and why.
```

## 2026-12-21: Logins later, and kept simple

The data hub isn't multitenant so any effort spent on this for demo purposes is a distraction and complication. I'm open to the idea of providing each employer with their own username and login, or perhaps once someone initiates and order they (or others) have to wait for it to finish. It's very unlikely 2 people look at this at the same time, so a solution can be very simple too: E.g. anyone other than the first person to open the page has only a read-only view. Then when that person leaves or becomes inactive, the next person who joined moves to a read/write view. This can be client side protection only.

## 2026-12-22: Restate reads Redpanda itself, no separate container

We're not building anything long-term here and there's no additional learning/demonstration value for going with a separate container especially when we have to build it ourselves.

## 2026-12-28: Tabs for different UIs and the internals

Use tabs to separate different UI usecases built on Rhize and to be able to show the internals of how this application is working while not cluttering those UIs
