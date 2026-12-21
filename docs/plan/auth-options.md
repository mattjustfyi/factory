# Auth options for the web app

Dec 21, 2026 · research for decision 1 of the [stage 2 plan](stage-2-page-and-order-button.md) (who can press the buttons on the public site)

## The problem

From stage 2, the page at the public subdomain has *Order 1,000 loaves* and *Reset*, and both write to Dgraph. Anyone who finds the subdomain can press them. The data is throwaway, so the real harms are small:

- someone presses Reset while an employer is watching an order run;
- someone (or a bot) presses Order over and over, filling the graph and, from stage 3, keeping the four simulators busy;
- later, more pods do more work per order (Restate, Redpanda), so a flood costs more memory and CPU.

What matters more: employers have to be able to open the page and press the buttons, whether Matt sent them the link or they found it on his CV or GitHub. Every step in front of the button loses some of them. The source is public too, so anything secret has to live in `~/.config/factory/settings.env` and reach the cluster as a Kubernetes Secret, never in Git.

## How the data hub does it

The data hub uses **Keycloak** as its OpenID Connect provider ([Configure Keycloak](https://docs.rhize.com/latest/deploy/install/keycloak/), [install overview](https://docs.rhize.com/latest/deploy/install/overview/)). Keycloak is installed first, with Helm and its own PostgreSQL. One realm holds a client for each service: the database API, the admin UI, the Grafana dashboard and the other services. Users sign in to the UI and Grafana through the browser flow. Services get tokens with their client's secret, and the GraphQL API checks each token's roles, down to which rows a user can see. The release notes list Keycloak 26.3.3 with PostgreSQL 17.6 as tested.

So mirroring the data hub fully means Keycloak with a realm, clients, roles and service-to-service tokens. That's a big piece of work and memory, and most of it is about staff logging in to a real plant, not about letting strangers try a demo.

## The options

Memory figures are rough: measured numbers where the project publishes them, otherwise typical for a small Go or Java service. Versions are the latest releases, checked 2026-12-21.

### 1. Open, with limits

No login. The page and buttons are public, with limits so nobody can do much harm:

- a Traefik `rateLimit` middleware on the ingress for the `POST` routes (a few a minute per client IP);
- caps in the web app: at most a few open orders at once, Order refused with a friendly message when full;
- the graph reset to a clean factory on a timer (nightly, or when an order has sat finished for an hour), so it always looks tidy for the next visitor.

| | |
| --- | --- |
| Employer friction | None |
| Work | Small: a middleware file, a few lines in the web app, a CronJob or a timer in the web app |
| Memory | None extra |
| Secrets | None |
| Later stages | Nothing in the way. SSE, Grafana (anonymous viewer) and the ERP call inside the cluster all work as they are |

Downside: someone can still press Reset during somebody else's demo, and nothing shows off auth skills. Rate limiting by IP on k3s needs checking first: with k3s's built-in load balancer, Traefik may see the node's address instead of the visitor's, and may need `externalTrafficPolicy: Local` on its Service (set through a k3s `HelmChartConfig`). This is a known k3s quirk, not a blocker. Without it, the per-app caps still work.

### 2. Basic auth on the whole site

A Traefik `basicAuth` middleware on the ingress, with a username and password hash from `settings.env` stored as a Secret.

| | |
| --- | --- |
| Employer friction | High: they need the password, and the browser's grey login box looks dated. Someone who finds the site on GitHub can't see anything |
| Work | Very small |
| Memory | None extra |
| Secrets | One password hash, kept outside Git |
| Later stages | SSE works (browsers resend the password). Grafana can sit behind it. Fine technically |

A shared password ends up on the CV or in emails, so it isn't really secret, and it hides the page from exactly the people it's for.

### 3. Public page, password for the buttons

Anyone can watch; Order and Reset ask for a shared password (basic auth on the `POST` routes only, or a form in the web app).

Same problem as option 2 for the people who would press the buttons, with more code. The read-only half is good though: see option 5.

### 4. Share links or invite codes

Matt sends `https://…/?invite=abc123`; the web app turns the code into a cookie, and the buttons work for that browser.

| | |
| --- | --- |
| Employer friction | None for people Matt sends the link to; the buttons are dead for anyone who finds the site themselves |
| Work | Small, but hand-rolled: codes, cookies, expiry |
| Memory | None extra |
| Secrets | The codes, outside Git |

Links get forwarded, and a code on a CV is public. Not a common pattern to show off either.

### 5. Sign in with GitHub through oauth2-proxy

[oauth2-proxy](https://github.com/oauth2-proxy/oauth2-proxy) (v7.15.6) is the usual way to put a login in front of an app on Kubernetes. Traefik's `forwardAuth` middleware asks it whether each request is signed in. Two ways to use it:

- **a. Buttons only.** The page and its data are public. Only `POST /api/erp/orders` and `POST /api/reset` go through `forwardAuth`; pressing one when signed out sends you to "Sign in with GitHub" and back.
- **b. Whole site.** Nothing visible without signing in.

Any GitHub user can be let in (no allow-list), or only a list of usernames.

| | |
| --- | --- |
| Employer friction | Low for 5a: watching needs nothing; pressing needs one click and a GitHub "Authorize" once. Most people hiring for a Go/Kubernetes role have GitHub. A recruiter without it can still watch |
| Work | Moderate, mostly boilerplate: a GitHub OAuth app made by hand in GitHub's settings, a Deployment, a Service, a middleware and a Secret. kind needs its own OAuth app (GitHub allows one callback URL per app) or no login locally |
| Memory | Small: a Go binary, tens of MiB |
| Secrets | The OAuth app's client secret and a cookie secret, in `settings.env` → Secret |
| Later stages | SSE is a `GET`, so stays public under 5a; under 5b the cookie goes with it. Grafana can stay anonymous read-only, or trust oauth2-proxy's user header. The ERP call in stage 6 is inside the cluster and never passes the ingress |

Abuse is now tied to a GitHub account, and you can see who pressed what. One oauth2-proxy runs one provider, so adding Google means Dex (below) or a second instance. A nice property: oauth2-proxy can later point at Keycloak instead of GitHub with a config change, so this doesn't block option 7.

### 6. A small self-hosted login server

These run their own user list and login page. oauth2-proxy (or the app) then talks to them.

| | Latest | Memory | Notes |
| --- | --- | --- | --- |
| [Dex](https://github.com/dexidp/dex) | v2.46.1 | Small (Go) | No users of its own: a bridge to GitHub, Google and others, so visitors pick one. Useful only if one provider isn't enough |
| [Authelia](https://github.com/authelia/authelia) | v4.39.28 | Small (Go) | Users in a file or LDAP, built for forward auth. No "sign in with GitHub", so employers would need an account Matt makes |
| [Pocket ID](https://github.com/pocket-id/pocket-id) | v3.3.0 | Small (Go) | Passkeys only. Visitors must sign up and register a passkey: too much for a demo |
| [Zitadel](https://github.com/zitadel/zitadel) | v4.22.1 | A few hundred MiB plus PostgreSQL | Full identity provider, social login built in |
| [Authentik](https://github.com/goauthentik/authentik) | 2026.11.1 | Server, worker and PostgreSQL; guides suggest about 2 GB | Full identity provider, social login built in |

None of these is a better fit than option 5 or 7: the light ones need visitors to have an account here, and the heavy ones cost as much as Keycloak without mirroring the data hub.

### 7. Keycloak, as the data hub does

[Keycloak](https://github.com/keycloak/keycloak) (26.8.3) with PostgreSQL, a realm kept as a JSON export in Git (no secrets in it), GitHub and Google set up as identity providers so employers click one button, and oauth2-proxy or the web app itself checking the tokens.

| | |
| --- | --- |
| Employer friction | Low, as option 5, plus a Keycloak page that asks them to confirm their name and email the first time |
| Work | Large: Keycloak and PostgreSQL pods, the realm, clients, roles, backups, upgrades. Java, and slow to start |
| Memory | Keycloak's own [sizing guide](https://www.keycloak.org/high-availability/concepts-memory-and-cpu-sizing) puts a pod at about 1,000–1,250 MB, plus PostgreSQL: roughly 1.2–1.5 GiB of the 6.4 GiB free, before Redpanda, Restate and the rest |
| Secrets | Admin password, database password, GitHub and Google client secrets, outside Git |
| Later stages | The only option that also gives services their own tokens (an outside ERP, Grafana sign-in, Dgraph's JWT-based access rules), as the data hub does |

The most faithful copy of the data hub, and good to show, but it costs about a fifth of the server's spare memory to protect two buttons on throwaway data. Better as its own later stage, once there's something worth protecting.

### 8. A hosted login service

Auth0, Clerk, WorkOS or AWS Cognito (in the factory's AWS account, made with Terraform). No memory on the server, free at this size, social login built in.

Adds an outside account, its secrets and its own config to keep in step with the repo, and Cognito has no built-in GitHub login. The wiring in the cluster is the same as option 5 (oauth2-proxy pointed at it), so it brings little over GitHub directly.

Cloudflare Access is another hosted choice (email one-time code in front of the site), but it needs the domain's DNS on Cloudflare, and an emailed code is more friction than one click.

### 9. Each visitor gets their own sandbox

Each browser gets an anonymous cookie, and orders belong to it: Reset only clears your own orders, and the page highlights yours.

A full sandbox (each visitor with their own factory and machines) doesn't fit: the point of the factory is one set of four machines that orders share, and a copy per visitor would need its own simulators and graph. But the light version, "Reset only clears your orders", fixes the worst harm (wrecking someone else's demo) with a few lines and no login, and goes well with option 1. Orders from several visitors queueing for the same machines is realistic, not a problem.

## Recommendation

**Option 1, open with limits, plus option 9's light version: Reset only clears your own orders.**

- It's the only option with no friction for every employer, including one who found the site on their own.
- It needs no secrets, no extra pods and no memory, and gets in the way of nothing later: SSE, Grafana and the ERP call all work unchanged.
- It's the common pattern for public demos: rate limits at the ingress, caps in the app, a regular reset.
- Since the data is throwaway, the worst that's left is a visitor filling the graph up to the cap until the next timed reset.

It adds a little to stage 2: the Traefik rate-limit middleware (after checking the visitor's IP reaches Traefik), an open-orders cap, an anonymous visitor cookie that the order and Reset use, and a timed reset. Revisit when the graph holds anything worth keeping, or if abuse actually shows up.

**Runner-up: option 5a, sign in with GitHub through oauth2-proxy for the buttons only.** Use it if Matt wants a login to show, or if the open site gets abused. The page stays public, so watching has no friction, and pressing a button is one click for most technical employers. It's the standard Kubernetes way to add a login, small in memory, and later moves to Keycloak with a config change. The cost is one GitHub OAuth app per cluster, two secrets in `settings.env`, and a small risk of losing a non-technical visitor at the GitHub screen.

Keycloak (option 7) is the way to mirror the data hub properly. It's worth its own stage later, alongside service tokens and Dgraph's access rules, not as the guard on stage 2's buttons.
