# Stage 1b: live on AWS

Dec 19, 2026 · detailed plan for stage 1b of the [working plan](working-plan.md)

## Goal

One small ARM server on AWS running k3s, reachable at your subdomain over HTTPS, serving a placeholder page. Nothing else is public. This is the home every later stage deploys to.

**Done when:** the placeholder page loads over HTTPS at your subdomain with a valid Let's Encrypt certificate, `http://` redirects to `https://`, and the only open ports are 80 and 443 (plus SSH from your IP).

Dgraph isn't deployed to AWS in this stage. The stage proves the server, the domain and HTTPS. Stage 1c is the first to deploy the factory there, starting with Dgraph.

## Decisions

### Open: Matt to decide

1. **How the AWS pieces get made.** The server, fixed IP, firewall rules and billing alert.
   - **By hand in the AWS console**, following a checklist in this plan. Most hands-on and quickest to start, but nothing in the repo records what was made, and redoing it means clicking through again.
   - **An AWS CLI script** in `deploy/aws/`. Repeatable and readable, but it doesn't track what already exists, so rerunning or tearing down needs care.
   - **OpenTofu (or Terraform)** files in `deploy/aws/`. Records exactly what exists, `tofu destroy` tears it all down, and it's what most teams use. One more tool to learn, plus a state file to keep safe and out of git.
2. **Where your domain's DNS lives.** If it's in Route 53, the subdomain record can be made alongside the server (and by OpenTofu if you pick it). If it's elsewhere (Cloudflare, your registrar), you add one A record by hand in that provider.
3. **Whether the subdomain goes in the repo.** The repo is public, and a subdomain of your own domain points at you. Either it goes in the Kubernetes files as is, or it lives in a small untracked file (or env var) that the deploy fills in, with `factory.example.com` in the repo.
4. **How HTTPS certificates are handled.**
   - **cert-manager**, installed from its Helm chart, with a Let's Encrypt issuer and a `Certificate` per host. The standard Kubernetes way, and certs live as Kubernetes secrets. A second Helm chart beside Restate's.
   - **Traefik's own Let's Encrypt support.** Traefik already comes with k3s and can fetch certificates itself with a few lines of config. Fewer moving parts, but certs live in a file on Traefik's volume, and it's less like what you'd see elsewhere.
5. **Always on, or stopped when not in use.** A t4g.large (2 ARM vCPUs, 8 GB) costs roughly $50 a month running all the time, plus a small charge for the fixed IP and the disk. Stopping it when you're not using it cuts most of that, but the page is down while it's stopped. This also decides how worthwhile a quick tear-down and rebuild is (see decision 1).
6. **Region.** Any region with t4g instances. Closest to you keeps SSH snappy.

### Smaller choices (made here; easy to change)

- **Instance.** `t4g.large`: ARM (Graviton), 8 GB, as the working plan says. 30 GB gp3 disk, enough for container images and Dgraph's volume later.
- **OS.** Ubuntu 24.04 LTS for arm64. k3s supports it well and most guides assume it.
- **Fixed IP.** An Elastic IP attached to the server, so the DNS record survives stops and starts.
- **Firewall.** One security group: 80 and 443 from anywhere, 22 from your IP only. The Kubernetes API (6443) stays closed. You reach it through an SSH tunnel.
- **Reaching the cluster from the Mac.** Copy k3s's kubeconfig to the Mac, pointed at `https://127.0.0.1:6443`, and open the API with `ssh -L 6443:localhost:6443`. Then `kubectl` works from the Mac as it does with kind, with a separate context name (`factory-aws`).
- **k3s as it comes.** Keep Traefik (ingress) and local-path storage, both bundled. Drop servicelb only if it gets in the way: on one server it simply binds 80 and 443 on the host, which is what we want.
- **Placeholder page.** A plain `nginx` pod serving one static HTML page from a ConfigMap, with a Service and an Ingress. It's replaced by the web app in stage 2.
- **AWS overlay.** `deploy/k8s/aws/` gets the placeholder and the ingress. It doesn't include the base (Dgraph) yet: stage 1c adds it.
- **Billing alert.** An AWS Budgets monthly cost budget (say $60) that emails you at 80% actual and 100% forecast. Set up first, before the server exists.
- **Let's Encrypt staging first.** Request a certificate from Let's Encrypt's staging server, check it works, then switch to production. Production has strict rate limits, and a broken setup can lock you out for a week.

## Files

Exact files depend on decisions 1 and 4. Roughly:

| File | What it is |
| --- | --- |
| `deploy/aws/` | The AWS pieces: OpenTofu files, a CLI script, or a console checklist (`README.md`), depending on decision 1 |
| `deploy/aws/k3s-install.sh` | Installs k3s on the server, pinned to a version. Run over SSH, or passed as the instance's user data |
| `deploy/k8s/aws/kustomization.yaml` | The AWS overlay |
| `deploy/k8s/aws/placeholder.yaml` | nginx Deployment, ConfigMap with the page, Service, Ingress with TLS |
| `deploy/k8s/aws/cluster-issuer.yaml` | Let's Encrypt staging and production issuers, if cert-manager |
| `scripts/aws-tunnel.sh` | Opens the SSH tunnel to the Kubernetes API |
| `README.md` | A short section on reaching and deploying to the AWS server |

Nothing secret goes in the repo: no AWS account ID, access keys, IPs, kubeconfig or OpenTofu state. `.gitignore` covers whichever of these the chosen route produces.

## Steps

1. **Billing alert.** Create the budget and check the confirmation email arrives.
2. **Versions.** Latest releases, checked 2026-12-19: k3s v1.37.4+k3s1 (same Kubernetes minor as kind's v1.37), cert-manager v1.22.0, OpenTofu v1.13.12, Traefik v3.8.3 (k3s bundles its own; nothing to install). Recheck the ones the chosen route uses.
3. **Server.** Make the security group, the server and the Elastic IP the chosen way (decision 1). SSH in.
4. **DNS.** Point the subdomain's A record at the Elastic IP. Check it resolves with `dig`.
5. **k3s.** Install k3s with `k3s-install.sh`. Copy the kubeconfig to the Mac, open the tunnel, and check `kubectl get nodes` from the Mac.
6. **Placeholder over HTTP.** Write the AWS overlay with the placeholder and a plain-HTTP ingress. Apply it and load the page over `http://`.
7. **HTTPS.** Set up certificates the chosen way (decision 4), against Let's Encrypt staging. When the staging certificate is issued, switch to production and turn on the HTTP-to-HTTPS redirect.
8. **Lock-down check.** From outside, check only 80 and 443 answer (`nmap` or `nc`), and that SSH refuses connections from other addresses.
9. **Docs.** README section on reaching the server, opening the tunnel and deploying the overlay. Note the rough monthly cost and how to stop the server.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Set up the billing alert** in the AWS console, whatever route the rest takes. It's quick and worth knowing where it lives.
- **Make the server and SSH in.** Whether by console, script or `tofu apply`, you run it and look around: `uname -m` shows `aarch64`, `free -h` shows the 8 GB.
- **Install k3s** over SSH, then watch it come up with `sudo k3s kubectl get pods -A`: Traefik, CoreDNS, local-path and metrics-server, all things kind doesn't give you.
- **Open the tunnel and switch contexts.** `kubectl config get-contexts`, `kubectl config use-context factory-aws`, and see the same `kubectl` drive a server in AWS.
- **Watch a certificate get issued.** `kubectl describe certificate` (or Traefik's logs) while Let's Encrypt checks the domain, then look at the certificate in the browser.
- **Optional:** stop and start the server, and check the page comes back on the same IP.

## Things to know

- **Dgraph must never be on the ingress.** It has no login and `/admin` can drop everything (see stage 1a). When stage 1c brings it to AWS, it stays a ClusterIP service, reached only through `kubectl port-forward` over the tunnel.
- **The Kubernetes API stays closed.** Opening 6443 to the internet, even with k3s's client certificates, is a common way clusters get attacked. The tunnel costs one extra command.
- **Ubuntu updates.** Turn on unattended security upgrades. A reboot now and then restarts k3s and every pod, which is fine for this project.
- **Let's Encrypt needs port 80.** The HTTP-01 challenge comes in on port 80, so it must stay open even after the redirect to HTTPS.
- **The Elastic IP costs money** whether or not the server is running (about $3.60 a month). Release it if the server is torn down for good.
- **Images must be arm64.** Every image the cluster pulls needs an arm64 build. nginx, Dgraph, Redpanda and Restate all have one; your own Go images get built for arm64 from stage 2.

## Out of scope for this stage

- Deploying Dgraph or the graph data to AWS (stage 1c).
- Pushing images to a registry (stage 2).
- Backups, monitoring (stage 13), more than one server, and automatic deploys from GitHub.
