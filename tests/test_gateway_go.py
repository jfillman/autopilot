"""A-9: the Go AI gateway (gateway/), the deployed gateway. The Python package (src/autopilot) is no longer built or
deployed; it stays as the reference these tests and the generators hold the Go one to:

  - the tool registry, the baseline deny lists, the gateway database schema and the bundled agents' parsed scope are
    generated from the Python code (tools/gen_gateway_registry.py), so the two implementations cannot drift;
  - the Go module builds, vets and passes its own tests, including the replay of Clearance's golden corpus through
    the Go gateway against the real core (gateway/internal/replay) and, with a scratch Postgres, its database tests;
  - the conformance harness that ships with the Clearance release drives the Go gateway's control interface, and it
    stays off unless asked.
"""
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

import pytest

from test_conformance import _assert_green, _free_port, _harness, _keep, _wait

ROOT = Path(__file__).resolve().parents[1]
GATEWAY = ROOT / "gateway"
GO = shutil.which("go")
needs_go = pytest.mark.skipif(GO is None, reason="no Go toolchain")


def test_what_the_go_gateway_takes_from_the_python_one_is_current():
    r = subprocess.run([sys.executable, str(ROOT / "tools" / "gen_gateway_registry.py"), "--check"], capture_output=True, text=True)
    assert r.returncode == 0, ("gateway/internal/{tools,pgstate,definitions,session,runs,dispatch}'s fixtures are generated from the "
                               "Python gateway: run `python tools/gen_gateway_registry.py` and commit the result")


def test_the_registry_is_the_python_registry_in_the_python_order():
    from autopilot.engine.tiers import CORE_TOOLS
    from autopilot.hangar_tools import TOOLS
    doc = json.loads((GATEWAY / "internal" / "tools" / "registry.json").read_text())
    assert [t["name"] for t in doc["tools"]] == [t.name for t in (*CORE_TOOLS, *TOOLS)]


def test_the_go_client_of_clearance_is_the_release_the_python_client_and_the_test_core_are():
    import re
    ci = re.search(r"^  CLEARANCE_REF: (\S+)", (ROOT / ".github" / "workflows" / "test.yaml").read_text(), re.M).group(1)
    # The Python client is the release's published wheel, pinned by sha256 (releases/download/<tag>/clearance_core_client-<n>-...whl#sha256=).
    m = re.search(r"releases/download/(v[\d.]+)/clearance_core_client-([\d.]+)-py3-none-any\.whl#sha256=[0-9a-f]{64}",
                  (ROOT / "pyproject.toml").read_text())
    assert m and m.group(1) == "v" + m.group(2), "pyproject.toml must pin the release wheel (tag and file version agree) with its sha256"
    py = m.group(1)
    go = re.search(r"github.com/jfillman/clearance (v[\d.]+)", (GATEWAY / "go.mod").read_text()).group(1)
    assert ci == py == go, f"CI core {ci}, Python client {py}, Go client {go}: bump the three together"
    rel = re.search(r"^  CLEARANCE_REF: (\S+)", (ROOT / ".github" / "workflows" / "gateway-go-image.yaml").read_text(), re.M).group(1)
    assert rel == ci, f"the Go image's release workflow tests against core {rel}, test.yaml against {ci}: bump both"


def _corpus_dir() -> str | None:
    """The directory holding the release's published golden-corpus.jsonl (CLEARANCE_CORPUS_DIR)."""
    cand = os.environ.get("CLEARANCE_CORPUS_DIR")
    return cand if cand and (Path(cand) / "golden-corpus.jsonl").is_file() else None


@needs_go
def test_the_go_module_builds_vets_and_passes_its_tests():
    env = {**os.environ, "CGO_ENABLED": "1", "GOFLAGS": "-mod=readonly"}
    env["CLEARANCE_CORE_BIN"] = os.environ["AUTOPILOT_TEST_CORE_BIN"]   # the binary conftest built: the replay's cores
    src = _corpus_dir()
    if src:
        env["CLEARANCE_CORPUS_DIR"] = src
    for cmd in (["go", "vet", "./..."], ["go", "test", "-race", "-count=1", "./..."]):
        r = subprocess.run(cmd, cwd=GATEWAY, capture_output=True, text=True, env=env, timeout=900)
        assert r.returncode == 0, f"{' '.join(cmd)}\n{r.stdout[-6000:]}\n{r.stderr[-3000:]}"
    if src:
        r = subprocess.run(["go", "test", "-count=1", "-v", "-run", "TestCorpusReplaysThroughGateway", "./internal/replay"],
                           cwd=GATEWAY, capture_output=True, text=True, env=env, timeout=600)
        assert r.returncode == 0 and "--- PASS: TestCorpusReplaysThroughGateway" in r.stdout, r.stdout[-4000:]


@pytest.fixture(scope="module")
def go_binary(tmp_path_factory):
    if GO is None:
        pytest.skip("no Go toolchain")
    out = tmp_path_factory.mktemp("apgw") / "autopilot-gateway"
    r = subprocess.run([GO, "build", "-trimpath", "-o", str(out), "./cmd/autopilot-gateway"], cwd=GATEWAY,
                       capture_output=True, text=True, env={**os.environ, "CGO_ENABLED": "0"})
    assert r.returncode == 0, r.stderr
    return out


@pytest.fixture
def go_control(go_binary, tmp_path):
    port = _free_port()
    env = {**os.environ, "GATEWAY_CONFORMANCE_CONTROL": "1", "AUTOPILOT_GATEWAY_VERSION": "gateway-v0.0.0-conformance"}
    log = (tmp_path / "control.log").open("w")
    p = subprocess.Popen([str(go_binary), "conformance-control", "--listen", f"127.0.0.1:{port}"], env=env,
                         stdout=log, stderr=subprocess.STDOUT)
    url = f"http://127.0.0.1:{port}"
    try:
        _wait(url + "/conformance/v1/info")
        yield url
    finally:
        p.terminate()
        p.wait(timeout=10)
        log.close()


def test_the_go_gateway_passes_the_runtime_conformance_suite(go_control, tmp_path):
    report = tmp_path / "conformance-runtime.json"
    code, out, rep = _harness(go_control, report)
    _keep(report, "conformance-runtime-go-binary.json")
    _assert_green(code, out, rep)


@pytest.mark.skipif(not os.environ.get("AUTOPILOT_CONFORMANCE_IMAGE"),
                    reason="AUTOPILOT_CONFORMANCE_IMAGE (the released core image; CI) is not set")
def test_the_go_gateway_passes_the_runtime_suite_of_the_core_image(go_control, tmp_path):
    out_dir = tmp_path / "out"
    out_dir.mkdir()
    report = out_dir / "conformance-runtime.json"
    code, out, rep = _harness(go_control, report, image=os.environ["AUTOPILOT_CONFORMANCE_IMAGE"])
    _keep(report, "conformance-runtime-go-image.json")
    _assert_green(code, out, rep)


GO_IMAGE = os.environ.get("AUTOPILOT_GATEWAY_GO_IMAGE")   # the image gateway-go-image.yaml just built (CI); unset locally


def _docker(*args, **kw):
    return subprocess.run(["docker", *args], capture_output=True, text=True, **kw)


@pytest.fixture
def go_image_control(tmp_path):
    """The conformance control interface of the Go gateway IMAGE: the container as the cluster runs it (the distroless nonroot image,
    read-only root filesystem, every capability dropped), on the host's loopback so the harness's core can reach it."""
    port = _free_port()
    name = f"apgw-conformance-{port}"
    r = _docker("run", "-d", "--rm", "--name", name, "--network", "host", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                "-e", "GATEWAY_CONFORMANCE_CONTROL=1", "-e", "AUTOPILOT_GATEWAY_VERSION=gateway-v0.0.0-conformance", GO_IMAGE, "conformance-control", "--listen", f"127.0.0.1:{port}")
    assert r.returncode == 0, r.stderr
    url = f"http://127.0.0.1:{port}"
    try:
        _wait(url + "/conformance/v1/info")
        yield url
    finally:
        logs = _docker("logs", name)
        (tmp_path / "image.log").write_text(logs.stdout + logs.stderr)
        _docker("rm", "-f", name)


@pytest.mark.skipif(not (GO_IMAGE and os.environ.get("AUTOPILOT_CONFORMANCE_IMAGE")),
                    reason="AUTOPILOT_GATEWAY_GO_IMAGE (the image under test) and AUTOPILOT_CONFORMANCE_IMAGE (the core image) are not set; CI sets them")
def test_the_go_gateway_image_passes_the_runtime_suite_of_the_core_image(go_image_control, tmp_path):
    out_dir = tmp_path / "out"
    out_dir.mkdir()
    report = out_dir / "conformance-runtime.json"
    code, out, rep = _harness(go_image_control, report, image=os.environ["AUTOPILOT_CONFORMANCE_IMAGE"])
    _keep(report, "conformance-runtime-go-gateway-image.json")
    _assert_green(code, out, rep)


@pytest.mark.skipif(not GO_IMAGE, reason="AUTOPILOT_GATEWAY_GO_IMAGE (the image under test) is not set; CI sets it")
def test_the_go_gateway_image_is_what_the_cluster_needs():
    cfg = json.loads(_docker("image", "inspect", GO_IMAGE).stdout)[0]["Config"]
    assert cfg["User"] == "65532:65532", cfg["User"]
    assert cfg["Entrypoint"] == ["/autopilot-gateway"] and cfg["Cmd"] == ["serve"], (cfg["Entrypoint"], cfg["Cmd"])
    # no shell, no package manager: nothing to run but the binary
    assert _docker("run", "--rm", "--entrypoint", "/bin/sh", GO_IMAGE, "-c", "true").returncode != 0
    ver = _docker("run", "--rm", "--read-only", GO_IMAGE, "version")
    assert ver.returncode == 0 and ver.stdout.startswith("autopilot-gateway "), ver.stdout + ver.stderr
    # the version is the release's (the VERSION build argument, in the image's own environment), never the build's "dev"
    baked = [e.split("=", 1)[1] for e in cfg["Env"] if e.startswith("AUTOPILOT_GATEWAY_VERSION=")]
    assert baked and baked[0] != "dev" and ver.stdout.strip() == f"autopilot-gateway {baked[0]}", (baked, ver.stdout)
    # the files the Go gateway reads next to agents/ are in the image: bundled agents, the runtime catalog, Preflight's cases. The image has
    # no shell, so they are read through a throwaway copy.
    cid = _docker("create", GO_IMAGE).stdout.strip()
    try:
        for path, minimum in (("/app/agents", 5), ("/app/preflight/cases", 5), ("/app/runtime/catalog.yaml", 1)):
            cp = subprocess.run(["docker", "cp", f"{cid}:{path}", "-"], capture_output=True)
            assert cp.returncode == 0 and len(cp.stdout) > minimum, f"{path} is not in the image"
    finally:
        _docker("rm", "-f", cid)
    # `migrate` and `api` refuse a missing setting by name (they are in the image and start)
    for sub, want in (("migrate", "GATEWAY_DSN is required"), ("api", "GATEWAY_API_DSN is required")):
        r = _docker("run", "--rm", "--read-only", GO_IMAGE, sub)
        assert r.returncode == 2 and want in r.stderr, (sub, r.returncode, r.stderr)


def test_the_go_gateway_dockerfile_carries_what_the_go_gateway_reads():
    text = (GATEWAY / "Dockerfile").read_text()
    for needle in ("COPY agents/*.yaml /app/agents/", "COPY runtime/catalog.yaml /app/runtime/catalog.yaml",
                   "COPY preflight/cases/ /app/preflight/cases/", "USER 65532:65532", 'ENTRYPOINT ["/autopilot-gateway"]', "static-debian12:nonroot@sha256:"):
        assert needle in text, needle


def test_the_go_control_interface_is_off_without_the_switch_and_loopback_only(go_binary):
    env = {k: v for k, v in os.environ.items() if k != "GATEWAY_CONFORMANCE_CONTROL"}
    assert subprocess.run([str(go_binary), "conformance-control"], env=env, capture_output=True).returncode == 2
    on = {**env, "GATEWAY_CONFORMANCE_CONTROL": "true"}
    assert subprocess.run([str(go_binary), "conformance-control"], env=on, capture_output=True).returncode == 2, \
        "only the exact value 1 turns it on"
    on = {**env, "GATEWAY_CONFORMANCE_CONTROL": "1"}
    r = subprocess.run([str(go_binary), "conformance-control", "--listen", "0.0.0.0:9091"], env=on, capture_output=True, text=True)
    assert r.returncode == 2 and "loopback" in r.stderr


def test_the_go_gateway_refuses_what_it_does_not_carry_yet(go_binary):
    base = {k: v for k, v in os.environ.items() if not k.startswith(("CLEARANCE_", "AUTOPILOT_", "GATEWAY_", "GITHUB_"))}
    r = subprocess.run([str(go_binary), "api"], env=base, capture_output=True, text=True)
    assert r.returncode == 2 and "GATEWAY_API_DSN is required" in r.stderr, "A-9 S6 carries the api subcommand"
    env = {**base, "GATEWAY_DSN": "postgresql://x", "CLEARANCE_CORE_URL": "http://127.0.0.1:1", "GITHUB_PR_ENABLED": "1"}
    r = subprocess.run([str(go_binary), "serve"], env=env, capture_output=True, text=True)
    assert r.returncode == 2 and "GITHUB_PR_ENABLED" in r.stderr, "it must not start without a feature it was asked for"


def test_the_go_gateway_wants_the_settings_the_github_tools_and_the_trigger_bridge_need(go_binary):
    base = {k: v for k, v in os.environ.items() if not k.startswith(("CLEARANCE_", "AUTOPILOT_", "GATEWAY_", "GITHUB_"))}
    env = {**base, "GATEWAY_DSN": "postgresql://x", "CLEARANCE_CORE_URL": "http://127.0.0.1:1", "GITHUB_PR_ENABLED": "1",
           "AGENT_XRS_ENABLED": "0", "XR_REQUEST_ENABLED": "0"}
    r = subprocess.run([str(go_binary), "serve"], env=env, capture_output=True, text=True)
    assert r.returncode == 2 and "BROKER_URL" in r.stderr, "the Python default is a lab Service name: the Go gateway has none"
    r = subprocess.run([str(go_binary), "serve"], env={**env, "BROKER_URL": "https://broker:8080"}, capture_output=True, text=True)
    assert r.returncode == 2 and "GITHUB_OWNERS" in r.stderr, "no argument chooses the owner: the deployment names them"
    # A-9 S3 carries EVENTS_ENABLED (the event bridge): it needs glidepath-api's URL, and the RabbitMQ source is refused as the Python
    # gateway refuses it.
    env = {**base, "GATEWAY_DSN": "postgresql://x", "CLEARANCE_CORE_URL": "http://127.0.0.1:1"}
    r = subprocess.run([str(go_binary), "serve"], env={**env, "EVENTS_ENABLED": "1", "GLIDEPATH_API_URL": "http://g:8080", "EVENTS_RABBITMQ_ENABLED": "1"},
                       capture_output=True, text=True)
    assert r.returncode == 2 and "EVENTS_RABBITMQ_ENABLED" in r.stderr
    r = subprocess.run([str(go_binary), "serve"], env={**env, "EVENTS_ENABLED": "1"}, capture_output=True, text=True)
    assert r.returncode == 2 and "needs GLIDEPATH_API_URL" in r.stderr


def test_the_go_gateway_will_not_run_the_agent_xr_loader_without_being_told_where_to_read(go_binary):
    # A-9 S4: Python lists the Agent XRs of every namespace; the Go gateway reads only the namespaces it is given.
    base = {k: v for k, v in os.environ.items() if not k.startswith(("CLEARANCE_", "AUTOPILOT_", "GATEWAY_", "GITHUB_", "AGENT_", "XR_"))}
    env = {**base, "GATEWAY_DSN": "postgresql://x", "CLEARANCE_CORE_URL": "http://127.0.0.1:1", "GITHUB_PR_ENABLED": "1",
           "XR_REQUEST_ENABLED": "0", "BROKER_URL": "https://broker:8080", "GITHUB_OWNERS": "acme"}
    r = subprocess.run([str(go_binary), "serve"], env=env, capture_output=True, text=True)
    assert r.returncode == 2 and "AGENT_XRS_NAMESPACES" in r.stderr, "the loader is on with GitHub: it must be told where to read"
    r = subprocess.run([str(go_binary), "serve"], env={**env, "AGENT_XRS_NAMESPACES": "agent-r-0a1b2c"}, capture_output=True, text=True)
    assert r.returncode == 2 and "agent runs and the platform control it" in r.stderr, "a namespace a run controls may not define agents"
    r = subprocess.run([str(go_binary), "serve"], env={**env, "AGENT_XRS_NAMESPACES": "app-*"}, capture_output=True, text=True)
    assert r.returncode == 2 and "not a namespace name" in r.stderr


def test_the_definition_fixtures_carry_a_why_for_every_difference_and_the_schema_copy_is_python_s():
    doc = json.loads((GATEWAY / "internal" / "definitions" / "testdata" / "definitions.json").read_text())
    differing = [c for c in doc["cases"] if "go" in c] + [s for sc in doc["scenarios"] for s in sc["steps"] if "go" in s]
    assert len(differing) >= 30 and all(len(x.get("why", "")) >= 40 for x in differing), "every deliberate difference says why"
    assert not [c for c in doc["cases"] if "why" in c and "go" not in c], "a why without a go"
    assert (GATEWAY / "internal" / "definitions" / "agent-definition.schema.json").read_bytes() == \
        (ROOT / "src" / "autopilot" / "engine" / "schemas" / "agent-definition.schema.json").read_bytes()


def test_the_read_api_fixtures_carry_a_why_for_every_difference_and_cover_every_caller():
    doc = json.loads((GATEWAY / "internal" / "readapi" / "testdata" / "readapi.json").read_text())
    differing = [c for c in doc["cases"] if "go" in c]
    assert differing and all(len(c.get("why", "")) >= 40 for c in differing), "every deliberate difference says why"
    assert not [c for c in doc["cases"] if "why" in c and "go" not in c], "a why without a go"
    assert all(len(c.get("why", "")) >= 40 for c in doc["go_only"])
    assert {"admin", "alice", "bob", "carol", "anonymous", "bad-token", "workload", "delegate-for-bob", "delegate-for-nobody", "notifier"} <= set(doc["callers"])
    assert len(doc["cases"]) >= 800
    # one operation of the contract per route the cases drive, and the embedded contract is Python's
    contract = json.loads((GATEWAY / "internal" / "readapi" / "contract.json").read_text())
    from autopilot import read_api
    assert contract == read_api.contract()
    assert {o["operationId"] for o in contract["operations"]} == {r["operationId"] for r in read_api.ROUTES}


def test_the_go_image_workflow_publishes_only_from_main_and_pins_the_contracts():
    import re
    import yaml
    text = (ROOT / ".github" / "workflows" / "gateway-go-image.yaml").read_text()
    wf = yaml.safe_load(text)
    assert "merge-base --is-ancestor" in text and "refs/remotes/origin/main" in text
    assert "tag-on-main" in wf["jobs"]["image"]["needs"], "the push job must need the ancestor check"
    assert "tag-on-main" in wf["jobs"]["gates"]["needs"] or "tag-on-main" == wf["jobs"]["gates"]["needs"]
    for name in ("AIRFRAME_REF", "GLIDEPATH_REF"):
        assert re.search(rf"^  {name}: [0-9a-f]{{40}}$", text, re.M), f"{name} must be a full commit SHA"
