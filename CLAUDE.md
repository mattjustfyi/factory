# Agent instructions

This project simulates a manufacturing data hub modelled on Rhize. Mentioning Rhize in the planning docs is fine. Don't use the name in code, UI labels, commit messages or the README; call it "the data hub" instead.

## Sensitive information

- This repo is public. Never add secrets, credentials, account IDs or personal details to code, commits or PRs, and flag any you find in review.

## Decision log

- [docs/decisions.md](docs/decisions.md) records the user's decisions, not the agent's.
- When the user makes an architectural or technical design decision, suggest adding it to the log and ask them for a quick description in their own words.
- Add only the user's words. Don't write entries on their behalf or add your own decisions, recommendations or reasoning.

## Plans

- When a commit finishes a piece of planned work, mark it with a ✅ in that same commit, in both places it appears:
  - the detailed plan for that stage, in docs/plan/
  - the matching item in [docs/plan/working-plan.md](docs/plan/working-plan.md)
- When every item in a stage is done, mark the stage's heading with a ✅ too.

## Dependencies and versions

- Don't take version numbers from memory. Before adding or bumping a dependency (GitHub Action, Go module, container image, Helm chart or tool), look up its latest release and use it, unless there's a reason not to. For example:
  - `gh api repos/<owner>/<repo>/releases/latest --jq .tag_name`
  - `go list -m <module>@latest`
  - `helm search repo <chart>`
- When bumping a major version, read the release notes for breaking changes.
- Pin container images by tag and digest (`image:tag@sha256:…`), using the multi-platform index digest. On every bump, look up the new digest from the registry along with the version.

## Agent instruction files

- CLAUDE.md is the real file and AGENTS.md is a symlink to it, so every tool reads the same instructions. Edit CLAUDE.md, and keep AGENTS.md a symlink.

## Docs

- [docs/plan/working-plan.md](docs/plan/working-plan.md): goals, architecture and staged build plan. Detailed plans for each stage go in docs/plan/ too.
- [docs/decisions.md](docs/decisions.md): the user's decision log.
