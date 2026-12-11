---
name: web-fuzz
description: "Invoke this skill to run ffuf against an authorized, in-scope web target for large-scale discovery: hidden paths/files, virtual hosts, subdomains, and parameter/value fuzzing, gated by program policy and routed through the recording proxy so every request is captured as evidence. A hit is a lead (a path/parameter that exists), not a finding until it is independently reproduced and its impact assessed."
---

# web-fuzz: ffuf-driven mass content/parameter discovery

ffuf (ffuf/ffuf, pinned **v2.1.0** at `/usr/local/bin/ffuf`) sends one request per
wordlist entry against a target URL, substituting a `FUZZ` keyword, and reports
matches by status/size/words/lines/regex. Bundled wordlists live at
`/opt/wordlists/` (`$FFUF_WORDLISTS_DIR`): `common.txt`, `api.txt`,
`subdomains.txt`, `params.txt`. Use it for **breadth over one target at a time**
— content discovery, vhost/subdomain brute force, parameter mining. Keep
`nuclei-scan` for template-based vulnerability signatures and `mass-portscan`
for network/port breadth; ffuf is the HTTP-layer, many-requests-one-host tool.

---

## Hard gates (read before running anything)

1. **Authorization & scope.** Only an in-scope host goes on the URL. ffuf can
   generate thousands of requests in seconds — before any run, confirm the
   program's rules on automated scanning and rate limits, the same way
   `nuclei-scan` requires.
2. **Production hosts get a hard rate cap, independent of noise profile.**
   Customer-facing production systems (the current engagement's `ameise.app`,
   `*.ameise.app`, `dionera.com`, `*.dionera.com`, `maklerinfo.biz`) are live
   for real customers. On these hosts:
   - `-rate` **must not exceed 10** (requests/second).
   - `-t` (worker threads) **must not exceed 10**.
   - Prefer running outside business hours when the task allows scheduling.
   - Never fuzz a host's **write** endpoints (anything that creates, submits,
     or deletes data) with a wordlist — fuzz path/param *existence* only
     (`GET`/`HEAD`), never blind-POST a wordlist at a form or API mutation
     endpoint.
   This cap applies even if `ARTEX_NOISE_PROFILE` is `aggressive` — the noise
   profile governs User-Agent/pacing *style*, not this hard ceiling.
   On a non-production target (staging/playground) explicitly in scope, the
   program's own stated limit governs instead; absent a stated limit, start
   at `-rate 20` and raise only if the program allows it.
3. **The recording proxy stays on.** ffuf honors `HTTP_PROXY`/`HTTPS_PROXY`
   from the worker environment, but pass it explicitly to be certain every
   request is traced and bindable as evidence:
   `-x "$HTTP_PROXY"` (or `$ALL_PROXY`, whichever is set — check `env` once
   per task). Do **not** pass `-x` pointing anywhere else, and do not unset
   the proxy env to "go faster" — uncaptured traffic cannot back a finding.
4. **Never fuzz destructive wordlists against write paths.** `api.txt`/
   `common.txt` are for discovering *existence*; never pair them with `-X
   POST`/`PUT`/`DELETE` against anything that is not read-only, and never use
   `-d` (a fuzzed body) against a write endpoint. Credential/login
   brute-forcing is **out of scope for this skill** — that is a program-policy
   decision on its own (see the login-lockout findings already on file for
   this engagement before ever trying it again).
5. **Dedupe and bound the run.** Always pair a wordlist with `-mc` (match
   codes) or `-fc`/`-fs` (filter codes/size) so a single noisy default page
   doesn't drown the output; always write to a file (`-o`, JSON: `-of json`)
   inside the task's working directory and ingest it — never read raw ffuf
   stdout into context for a run over a few dozen hits.
6. **Vhost/subdomain fuzzing sends the Host header to an IP you already
   scoped**, not to an arbitrary resolver — use `-u https://<in-scope-ip>/`
   with `-H "Host: FUZZ.<in-scope-root-domain>"` and `-w
   $FFUF_WORDLISTS_DIR/subdomains.txt`, and treat a hit as intel to add to
   scope (via the operator), not as an immediately probeable asset.

---

## Running ffuf (write to a file, never read it raw)

Path/file discovery, production-safe profile:

```
ffuf -u "https://<in-scope-host>/FUZZ" \
  -w /opt/wordlists/common.txt \
  -x "$HTTP_PROXY" \
  -rate 10 -t 10 \
  -mc 200,204,301,302,307,401,403 \
  -of json -o ffuf-out/paths.json
```

Parameter mining on one known endpoint (GET params only, same rate cap):

```
ffuf -u "https://<in-scope-host>/endpoint?FUZZ=1" \
  -w /opt/wordlists/params.txt \
  -x "$HTTP_PROXY" \
  -rate 10 -t 10 \
  -mc all -fc 404 \
  -of json -o ffuf-out/params.json
```

Vhost/subdomain discovery against one in-scope IP:

```
ffuf -u "https://<in-scope-ip>/" \
  -H "Host: FUZZ.<in-scope-root-domain>" \
  -w /opt/wordlists/subdomains.txt \
  -x "$HTTP_PROXY" \
  -rate 10 -t 10 \
  -fs <baseline-size-of-default-vhost-response> \
  -of json -o ffuf-out/vhosts.json
```

Always run a one-request sanity probe first (`-u ... -w <(echo onlyonce)`) to
confirm the baseline response size/status before trusting `-fc`/`-fs` filters
— a wrong baseline silently hides every real hit.

## Reading output

Each JSON result line/object carries `url`, `status`, `length`, `words`,
`lines`, `host`. Before reporting a hit as a lead:
- confirm the `host` is in scope;
- discard anything matching the measured default/soft-404 baseline
  (status 200 with a generic "not found" body is common and not a real hit);
- re-request the single most promising hits manually (curl/HTTP tool) to
  capture a clean, individually-bound evidence record rather than relying on
  the bulk ffuf run's traffic capture alone.
