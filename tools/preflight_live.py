#!/usr/bin/env python3
"""Score the bundled agent definitions on a deployed gateway (I-127): the post-deploy Preflight pass.

For each bundled definition (agents/<name>.yaml) that has Preflight cases, this does what Glidepath's `preflight-` PR check does for a
changed definition (docs/admin/preflight.md, "On a definition PR"):

  1. GET  /v1/preflight/cases?agent=<name>        the cases the deployed gateway carries for the agent;
  2. POST /v1/agents/<name>/runs                  once per run each case reads, with the bundled file as the candidate document
                                                  (a clamped, budgeted task: tier at most T1, no PRs, no GitHub calls);
  3. POST /v1/preflight/score                     until every run has finished.

The gateway keeps the result in its Preflight ledger (gateway_preflight_results) under the definition's fingerprint, which is the
fingerprint of the live bundled definition, so its run records carry `preflight {result: pass|fail, cases}` from then on.

Each run spends model tokens (up to --model-tokens each): run it on purpose, never on a schedule. The token is read from a file before
every request (a projected service-account token rotates) and never printed. Exit 0 when every definition passed and its result was
kept, 1 when any failed, was refused, did not finish or was not kept, 2 on a usage error.

  python tools/preflight_live.py --gateway-url https://<gateway> --token-file <file> --on-behalf-of user:<admin> [--agent NAME ...]
"""
from __future__ import annotations

import argparse
import json
import ssl
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]
ON_BEHALF_OF = "X-Hangar-On-Behalf-Of"


def bundled_with_cases(agents_dir: Path, cases_dir: Path) -> list[str]:
    """The bundled definitions some case names as its agent, sorted."""
    named = set()
    for f in sorted(cases_dir.glob("*.yaml")):
        agent = (yaml.safe_load(f.read_text()) or {}).get("agent")
        if isinstance(agent, str):
            named.add(agent)
    return sorted(n for n in named if (agents_dir / f"{n}.yaml").is_file())


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    """A redirect is answered as it came, never followed: following one would send the bearer token to wherever it points."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Gateway:
    def __init__(self, url: str, token_file: str, on_behalf_of: str, ca_file: str | None, timeout: float = 30):
        self.url, self.token_file, self.on_behalf_of, self.timeout = url.rstrip("/"), token_file, on_behalf_of, timeout
        ctx = ssl.create_default_context(cafile=ca_file) if ca_file else ssl.create_default_context()
        self.opener = urllib.request.build_opener(_NoRedirect(), urllib.request.HTTPSHandler(context=ctx))

    def call(self, method: str, path: str, body: dict | None = None) -> tuple[int, dict]:
        token = Path(self.token_file).read_text().strip()
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(self.url + path, data=data, method=method, headers={
            "Authorization": f"Bearer {token}", ON_BEHALF_OF: self.on_behalf_of, "Content-Type": "application/json"})
        try:
            with self.opener.open(req, timeout=self.timeout) as r:
                return r.status, json.loads(r.read() or b"{}")
        except urllib.error.HTTPError as e:
            try:
                return e.code, json.loads(e.read() or b"{}")
            except ValueError:
                return e.code, {}
        except (urllib.error.URLError, TimeoutError, ValueError) as e:
            return 0, {"error": str(e)}


def score_one(gw: Gateway, name: str, document: dict, model_tokens: int, max_wait: float, poll: float) -> dict:
    """One definition: launch every run of every case, then poll the score. The row the report prints."""
    code, ans = gw.call("GET", "/v1/preflight/cases?" + urllib.parse.urlencode({"agent": name}))
    if code != 200:
        return {"agent": name, "ok": False, "detail": f"listing cases: {code or 'no answer'} {ans.get('error', '')}".strip()}
    cases = ans.get("cases") or []
    if not cases:
        return {"agent": name, "ok": False, "detail": "the gateway carries no cases for it"}
    asked = []
    for c in cases:
        sessions = []
        for _ in range(int(c.get("runs") or 1)):
            code, ans = gw.call("POST", f"/v1/agents/{urllib.parse.quote(name)}/runs",
                                {"input": c.get("input"), "document": document, "budget": {"model_tokens": model_tokens}})
            if code != 201:
                return {"agent": name, "ok": False, "detail": f"case {c.get('id')}: launch refused ({code or 'no answer'}): {ans.get('error', '')}"}
            sessions.append(ans["session"])
        asked.append({"case": c["id"], "sessions": sessions})
    deadline = time.monotonic() + max_wait
    while True:
        code, ans = gw.call("POST", "/v1/preflight/score", {"agent": name, "cases": asked})
        if code != 200:
            return {"agent": name, "ok": False, "detail": f"score: {code or 'no answer'} {ans.get('error', '')}".strip()}
        if ans.get("finished"):
            break
        if time.monotonic() >= deadline:
            return {"agent": name, "ok": False, "detail": f"the runs did not finish within {int(max_wait)} s"}
        time.sleep(poll)
    rec = ans.get("record") or {}
    scores = [{"case": s.get("case"), "passed": s.get("passed"), "tokens": s.get("tokens"), "reasons": s.get("reasons") or []}
              for s in ans.get("scores") or []]
    row = {"agent": name, "passed": bool(ans.get("passed")), "scores": scores, "record": rec}
    if not rec:
        row.update(ok=False, detail="scored, but the gateway kept no result (more than one fingerprint, or no ledger)")
    elif rec.get("error"):
        row.update(ok=False, detail=f"scored, not kept: {rec['error']}")
    elif rec.get("superseded"):
        row.update(ok=False, detail=f"scored, but a later score of this definition is kept: {rec.get('result')} ({rec.get('cases')} cases)")
    else:
        row.update(ok=row["passed"], detail=f"{rec.get('result')} ({rec.get('cases')} cases), kept for fingerprint {str(rec.get('fingerprint'))[:12]}")
    return row


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--gateway-url", required=True)
    ap.add_argument("--token-file", required=True, help="a bearer token the gateway accepts from a delegate (read before every request)")
    ap.add_argument("--on-behalf-of", required=True, help="the person the runs act for: a platform admin or the agents' owner")
    ap.add_argument("--agent", action="append", default=[], help="a bundled definition to score (repeatable); default: every one with cases")
    ap.add_argument("--model-tokens", type=int, default=150000)
    ap.add_argument("--max-wait-seconds", type=float, default=720)
    ap.add_argument("--poll-seconds", type=float, default=10)
    ap.add_argument("--ca-file")
    ap.add_argument("--allow-http", action="store_true", help="allow a plain http gateway URL (the token crosses the network unencrypted)")
    ap.add_argument("--agents-dir", default=str(ROOT / "agents"))
    ap.add_argument("--cases-dir", default=str(ROOT / "preflight" / "cases"))
    a = ap.parse_args(argv)
    scheme = urllib.parse.urlparse(a.gateway_url).scheme
    if scheme != "https" and not (scheme == "http" and a.allow_http):
        print("the gateway URL must be https (or http with --allow-http)", file=sys.stderr)
        return 2
    agents_dir = Path(a.agents_dir)
    names = a.agent or bundled_with_cases(agents_dir, Path(a.cases_dir))
    if not names:
        print("no bundled definition has Preflight cases", file=sys.stderr)
        return 2
    for n in names:
        if not (agents_dir / f"{n}.yaml").is_file():
            print(f"{n}: no bundled definition agents/{n}.yaml", file=sys.stderr)
            return 2
    gw = Gateway(a.gateway_url, a.token_file, a.on_behalf_of, a.ca_file)
    rows = [score_one(gw, n, yaml.safe_load((agents_dir / f"{n}.yaml").read_text()), a.model_tokens, a.max_wait_seconds, a.poll_seconds)
            for n in names]
    print("| Definition | Result | Detail |\n|---|---|---|")
    for r in rows:
        print(f"| `{r['agent']}` | {'PASS' if r['ok'] else 'FAIL'} | {r['detail']} |")
        for s in r.get("scores", []):
            print(f"|  | `{s['case']}` {'pass' if s['passed'] else 'fail'} | {s['tokens']} tokens; {'; '.join(s['reasons'])[:300]} |")
    return 0 if all(r["ok"] for r in rows) else 1


if __name__ == "__main__":
    sys.exit(main())
