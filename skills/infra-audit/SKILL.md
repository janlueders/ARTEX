---
name: infra-audit
description: "Invoke this skill to audit infrastructure-level targets the task is authorized against: container images, Dockerfiles/Compose/Kubernetes manifests/Terraform (IaC), a filesystem checkout, a git repository, or (only with the operator's explicit network grant) a live Kubernetes cluster's workloads/RBAC/images. Runs trivy (installed in the image) in its read-only scanning modes — this is a configuration/vulnerability audit tool, not an exploitation tool, and never changes anything it scans."
---

# infra-audit: configuration and dependency scanning with trivy

trivy (aquasecurity/trivy, pinned **v0.77.0** at `/usr/local/bin/trivy`) scans
for known CVEs (OS packages, language dependencies), IaC misconfigurations
(Dockerfile, Kubernetes, Terraform, CloudFormation, Helm), exposed secrets in
files, and SBOM generation. Everything it does is **read-only inspection**:
it never modifies, exploits, or sends traffic that could disrupt the thing it
scans (`trivy k8s`/`trivy image` on a live cluster/registry only *reads*
manifests, images and API objects). Use this skill for the infrastructure/
cloud-configuration side of the engagement; `mass-portscan` and `web-fuzz`
remain the tools for live network/application-layer breadth.

---

## Hard gates

1. **Authorization & scope.** A filesystem path, git repo, or container
   image you already have (built locally, pulled from an in-scope registry,
   or checked out from an in-scope repository) is always fine to scan — it
   never touches the network. Scanning a **live Kubernetes cluster**
   (`trivy k8s`) or a **remote registry/image you don't already have**
   (`trivy image <remote-ref>`) requires the operator to have explicitly
   granted this task's egress scope to that cluster API endpoint or registry
   host — the worker's network is isolated per task by default, so without
   that grant these subcommands simply cannot reach anything out of scope.
2. **This is an audit, not a pentest primitive.** A trivy finding (a CVE on
   an installed package, a misconfigured `securityContext`, a world-readable
   secret) is a lead: confirm the component/version is actually in the
   running system before reporting it as a finding, and never chain a trivy
   result straight into an exploitation attempt under this skill — hand it
   to the appropriate follow-up skill (or a manual, explicitly-scoped step).
3. **No cluster-mutating flags.** Never pass trivy any subcommand or flag
   that would create/patch/delete a cluster resource; trivy's own `k8s`
   subcommand is scan-only by design, but double-check any wrapper script
   before running it against a live cluster.
4. **Write output, ingest, don't paste.** `-f json -o <file>` into the
   task's working directory for anything beyond a one-line summary; a full
   image scan can produce thousands of CVE rows.
5. **Respect the program's rate expectations on a live cluster scan** the
   same way as any other live-target action: `trivy k8s` issues many
   Kubernetes API list/get calls — on a shared or production cluster, scope
   it to one namespace at a time (`--namespace <ns>`) rather than
   cluster-wide, unless the operator says otherwise.

---

## Running it

Container image (local or an in-scope pulled image — no network needed if
already pulled):

```
trivy image --scanners vuln,secret,misconfig -f json \
  -o infra-out/image.json <image-ref>
```

A Dockerfile / Compose / Kubernetes manifest / Terraform checkout (pure
filesystem read, no network):

```
trivy config -f json -o infra-out/iac.json /path/to/checkout
```

A filesystem tree for dependency CVEs + exposed secrets (pure filesystem
read):

```
trivy fs --scanners vuln,secret -f json -o infra-out/fs.json /path/to/checkout
```

A git repository already reachable in scope (clones read-only, no write):

```
trivy repo -f json -o infra-out/repo.json <in-scope-git-url>
```

A live cluster, **only after the operator has granted network scope to its
API endpoint**, one namespace at a time:

```
trivy k8s --report summary --namespace <in-scope-namespace> \
  -f json -o infra-out/k8s.json
```

## Reading output

- `Vulnerabilities[].Severity` — triage CRITICAL/HIGH first; a CVE on a
  package that is present but never reachable from an attacker-controlled
  input is still worth recording, but note the reachability caveat rather
  than inflating severity.
- `Misconfigurations[].ID`/`Message` — an IaC finding (e.g. a container
  running as root, a missing `readOnlyRootFilesystem`, an open security
  group in a Terraform plan) is evidence of *configuration risk*, not a
  demonstrated exploit; phrase it that way in the report.
- `Secrets[].Match` — treat any hit as sensitive immediately: do not echo
  the matched secret value into chat or an unprotected report; reference it
  by file/line and rotate/notify instead of quoting it.
