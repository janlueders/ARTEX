---
name: mass-portscan
description: "Invoke this skill to sweep ports and hosts at scale inside an authorized scope: wide port ranges on one host, or one port set across many in-scope hosts/CIDRs, using the worker's wrapped nmap (routed through the task egress proxy, so every probe is scope-checked, denylist-checked and audit-logged). Use it for breadth before any single-service follow-up; a reported open port is a lead for other skills (web-fuzz, nuclei-scan, manual service probing), never a finding on its own."
---

# mass-portscan: bounded, proxy-routed TCP sweeps

`/usr/local/bin/nmap` on the worker PATH is **not** stock nmap — it is
`artex-nmap`, a TCP-connect-only scanner that tunnels every probe through the
task's SOCKS5 egress proxy (`$ALL_PROXY`). That is why it exists: stock nmap
sends raw packets the sandboxed worker cannot route, so every port would read
"filtered" with no evidence trail. Because the proxy decides every
connection, this tool is inherently bounded and safe for broad sweeps:

- **Raw scan modes are refused outright** (`-sS`, `-sU`, `-sA`, `-sW`, `-sM`,
  `-sN`, `-sF`, `-sX` and anything else needing raw sockets or ICMP) — the
  worker has `cap_drop: ALL`, so these are not just discouraged, they do not
  work. Only `-sT` (connect scan, the default) runs.
- **A run is capped at 1024 probes, ~16 in flight, within a ~5 minute
  budget** — these are compiled-in limits, not flags you can raise. Split a
  sweep that would need more (e.g. all 65535 ports on 20 hosts) into several
  intent-scoped runs instead of trying to force one giant pass.
- Every probe gets the proxy's refusal (closed/filtered/unreachable/
  out-of-scope) back as one result class, **"inconclusive"** — this tool
  cannot distinguish "closed" from "out of scope" from "network down", by
  design, so it cannot be used to map a network beyond the task's own scope.

---

## Hard gates

1. **Authorization & scope.** Every host/CIDR passed to this tool must
   already be in the task's authorized scope (the proxy enforces this
   server-side regardless, but don't spend probes on hosts you know are
   out — each one is a wasted, logged refusal against the 1024-probe cap).
2. **Production hosts get a conservative rate**, independent of
   `ARTEX_NOISE_PROFILE`: `--max-rate` **at or below 50** against
   `ameise.app`/`dionera.com`/`maklerinfo.biz` and their subdomains/IPs.
   Prefer scanning the documented/likely port set (web, the known IdP ports,
   SSH if in scope) over a blind full 1–65535 sweep of a production host;
   reserve a full-range sweep for a host where the program has confirmed
   breadth scanning is acceptable, or for the non-production playground/
   staging hosts explicitly in scope.
3. **Budget the sweep deliberately.** With the 1024-probe ceiling: scanning
   the top 1000 ports (`--top-ports 1000`, the default) uses almost the
   whole budget on **one host**. For many hosts, narrow the port list
   instead (e.g. `-p 80,443,22,8443,8080` across a host list) so the budget
   covers breadth across hosts rather than depth on one.
4. **Always write output** (`-oN`/`-oX` to a file in the task's working
   directory) and ingest it — don't paste a large result table into context.
5. **One intent = one named sweep** against a host, a small host list, or a
   CIDR you already confirmed is in scope — not an open-ended "scan
   everything" loop across the whole engagement in one call.

---

## Running it

Top-ports sweep of one host, production-safe:

```
nmap -sT -Pn -n --top-ports 1000 --max-rate 50 --max-retries 1 \
  -oN portscan-out/host1.nmap <in-scope-host-or-ip>
```

Narrow port set across several in-scope hosts (breadth over depth):

```
nmap -sT -Pn -n -p 22,80,443,8080,8443 --max-rate 50 \
  -oN portscan-out/sweep.nmap \
  host1.example.com host2.example.com 203.0.113.10
```

A CIDR already confirmed in scope (counts every live host's probes against
the same 1024-probe/5-minute budget — keep it small, or split it):

```
nmap -sT -Pn -n -p 443 --max-rate 50 \
  -oN portscan-out/cidr.nmap 203.0.113.0/28
```

`--unprivileged` is accepted but has no effect (the connect scan never needed
raw-socket privilege here); pass it only if a script you're reusing already
sets it. `-6` works for in-scope IPv6 targets the same way.

## Reading output

- `open` = the proxy completed the TCP handshake: a real, in-scope open port.
- `inconclusive` = refused by the proxy for *any* reason (closed, filtered,
  unreachable, denylisted, or just not yet probed if the budget ran out) —
  never report this as "closed", and never treat a long inconclusive list as
  evidence a host is down or filtered end-to-end.
- Feed every `open` port into the matching follow-up skill: 80/443 → the
  HTTP/web skills (`web-fuzz`, `nuclei-scan`, manual probing); anything else
  → a targeted single-service probe, never another broad sweep on the same
  host without a new reason.
