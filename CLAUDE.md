# Agent instructions

This project simulates a manufacturing data hub modelled on Rhize. Mentioning Rhize in the planning docs is fine. Don't use the name in code, UI labels, commit messages or the README; call it "the data hub" instead.

## Sensitive information

- This repo is public. Never add secrets, credentials, account IDs or personal details to code, commits or PRs, and flag any you find in review.

## Agent instruction files

- CLAUDE.md is the real file and AGENTS.md is a symlink to it, so every tool reads the same instructions. Edit CLAUDE.md, and keep AGENTS.md a symlink.

## Docs

- [docs/plan/working-plan.md](docs/plan/working-plan.md): goals, architecture and staged build plan. Detailed plans for each stage go in docs/plan/ too.
