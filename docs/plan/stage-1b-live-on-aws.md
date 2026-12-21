# Stage 1b: live on AWS

Dec 19, 2026 · detailed plan for stage 1b of the [working plan](working-plan.md)

## Goal

One small ARM server on AWS running k3s, reachable at your subdomain over HTTPS, serving a placeholder page. Nothing else is public. This is the home every later stage deploys to.

**Done when:** the placeholder page loads over HTTPS at your subdomain with a valid Let's Encrypt certificate, `http://` redirects to `https://`, and the only open ports are 80 and 443 (plus SSH from your IP).

Dgraph isn't deployed to AWS in this stage. The stage proves the server, the domain and HTTPS. Stage 1c is the first to deploy the factory there, starting with Dgraph.

## Decisions

### Decided

- **Terraform makes the AWS pieces.** The SSH key pair, security group, server and Elastic IP are Terraform files in `deploy/aws/`, so `terraform plan` shows what would change and `terraform destroy` tears it all down. Terraform rather than OpenTofu because it's what job ads ask for; the files would be the same in either. AWS credentials come from your AWS login on the Mac (`~/.aws/`), never from the files.
- **Its own AWS account.** The factory runs in a `factory` member account in your existing AWS organization, not in the management account or alongside another project. Its bill is separate, an account-wide budget covers only the factory, and closing the account removes everything. You sign in through the organization's IAM Identity Center portal, with a `factory` profile in the AWS CLI. The scripts take the profile from the settings file, so nothing else needs setting.
- **The Terraform state file lives outside the repo.** `terraform.tfstate` (and its `.backup`) records everything Terraform made, in plain text: account ID, IPs, resource IDs. It goes in `~/.config/factory/`, next to the settings, so every checkout and worktree uses the same one and removing a worktree can't delete it. `aws-tf.sh` points Terraform's local backend there, and puts Terraform's working folder (the downloaded AWS provider, normally `.terraform/`) in `~/.config/factory/` too. The repo's `.gitignore` still lists the state and `.terraform/` to catch stray copies. If the state is lost, Terraform forgets what it made and the clean-up is by hand in the console.
- **DNS stays at Namecheap.** You add one A record by hand in Namecheap for the subdomain, pointing at the Elastic IP. Terraform doesn't manage DNS. Because the record lives outside Terraform, delete it by hand if the Elastic IP is ever released: a record left pointing at an IP AWS has handed to someone else would show their server at your subdomain.
- **Nothing specific to you goes in the repo.** No subdomain, region, AWS account ID, IP addresses, email address or SSH key. They live in one settings file outside the repo, `~/.config/factory/settings.env` (or wherever `FACTORY_SETTINGS` points), so every checkout and worktree shares it and it can't be committed by mistake. The repo has `deploy/aws/settings.env.example` with placeholder values (`factory.example.com`), and the README uses the placeholders too. A small wrapper passes the settings to Terraform (as `TF_VAR_…` variables) and fills the domain into the Kubernetes files when deploying.
- **cert-manager handles HTTPS certificates**, installed from its Helm chart, with Let's Encrypt as the issuer. Certificates are stored in the cluster as Kubernetes secrets, so they survive Traefik restarts and server reboots, and repeated restarts can't use up Let's Encrypt's limits on repeat requests.
- **Stopped when not in use, for now.** The server is started for a work session and stopped afterwards, which cuts the bill to about $6 a month plus the hours it runs. It switches to always on just before the job application goes in. The Elastic IP and the disk survive a stop, so the domain, k3s and its data come back by themselves.
- **Region** is set in the settings file, not in the repo.
- **Credentials are up to the developer.** AWS sign-in, the SSH key and the kubeconfig stay outside the repo folder. How each developer keeps them away from other programs, including AI agents, is their choice; the plan doesn't prescribe a tool.

### Smaller choices (made here; easy to change)

- **Instance.** `t4g.large`: ARM (Graviton), 8 GB, as the working plan says. 30 GB gp3 disk, enough for container images and Dgraph's volume later.
- **OS.** Ubuntu 24.04 LTS for arm64. k3s supports it well and most guides assume it. Terraform finds the latest image itself rather than pinning an image ID.
- **Fixed IP.** An Elastic IP attached to the server, so the DNS record survives stops and starts.
- **Firewall.** One security group: 80 and 443 from anywhere, 22 from your IP only. The Kubernetes API (6443) stays closed. You reach it through an SSH tunnel.
- **Reaching the cluster from the Mac.** Copy k3s's kubeconfig to the Mac, pointed at `https://127.0.0.1:6443`, and open the API with `ssh -L 6443:localhost:6443`. Then `kubectl` and `helm` work from the Mac as they do with kind, with a separate context name (`factory-aws`). The kubeconfig is private too: it lives in `~/.kube/`, never in the repo.
- **k3s as it comes.** Keep Traefik (ingress) and local-path storage, both bundled. On one server, k3s's built-in load balancer simply binds 80 and 443 on the host, which is what we want.
- **Placeholder page.** A plain `nginx` pod serving one static HTML page from a ConfigMap, with a Service and an Ingress. It's replaced by the web app in stage 2.
- **AWS overlay.** `deploy/k8s/aws/` gets the placeholder and the ingress. It doesn't include the base (Dgraph) yet: stage 1c adds it.
- **Billing alert.** An AWS Budgets monthly cost budget (say $60) that emails you at 80% actual and 100% forecast. Set up by hand in the console, first, before the server exists. It lives in the factory account, so it covers only the factory. Made by hand rather than in Terraform, so `terraform destroy` can't remove it.
- **Let's Encrypt staging first.** Request a certificate from Let's Encrypt's staging server, check it works, then switch to production. Production has strict rate limits, and a broken setup can lock you out for a week. The email Let's Encrypt sends expiry notices to comes from the settings file.
- **Start and stop.** `scripts/aws-start.sh` and `scripts/aws-stop.sh` wrap `aws ec2 start-instances` and `stop-instances`, finding the instance by its tag. An automatic nightly stop can come later if it's easy to forget.

## Files

| File | What it is |
| --- | --- |
| `.gitignore` | `.envrc` (already there), and as a safety net against stray copies: `settings.env`, `*.tfstate`, `*.tfstate.*`, `.terraform/`, `*.tfvars` |
| `deploy/aws/settings.env.example` | Placeholder settings: AWS CLI profile, domain, region, your IP for SSH, path to your SSH public key, Let's Encrypt email. Copy to `~/.config/factory/settings.env` and fill in |
| `deploy/aws/*.tf` | Terraform: AWS provider (pinned), variables, SSH key pair, security group, instance, Elastic IP, and outputs (the IP, the SSH command) |
| `deploy/aws/.terraform.lock.hcl` | Terraform's record of exact provider versions. Committed, as Terraform recommends; it holds nothing personal |
| `deploy/aws/k3s-install.sh` | Installs k3s on the server, pinned to a version. Passed as the instance's user data, or run over SSH |
| `deploy/k8s/aws/kustomization.yaml` | The AWS overlay |
| `deploy/k8s/aws/placeholder.yaml` | nginx Deployment, ConfigMap with the page, Service, Ingress with TLS. Host is `factory.example.com`, replaced from the settings file when deploying |
| `deploy/k8s/aws/cluster-issuer.yaml` | Let's Encrypt staging and production issuers for cert-manager |
| `scripts/aws-tf.sh` | Loads the settings and runs Terraform with them, keeping its state and working folder in `~/.config/factory/` |
| `scripts/aws-deploy.sh` | Loads the settings, fills in the domain and applies the AWS overlay |
| `scripts/aws-kubeconfig.sh` | Copies k3s's kubeconfig to `~/.kube/factory-aws.yaml`, with the context named `factory-aws` |
| `scripts/aws-tunnel.sh` | Opens the SSH tunnel to the Kubernetes API |
| `scripts/aws-start.sh`, `scripts/aws-stop.sh` | Start and stop the server |
| `scripts/aws-instance.sh` | Shared by the start and stop scripts: loads the settings and finds the server by its tags |
| `README.md` | A short section on the settings file, reaching the server, deploying, and starting and stopping it |

Before each commit in this stage, check the diff for anything personal: the domain, region, IPs, account ID or email.

## Steps

1. ✅ **Account and billing alert.** Create the `factory` member account in the organization, give yourself access to it in IAM Identity Center, and make the `factory` CLI profile with `aws configure sso`. Check `aws sts get-caller-identity` shows the factory account. Create the budget in the factory account and check it appears in the Budgets list with both alerts. (An email-only budget sends no confirmation email.)
2. ✅ **Settings and `.gitignore`.** Write `.gitignore` and `settings.env.example`. Copy the example to `~/.config/factory/settings.env` and fill it in.
3. ✅ **Server.** Write the Terraform files. Install Terraform (latest v1.17.3, AWS provider v6.75.0, both checked 2026-12-19), then `init`, `plan` and `apply` through `aws-tf.sh`, run by you. Check the state file is in `~/.config/factory/` and `git status` lists nothing new. The Elastic IP has `prevent_destroy`, so it can't be removed (and the DNS record broken) without editing the file first. The instance ignores changes to its image after it's made, so a newer Ubuntu image doesn't make Terraform replace the server and wipe its disk. SSH in.
4. ✅ **DNS.** Add the A record at Namecheap. Check it resolves with `dig`.
5. ✅ **k3s.** Install k3s (latest v1.37.4+k3s1, checked 2026-12-19; same Kubernetes minor as kind's v1.37) with `k3s-install.sh`. Copy the kubeconfig to the Mac, open the tunnel, and check `kubectl get nodes` from the Mac.
6. ✅ **Placeholder over HTTP.** Write the AWS overlay with the placeholder (nginx 1.30.9-alpine, the latest stable, checked 2026-12-20) and a plain-HTTP ingress. Deploy it with `aws-deploy.sh` and load the page over `http://`.
7. ✅ **HTTPS.** Install Helm on your workstation (latest v4.3.3, checked 2026-12-20), then cert-manager (latest v1.22.0, checked 2026-12-20) from its chart. Add the issuers and get a certificate from Let's Encrypt staging. When it's issued, switch to production and turn on the HTTP-to-HTTPS redirect.
8. ✅ **Stop and start.** Write the start and stop scripts. Stop the server, start it again, and check the page comes back over HTTPS on the same IP.
9. ✅ **Lock-down check.** From outside, check only 80 and 443 answer (`nmap` or `nc`), and that SSH refuses connections from other addresses.
10. ✅ **Docs.** README section on the settings file, reaching the server, opening the tunnel, deploying, and starting and stopping it. Note the rough monthly cost.

## What you'll try yourself

Small, hands-on parts, each about 10–20 minutes:

- **Set up the billing alert** in the AWS console. It's quick and worth knowing where it lives.
- **Run Terraform.** Read the `terraform plan` output before applying, then apply. Change something small (a tag), plan again and see the diff. Look at the state file to see what it records (but never commit it).
- **SSH in and look around.** `uname -m` shows `aarch64`, `free -h` shows the 8 GB.
- **Add the DNS record** at Namecheap and watch it resolve with `dig`.
- **Install k3s** over SSH, then watch it come up with `sudo k3s kubectl get pods -A`: Traefik, CoreDNS, local-path and metrics-server, all things kind doesn't give you.
- **Open the tunnel and switch contexts.** `kubectl config get-contexts`, `kubectl config use-context factory-aws`, and see the same `kubectl` drive a server in AWS.
- **Install cert-manager with Helm** and watch a certificate get issued: `kubectl describe certificate` while Let's Encrypt checks the domain, then look at the certificate in the browser.
- **Stop and start the server** and check the page comes back.

## Things to know

- **Dgraph must never be on the ingress.** It has no login and `/admin` can drop everything (see stage 1a). When stage 1c brings it to AWS, it stays a ClusterIP service, reached only through `kubectl port-forward` over the tunnel.
- **The Kubernetes API stays closed.** Opening 6443 to the internet, even with k3s's client certificates, is a common way clusters get attacked. The tunnel costs one extra command.
- **A VPN can make every port look open.** Some VPNs answer every connection themselves, so `nc` reports every port open, even ones nothing listens on. Run the lock-down check with the VPN off, and confirm SSH from the allowed address with a real login rather than `nc`.
- **Your IP changes.** Home IPs change now and then. So does a VPN's exit address. When SSH stops working, update the IP in your settings file and run `scripts/aws-tf.sh apply` again.
- **Ubuntu updates.** Turn on unattended security upgrades. A stopped server gets none, so expect it to catch up for a few minutes after a long break. A reboot restarts k3s and every pod, which is fine for this project.
- **Worktrees share one setup.** Settings and Terraform state are outside the repo, so a new worktree needs nothing copied in. `aws-tf.sh init` downloads nothing new if the provider is already in `~/.config/factory/`.
- **A failed certificate request waits an hour.** After a failure, cert-manager backs off before retrying (1 hour, then longer). Let's Encrypt occasionally fails an order with "Certificate not found" on its side. To retry straight away, delete the Certificate (`kubectl -n factory delete certificate placeholder-tls`): the ingress recreates it at once, without the failure, and the old certificate keeps serving meanwhile.
- **Let's Encrypt needs port 80.** The HTTP-01 challenge comes in on port 80, so it must stay open even after the redirect to HTTPS.
- **The subdomain is public anyway.** Every Let's Encrypt certificate is published in public Certificate Transparency logs, so scanners find the subdomain within minutes. Keeping it out of the repo stops the code being linked to the server, but the real protection is that nothing except the web page is exposed.
- **Starting takes a few minutes.** `aws-start.sh` returns once AWS reports the server running, but k3s, Traefik and the page need another minute or two before the page answers.
- **Stopped still costs a little.** The Elastic IP (about $3.60 a month) and the disk are charged while the server is stopped. Running all the time is roughly $55–60 a month plus tax; check the t4g.large price for your region on the EC2 pricing page.
- **Tearing down for good.** `terraform destroy` removes the server and the Elastic IP. Then delete the A record at Namecheap by hand. Closing the factory account removes anything left over.
- **Images must be arm64.** Every image the cluster pulls needs an arm64 build. nginx, Dgraph, Redpanda and Restate all have one; your own Go images get built for arm64 from stage 2.

## Out of scope for this stage

- Deploying Dgraph or the graph data to AWS (stage 1c).
- Pushing images to a registry (stage 2).
- Terraform state in S3, DNS in Terraform, backups, monitoring (stage 14), more than one server, and automatic deploys from GitHub.
