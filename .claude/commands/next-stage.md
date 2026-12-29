---
description: Plan or build the next stage of a feature, then open a PR
argument-hint: <feature name, such as "ai chatbot">
---

Work on the next stage of this feature: **$ARGUMENTS**

Do exactly one thing, either planning a stage or building a whole one, then stop. Fetch `origin/main` first and base your branch on it.

## Keep the chat title current

Matt runs several sessions at once and tells them apart by their titles. Title this one `<status>: <feature shorthand name>`, such as `Working: ai chatbot`, keep the same name throughout, and change the status as soon as it changes, including when Matt's reply puts you back to work.

| Status | When |
| --- | --- |
| `Working` | You're working on it |
| `Needs you` | Waiting for Matt to answer, decide, do something only he can, or mark the PR ready |
| `Local test` | Waiting for Matt to test it locally |
| `AWS test` | Waiting for Matt to test it on AWS |
| `Waiting CI` | Waiting for CI, the review or the image pinning PR |

Set the title with the session rename tool (`set_session_title` in cloud sessions). If the session has no such tool, skip this.

## 1. Find the feature and its next stage

Feature plans are `docs/plan/feature-<slug>.md`, listed under Features in [docs/plan/working-plan.md](../../docs/plan/working-plan.md). The name doesn't have to match exactly.

- **No name given:** list the features and the next stage of each, and ask Matt which one.
- **Nothing matches:** look in the working plan's "Additional ideas" too, then check with Matt that you have the right thing before starting a new feature.

Then, in the feature's plan:

- **A planned stage has no ✅ on its heading:** build the first one (step 4).
- **Every planned stage is done, or there's no plan yet:** plan the next stage (step 3).

## 2. Brief Matt first

Before doing any of it, tell Matt what's next in a few short sentences, in plain words:

- What it's for: what someone will be able to do or see afterwards.
- Any risks to keep in mind.
- Anything only he can do, such as creating an API key, so he can start on it.

Then carry on without waiting, unless you can't start without him.

## 3. Planning a stage

Matt decides what goes in the next stage. Suggest one or two options from the plan's ideas, say which you'd pick and why, and ask him.

Then write the stage into the feature's plan, in the same layout as stage 1 of [feature-ai-chatbot.md](../../docs/plan/feature-ai-chatbot.md). For a new feature, create the plan file.

- Follow the feature's principles, if it has any.
- Move what the stage covers out of the plan's ideas, so nothing is listed twice.
- Add the stage under Features in the working plan, linked to the detailed plan.
- Ask Matt about any open decisions. Don't decide them for him.
- The plan gets its own PR. Don't start building.

## 4. Building a stage

Build the whole stage: every step without a ✅, testing as you go. Matt tests the finished stage, not each step.

- **The plan is a starting point, not a spec.** An agent wrote most of the details. If there's a simpler way to reach the goal, use it, say what you changed and why, and update the plan to match.
- **Get it working first.** Don't add hardening or optimisation the stage doesn't ask for. Put those in the plan's ideas.
- Ask before installing anything on Matt's machine.
- Look up the latest version of each tool, image or dependency, rather than trusting the plan or memory. If it has changed, update the version and "checked" date in the plan.
- **If you can't finish part of it,** say so plainly, and leave its step without a ✅.

## 5. Mark progress

In the same commit as the work, in both the feature's plan and the working plan:

- Mark each finished step or item ✅.
- When everything in the stage is done, mark its heading ✅ too.

Some steps, such as deploying to AWS, may have to wait until the PR is merged. Leave those without a ✅ and tell Matt what's left.

## 6. Finish

Commit, push and open a **draft** PR against `main` (`gh pr create --draft`). Draft PRs aren't reviewed by the Claude review workflow, so the changes that follow don't each start a review.

For a built stage, give Matt the plan's list of things to test, with the commands to run. Then stop.

When Matt says the PR is ready, mark it ready for review with `gh pr ready`. That starts the review, and from then on every push is reviewed.

Don't start the next stage: Matt does that himself with `/next-stage`.
