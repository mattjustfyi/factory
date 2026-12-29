# Checking a change on AWS

For agents, once Matt has said a PR is ready. A merge deploys itself (README, "Automatic deploys"), so the job is to wait for that and then check the change on the live site. Skip it if the PR only changes docs.

1. **Before the merge, say if anything has to be done by hand.** The deploy doesn't load the graph schema (`graph-load.sh aws`, which also resets the stock), make topics or secrets, change Restate's settings or register new hub handlers. Tell Matt which the change needs, and agree when he'll run them, as the merge deploys straight away.
2. **Wait for the merge.** Check `gh pr view <number> --json state,mergeCommit` every minute or so, in a background command that ends once it's merged.
3. **Wait for the deploy.** List the runs with `gh run list --workflow deploy.yml --json databaseId,headSha,status,conclusion`. The change is live once a run's `deploy` job has succeeded (`gh run view <id> --json jobs`) and its `headSha` is the merge commit or later (`git merge-base --is-ancestor <merge commit> <headSha>`).
   - A **skipped** `deploy` job means the images aren't pinned yet. Another run follows the pin merge.
   - A **failed** run: read it with `gh run view <id> --log-failed` and tell Matt. The server may be stopped.
4. **Run a few quick checks of the feature.** The site is at `FACTORY_DOMAIN` in `~/.config/factory/settings.env`. Never write that address into the repo, a commit or a PR. Look for what kind can't show: data already on the server, HTTPS and the rate limits, and a smaller server.
5. **It's a shared, public site.** Don't reset or reload the graph. Place only the orders and ask only the chat questions the check needs, as each changes data or costs money. Tell Matt what you checked, what happened and what you changed.
