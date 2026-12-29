---
description: Work out the next unit of planned work, do only that, and open a PR
---

Do exactly one unit of planned work, then stop. Fetch `origin/main` first and base your branch on it.

## Keep the chat title current

Matt runs several sessions at once and tells them apart by their titles. Title this one `<status>: <feature shorthand name>`, such as `Working: audit trail`, keep the same name throughout, and change the status as soon as it changes, including when Matt's reply puts you back to work.

| Status | When |
| --- | --- |
| `Working` | You're working on it |
| `Needs you` | Waiting for Matt to answer, decide, do something only he can, or mark the PR ready |
| `Local test` | Waiting for Matt to test it locally |
| `AWS test` | Waiting for the deploy, or checking the change on AWS |
| `Waiting CI` | Waiting for CI, the review or the image pinning PR |

Set the title with the session rename tool (`set_session_title` in cloud sessions). If the session has no such tool, skip this.

## The kind cluster

When you need to run the factory on Matt's machine, claim a cluster. Don't use another session's, or make one with `kind` yourself. Skip this in a cloud session, where it isn't set up to work.

- **Claim:** `scripts/cluster.sh claim "<feature shorthand name>"`, with a 10 minute timeout. It sets up the whole factory from your branch and prints the cluster's name. Add `--with grafana` or `--with console` only if the work needs them. Claiming again gives you the same cluster.
- **Use it:** the `kind` scripts find your cluster by themselves. Add `--context kind-<name>` to every `kubectl`, and `KUBE_CONTEXT=kind-<name>` to the scripts that take it. After a code change, run the matching `scripts/*-kind.sh`.
- **Addresses:** every app in the cluster is already open at the cluster's name and the app's usual port, such as `http://cluster-2:8081` for the page. `claim` and `scripts/cluster.sh list` show them all. Don't use `localhost`, which is `cluster-1`, or `kubectl port-forward`.
- **Tell Matt** the cluster's name and the page's address when you hand over for a local test. His terminal isn't this session, so commands for him need the name in them.
- **Release:** `scripts/cluster.sh release`, as soon as Matt says he's finished testing locally, or if the work stops. Not before: it deletes everything in the cluster. Claim again if a later change needs testing.
- **None free, or not enough memory:** show Matt the list it prints, with the session links, and ask which to release. Only use `--force` on a cluster he names.

## 1. Find the current stage

It's the first stage in [docs/plan/working-plan.md](../../docs/plan/working-plan.md) whose heading has no ✅. Stages 1a to 3 have their own sections. Stage 4 onwards is only the rough numbered list, so the first item there without a ✅ is the current stage.

## 2. Brief Matt first

Once you know what's next (a stage plan to write, or a step to do), tell Matt before doing any of it. A few short sentences in plain words, little jargon:

- What it's for: what it achieves, prevents or solves.
- The problem behind it, if there is one.
- Any risks to keep in mind.

Keep it brief; he'll ask if he wants more. Then carry on without waiting.

## 3. No detailed plan yet? Write one, and nothing else

If `docs/plan/` has no detailed plan for the stage:

- For a stage that's only in the rough list, first turn its list item into a proper stage section in the working plan, in the same style as the others.
- Write `docs/plan/stage-<id>-<slug>.md` with the same layout as [stage-1a-factory-graph.md](../../docs/plan/stage-1a-factory-graph.md), and link it from the stage's section.
- List the open decisions and ask Matt about them. Don't decide them for him. When he answers, suggest decision-log entries in his own words.
- The plan gets its own PR. Don't start any step.

## 4. Otherwise, do the first step without a ✅

Do only that step from the stage's detailed plan.

Treat the plan's details as a starting point, not requirements. Matt wrote the goals and the stage outlines, but an agent wrote most of the detailed steps, so the specific tools, layouts and approaches in them are an agent's opinions, not his. Before building, ask whether there's a simpler or more idiomatic way to reach the step's goal. If a detail turns out awkward and needs a workaround, drop it or do it a simpler way rather than adding complexity that someone has to maintain later. Say what you changed and why in your brief and in the PR, and update the plan to match.

- Stop at anything listed under "What you'll try yourself": give Matt the commands, then wait for him to report what happened before going on.
- Ask before installing anything.
- Look up the latest version of each tool, image or dependency the step uses, rather than trusting the plan or memory. If it has changed, update the version and "checked" date in the plan.

## 5. Mark progress

In the same commit as the work:

- Mark the step ✅.
- Mark a working-plan item ✅ only when everything it covers is finished; one item can span several steps.
- When it's the stage's last step, make sure all its working-plan items are ✅, and mark the stage heading ✅.

## 6. Finish

Commit, push and open a **draft** PR against `main` (`gh pr create --draft`), then stop. Draft PRs aren't reviewed by the Claude review workflow, so the rounds of changes that follow don't each start a review.

When Matt says the PR is ready, release your kind cluster if you still have one, then mark it ready for review with `gh pr ready`. That starts the review, and from then on every push is reviewed.

Then check the change on AWS once it's merged, following [docs/aws-check.md](../../docs/aws-check.md).

**Checkmark-only PRs:** if a PR's only change is adding a ✅ to the plans for something that's complete, create it, mark it ready and merge it (`gh pr merge --squash`) without asking Matt. Anything else in the diff means it waits for him as usual.

Don't start a session for the next step: Matt starts a new one himself with `/next-step`.
