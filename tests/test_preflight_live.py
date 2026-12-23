"""tools/preflight_live.py (I-127): the post-deploy Preflight pass over the bundled definitions, against a stub gateway."""
import importlib.util
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[1]
_spec = importlib.util.spec_from_file_location("preflight_live", ROOT / "tools" / "preflight_live.py")
pl = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(pl)


class Stub:
    """A gateway with one case per agent: a launch answers a session, a score is unfinished once, then the result `outcome[agent]`."""

    def __init__(self, outcome, keep_error=None):
        self.outcome, self.keep_error, self.calls, self.polls = outcome, keep_error, [], {}
        stub = self

        class H(BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def _answer(self, code, body):
                raw = json.dumps(body).encode()
                self.send_response(code)
                self.send_header("content-type", "application/json")
                self.send_header("content-length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self):
                stub.calls.append(("GET", self.path, None, dict(self.headers)))
                agent = self.path.split("agent=")[1]
                self._answer(200, {"agent": agent, "cases": [{"id": f"{agent}-case", "input": "go", "runs": 2}]})

            def do_POST(self):
                body = json.loads(self.rfile.read(int(self.headers["content-length"])))
                stub.calls.append(("POST", self.path, body, dict(self.headers)))
                if self.path.endswith("/runs"):
                    return self._answer(201, {"session": f"s-{len(stub.calls):06x}"})
                agent = body["agent"]
                stub.polls[agent] = stub.polls.get(agent, 0) + 1
                if stub.polls[agent] == 1:
                    return self._answer(200, {"agent": agent, "finished": False, "scores": []})
                passed = stub.outcome[agent]
                rec = {"fingerprint": "ab" * 32, "result": "pass" if passed else "fail", "cases": 1}
                if stub.keep_error:
                    rec["error"] = stub.keep_error
                self._answer(200, {"agent": agent, "finished": True, "passed": passed, "record": rec,
                                   "scores": [{"case": f"{agent}-case", "passed": passed, "tokens": 12000, "reasons": []}]})

        self.srv = ThreadingHTTPServer(("127.0.0.1", 0), H)
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()
        self.url = f"http://127.0.0.1:{self.srv.server_address[1]}"


@pytest.fixture
def token(tmp_path):
    f = tmp_path / "token"
    f.write_text("tok-123\n")
    return str(f)


def run(stub, token, *extra):
    return pl.main(["--gateway-url", stub.url, "--allow-http", "--token-file", token, "--on-behalf-of", "user:admin",
                    "--poll-seconds", "0", *extra])


def test_the_default_set_is_every_bundled_definition_with_cases():
    names = pl.bundled_with_cases(ROOT / "agents", ROOT / "preflight" / "cases")
    assert {"app-provisioner", "parachute", "researcher", "airframe-operator", "triage-agent", "nightly-reviewer"} <= set(names)
    assert "gate-reader" not in names  # gate-api's own definition: its PR check scores it, not the post-deploy pass
    assert all((ROOT / "agents" / f"{n}.yaml").is_file() for n in names)


def test_each_run_sends_the_bundled_file_and_the_score_is_polled_until_finished(token, capsys):
    stub = Stub({"researcher": True})
    try:
        assert run(stub, token, "--agent", "researcher", "--model-tokens", "5000") == 0
    finally:
        stub.srv.shutdown()
    launches = [c for c in stub.calls if c[1] == "/v1/agents/researcher/runs"]
    assert len(launches) == 2  # the case reads two runs
    want = yaml.safe_load((ROOT / "agents" / "researcher.yaml").read_text())
    for _, _, body, headers in launches:
        assert body == {"input": "go", "document": want, "budget": {"model_tokens": 5000}}
        assert headers["Authorization"] == "Bearer tok-123" and headers["X-Hangar-On-Behalf-Of"] == "user:admin"
    scores = [c for c in stub.calls if c[1] == "/v1/preflight/score"]
    assert len(scores) == 2 and scores[-1][2]["cases"][0]["sessions"] == ["s-000002", "s-000003"]  # the sessions the launches answered
    out = capsys.readouterr().out
    assert "PASS" in out and "tok-123" not in out


def test_a_failed_case_or_a_result_not_kept_fails_the_pass(token, capsys):
    stub = Stub({"researcher": True, "parachute": False})
    try:
        assert run(stub, token, "--agent", "researcher", "--agent", "parachute") == 1
    finally:
        stub.srv.shutdown()
    assert "| `parachute` | FAIL |" in capsys.readouterr().out
    stub = Stub({"researcher": True}, keep_error="the result could not be kept: disk full")
    try:
        assert run(stub, token, "--agent", "researcher") == 1
    finally:
        stub.srv.shutdown()
    assert "not kept" in capsys.readouterr().out


def test_usage_errors(token):
    assert pl.main(["--gateway-url", "http://gw", "--token-file", token, "--on-behalf-of", "user:a"]) == 2  # http without --allow-http
    assert pl.main(["--gateway-url", "https://gw", "--token-file", token, "--on-behalf-of", "user:a", "--agent", "no-such-agent"]) == 2


def test_a_redirect_is_not_followed_with_the_token(token):
    seen = []

    class H(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def do_GET(self):
            seen.append((self.path, self.headers.get("Authorization")))
            if self.path.startswith("/v1/"):
                self.send_response(302)
                self.send_header("Location", "/elsewhere")
                self.send_header("content-length", "0")
                self.end_headers()
                return
            self.send_response(200)
            self.end_headers()

    srv = ThreadingHTTPServer(("127.0.0.1", 0), H)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    try:
        gw = pl.Gateway(f"http://127.0.0.1:{srv.server_address[1]}", token, "user:admin", None)
        code, _ = gw.call("GET", "/v1/preflight/cases?agent=researcher")
    finally:
        srv.shutdown()
    assert code == 302 and [p for p, _ in seen] == ["/v1/preflight/cases?agent=researcher"]
