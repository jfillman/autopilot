"""cicd.yaml field scope (policy R021): Glidepath's GP-SCOPE rules on an agent's pull request.

Mirrors glidepath's tools/test_glidepath_validate.py `Scope` cases, but through the real call path (Gateway.call ->
the Clearance core running Hangar's policy bundle -> backend), so an allowed change reaches the git backend and a
denied one never does. The scope rules are not vendored anywhere: the core's bundle loader reads them from
glidepath-api's GET /v1/contract at start (here the contractsrv stand-in, serving glidepath's contract), so a
Glidepath contract change needs no Clearance release.
"""
import copy
import hashlib
import json
import os
from pathlib import Path

import pytest
import yaml

from autopilot import airframe_plan as ap
import contractsrv
from coreenv import CoreProcess, core_decide, merge_patch, scope_problems, whole_file

ROOT = Path(__file__).resolve().parents[1]

# glidepath's Scope BASE, verbatim
BASE = yaml.safe_load("""
apiVersion: platform/v1
kind: PipelineConfig
build: {agent: nodejs-20, cache: {enabled: false, size: small}}
deploy:
  environments:
    - {name: dev, tier: ground}
    - {name: int, tier: ground}
    - {name: prod, tier: flight, cluster: hangar-prod, production: true}
governance: {sast: true, imageScan: true, policyCheck: true, sbom: false, githubMerge: {mode: merger, requiredApprovals: 1}}
secrets: [{name: NPM_TOKEN, key: npm-token}]
pipelines:
  ci:
    trigger: {source: git, event: push, branch: main}
    steps:
      - {stage: build}
      - {stage: deploy, env: dev}
      - {stage: test, env: dev}
      - {stage: test, env: dev, role: check-ride}
      - {stage: release, env: prod}
      - {stage: gitops-image-bump, gitopsRepo: gitops-x, manifestPath: a/b.yaml}
""")

PR = {"repo": "jfillman/flight-api", "branch": "agent/t-1", "title": "cicd change"}


# ---- the scope is read live from glidepath-api ----------------------------------------------
def test_the_core_read_the_scope_from_glidepath_api_with_a_token(test_core, contract_server):
    """The bundle loader fetched GET /v1/contract with the core's token at start, and every decision names it."""
    assert ("/v1/contract", f"Bearer {contractsrv.TOKEN}") in contract_server.hits
    contract = json.loads(contract_server.body)
    pol = core_decide("catalog.read", {"query": "x"})["context"]["policy"]
    assert pol["bundle"] == "clearance-core+hangar"
    [hangar] = pol["bundles"]
    assert hangar["name"] == "hangar" and [s["name"] for s in hangar["sources"]] == ["glidepath"]
    src = hangar["sources"][0]
    assert src["version"] == contract["contractVersion"]
    assert src["digest"] == hashlib.sha256(contract_server.body).hexdigest()


def test_a_glidepath_scope_change_reaches_decisions_with_no_clearance_release():
    """A scope rule Glidepath adds to its contract (here: /build/agent becomes human-only) is enforced by a core that
    starts against it, with the same Clearance binary and the same bundle."""
    contract = json.loads(contractsrv.contract_path().read_text())
    contract["scope"]["rules"].insert(0, {"pattern": "/build/agent", "agentScope": "human", "why": "test: a new rule"})
    srv = contractsrv.ContractServer(json.dumps(contract).encode())
    core = CoreProcess(Path(os.environ["AUTOPILOT_TEST_CORE_BIN"]), env={"CLEARANCE_BUNDLE_SOURCES": json.dumps(
        {"glidepath": {"url": srv.url, "tokenFile": os.environ["AUTOPILOT_TEST_CONTRACT_TOKEN_FILE"]}})}).start()
    try:
        files = [{"path": "cicd.yaml", "before": yaml.safe_dump(BASE),
                  "content": yaml.safe_dump(edit(lambda d: d["build"].update(agent="nodejs-22")))}]
        args = {"repo": "jfillman/x", "branch": "b", "title": "t", "files": files}
        assert core_decide("repo.pr.open", args)["decision"] is True        # today's contract: an open field
        old = os.environ["AUTOPILOT_TEST_CORE_URL"]
        os.environ["AUTOPILOT_TEST_CORE_URL"] = core.url
        try:
            d = core_decide("repo.pr.open", args)
        finally:
            os.environ["AUTOPILOT_TEST_CORE_URL"] = old
        assert d["decision"] is False and d["context"]["rule"] == "GP-SCOPE-001" and d["context"]["hint"] == "test: a new rule"
    finally:
        core.stop()
        srv.stop()


def test_a_contract_version_the_bundle_is_not_written_for_stops_the_core():
    contract = json.loads(contractsrv.contract_path().read_text())
    contract["contractVersion"] = 99
    srv = contractsrv.ContractServer(json.dumps(contract).encode())
    try:
        with pytest.raises(RuntimeError, match="did not start"):
            CoreProcess(Path(os.environ["AUTOPILOT_TEST_CORE_BIN"]), env={"CLEARANCE_BUNDLE_SOURCES": json.dumps(
                {"glidepath": {"url": srv.url, "tokenFile": os.environ["AUTOPILOT_TEST_CONTRACT_TOKEN_FILE"]}})}).start()
    finally:
        srv.stop()


def test_the_fixture_contract_is_glidepaths():
    """tests/fixtures/glidepath-contract.json stands in when there is no glidepath checkout; CI compares it."""
    src = Path(os.environ.get("HANGAR_TECH", "/nonexistent")) / "glidepath" / "contract" / "glidepath-contract.json"
    if not src.exists():
        pytest.skip("no glidepath checkout under HANGAR_TECH (CI clones it)")
    fixture, live = json.loads(contractsrv.FIXTURE.read_text()), json.loads(src.read_text())
    # The bundle reads the scope section; a stale copy of it would test the bundle against rules glidepath no longer has.
    assert fixture["contractVersion"] == live["contractVersion"]
    assert fixture["scope"] == live["scope"]


# ---- through the gateway --------------------------------------------------------------------
def open_(gw):
    r = gw.open_session("alice", "coding-agent", None)
    assert r.ok, r.as_dict()
    return r.data["session"]


def call(gw, files):
    return gw.call("alice", open_(gw), "repo.pr.open", {**PR, "files": files})


def edit(fn):
    doc = copy.deepcopy(BASE)
    fn(doc)
    return doc


def pr_cicd(gw, fn, path="cicd.yaml"):
    return call(gw, [{"path": path, "before": yaml.safe_dump(BASE), "content": yaml.safe_dump(edit(fn))}])


def rules_of(r):
    return sorted({p["rule"] for p in r.decision.get("problems", [])})


@pytest.mark.parametrize("fn", [
    lambda d: d["build"]["cache"].update(enabled=True, size="large"),                          # open field
    lambda d: d["deploy"]["environments"].insert(2, {"name": "qa", "tier": "ground"}),          # ground env added
    lambda d: d["deploy"]["environments"].reverse(),                                            # reorder is not a change
    lambda d: d["pipelines"]["ci"]["steps"].insert(1, {"stage": "test", "env": "dev", "testName": "smoke"}),
    lambda d: d["governance"].update(sbom=True),                                                # gate turned on
    lambda d: d["governance"]["githubMerge"].update(mode="strict", requiredApprovals=2),       # tightened
], ids=["open-field", "ground-env", "env-reorder", "step-insert", "gate-on", "merge-tightened"])
def test_allowed_cicd_change_reaches_the_backend(gw, backends, fn):
    r = pr_cicd(gw, fn)
    assert r.ok, r.as_dict()
    assert backends.git.names() == ["git.open_pr"]


@pytest.mark.parametrize("fn,rule", [
    (lambda d: d["governance"].update(sast=False), "GP-SCOPE-002"),
    (lambda d: d["governance"].pop("imageScan"), "GP-SCOPE-002"),
    (lambda d: d["governance"]["githubMerge"].update(mode=""), "GP-SCOPE-002"),
    (lambda d: d["governance"]["githubMerge"].update(requiredApprovals=0), "GP-SCOPE-002"),
    (lambda d: d["secrets"].append({"name": "AWS", "key": "aws"}), "GP-SCOPE-001"),
    (lambda d: d["governance"].update(allowedCommitSigners=["agent@x"]), "GP-SCOPE-001"),
    (lambda d: d["pipelines"]["ci"]["steps"][5].update(gitopsRepo="gitops-evil"), "GP-SCOPE-001"),
    (lambda d: d["deploy"]["environments"].append({"name": "staging", "tier": "flight"}), "GP-SCOPE-003"),
    (lambda d: d["deploy"]["environments"][1].update(tier="flight"), "GP-SCOPE-003"),
    (lambda d: d["pipelines"]["ci"]["steps"].pop(3), "GP-SCOPE-002"),                          # check ride removed
    (lambda d: d["pipelines"]["ci"]["steps"][2].update(required=False), "GP-SCOPE-002"),       # test made optional
], ids=["sast-off", "imagescan-removed", "merge-mode-loosened", "approvals-lowered", "secrets", "signers",
        "gitops-repo", "flight-env-added", "tier-changed", "check-ride-removed", "test-optional"])
def test_denied_cicd_change_carries_the_gp_scope_rule_and_hint(gw, backends, fn, rule):
    r = pr_cicd(gw, fn)
    assert not r.ok
    assert r.decision["rule"] == rule and r.decision["name"] == "cicd-scope"
    assert rules_of(r) == [rule]
    assert r.decision["hint"] and r.decision["hint"] == r.decision["problems"][0]["hint"]
    assert backends.git.calls == []
    last = gw.core.records[-1]
    assert last["decision"] == "deny" and last["rule"] == rule


# ---- Glidepath's `propose` class (contract 2): a Flight change is a proposal for a person to merge --------------
# repo.pr.open cannot mark its PR for a person, so a propose field (a new Flight environment's cluster and production) and a
# Flight environment are refused on it, naming the tools that can (glidepath.cicd.propose, airframe.apply).
NEW_FLIGHT = {"name": "staging", "tier": "flight", "cluster": "hangar-prod"}


def test_the_core_read_contract_two_with_the_propose_rules(test_core, contract_server):
    contract = json.loads(contract_server.body)
    assert contract["contractVersion"] == 2
    propose = {r["pattern"]: r.get("proposeOn") for r in contract["scope"]["rules"] if r["agentScope"] == "propose"}
    assert propose == {"/deploy/environments/*/cluster": ["added"], "/deploy/environments/*/production": ["added"]}


def test_a_new_flight_environment_is_a_proposal_repo_pr_open_cannot_carry(gw, backends):
    r = pr_cicd(gw, lambda d: d["deploy"]["environments"].append(dict(NEW_FLIGHT)))
    assert not r.ok and r.decision["name"] == "cicd-scope"
    assert rules_of(r) == ["GP-SCOPE-003", "GP-SCOPE-004"]
    assert r.decision["rule"] in ("GP-SCOPE-003", "GP-SCOPE-004")
    hints = " ".join(p["hint"] for p in r.decision["problems"])
    assert "glidepath.cicd.propose" in hints and "airframe.apply" in hints
    assert any("a propose field, which needs a person to merge" in p["message"] for p in r.decision["problems"])
    assert backends.git.calls == []


def test_a_new_production_flight_environment_is_a_proposal_too(gw, backends):
    r = pr_cicd(gw, lambda d: d["deploy"]["environments"].append({**NEW_FLIGHT, "name": "prod2", "production": True}))
    assert rules_of(r) == ["GP-SCOPE-003", "GP-SCOPE-004"]
    assert {p["pointer"] for p in r.decision["problems"] if p["rule"] == "GP-SCOPE-004"} == {
        "/deploy/environments/prod2/cluster", "/deploy/environments/prod2/production"}


def test_changing_an_existing_environments_cluster_stays_human(gw, backends):
    """proposeOn: [added]: the same field on an environment that exists reads human, not propose."""
    r = pr_cicd(gw, lambda d: d["deploy"]["environments"][2].update(cluster="somewhere-else"))
    assert rules_of(r) == ["GP-SCOPE-001", "GP-SCOPE-003"]
    r = pr_cicd(gw, lambda d: d["deploy"]["environments"][2].update(production=False))
    assert "GP-SCOPE-001" in rules_of(r) and "GP-SCOPE-004" not in rules_of(r)


def test_secrets_and_the_cloud_blocks_are_not_made_proposable(gw, backends):
    r = pr_cicd(gw, lambda d: d["deploy"]["environments"].append({**NEW_FLIGHT, "ecs": {"cluster": "c", "service": "s"}}))
    assert "GP-SCOPE-001" in rules_of(r), "a cloud block stays human even on a new Flight environment"
    r = pr_cicd(gw, lambda d: d["secrets"].append({"name": "AWS", "key": "aws"}))
    assert rules_of(r) == ["GP-SCOPE-001"]


def test_a_nested_cicd_yaml_is_scoped_too(gw):
    r = pr_cicd(gw, lambda d: d["governance"].update(sast=False), path="apps/x/cicd.yaml")
    assert r.decision["rule"] == "GP-SCOPE-002"
    assert r.decision["problems"][0]["message"].startswith("apps/x/cicd.yaml: ")


def test_every_problem_is_returned_not_just_the_first(gw):
    r = pr_cicd(gw, lambda d: (d["governance"].update(sast=False), d["secrets"].clear()))
    assert rules_of(r) == ["GP-SCOPE-001", "GP-SCOPE-002"]


def test_a_new_cicd_yaml_is_a_human_change(gw):
    # An empty `before`: a new file. Every field is added, and apiVersion/kind/secrets are human fields.
    r = call(gw, [{"path": "cicd.yaml", "before": "", "content": yaml.safe_dump(BASE)}])
    assert r.decision["rule"] == "GP-SCOPE-001"
    # Leaving `before` out never lets more through than sending it: the core (v0.80.0 on) cannot compare the file and refuses it.
    r = call(gw, [{"path": "cicd.yaml", "content": yaml.safe_dump(BASE)}])
    assert not r.ok and r.decision["rule"] == "R020"


# Text that does not parse cannot be compared with the agent's denied fields, which the core (v0.80.0 on) asks first (R020).
@pytest.mark.parametrize("content,rule", [("a: [b", "R020"), ("just a string", "GP-SCOPE-001"), ("- a list", "GP-SCOPE-001")])
def test_a_cicd_yaml_that_is_not_a_mapping_fails_closed(gw, content, rule):
    r = call(gw, [{"path": "cicd.yaml", "before": yaml.safe_dump(BASE), "content": content}])
    assert not r.ok and r.decision["rule"] == rule


def test_a_merge_patch_is_refused_and_its_result_is_what_is_checked(gw, backends):
    """The core (v0.80.0 on) takes a file's whole new content and no `op`, so an agent applies a patch before it sends the file."""
    before, patch = yaml.safe_dump(BASE), {"build": {"cache": {"enabled": True}}}
    op = {"path": "cicd.yaml", "op": "merge-patch", "before": before, "content": patch}
    assert not call(gw, [op]).ok and backends.git.calls == []
    assert [p["rule"] for p in scope_problems([op])] == ["GP-SCOPE-001"]
    ok = call(gw, [whole_file("cicd.yaml", BASE, patch)])
    assert ok.ok, ok.as_dict()
    # null deletes in a merge patch: removing a tighten-only gate falls back to its loose default
    bad = call(gw, [whole_file("cicd.yaml", BASE, {"governance": {"sast": None}})])
    assert bad.decision["rule"] == "GP-SCOPE-002"


def test_tekton_is_still_denied_whole_by_path(gw, backends):
    r = call(gw, [{"path": ".tekton/pr.yaml", "content": "x"},
                  {"path": "cicd.yaml", "before": yaml.safe_dump(BASE), "content": yaml.safe_dump(BASE)}])
    assert r.decision["rule"] == "R015"
    assert backends.git.calls == []


def test_an_unchanged_cicd_yaml_alongside_other_files_is_allowed(gw):
    r = call(gw, [{"path": "charts/values.yaml", "before": "", "content": "x"},
                  {"path": "cicd.yaml", "before": yaml.safe_dump(BASE), "content": yaml.safe_dump(BASE)}])
    assert r.ok, r.as_dict()


def test_merge_patch_rfc7386():
    assert merge_patch({"a": {"b": 1, "c": 2}, "l": [1]}, {"a": {"b": None, "d": 3}, "l": [2]}) == \
        {"a": {"c": 2, "d": 3}, "l": [2]}


# ---- the planner's app-repo step (the gap the Autopilot design recorded) ---------------------
SCAFFOLD_CICD = yaml.safe_load("""
apiVersion: platform/v1
kind: PipelineConfig
build: {agent: python-3.12, unitTest: {enabled: false}}
pipelines:
  ci:
    trigger: {source: git, event: push, branch: main}
    steps: [{stage: build}, {stage: deploy, env: dev}]
deploy:
  environments: [{name: dev, tier: ground}]
  strategy: rollout
""")
REG = ap.Registry("kind-dev", ("kind-prod",), "gitops-cluster-dev-tenants")
SPEC = {"apiVersion": "airframe/v1", "kind": "AppSpec", "app": "parachute", "stack": "python",
        "description": "Parachute service", "environments": {"ground": ["dev", "test"], "flight": []}}


def planner_cicd_file(spec, base):
    fc = next(f for f in ap.plan(spec, REG, base_cicd=base).step("app-repo").files if f.path == "cicd.yaml")
    assert fc.op == "merge-patch"
    return whole_file(fc.path, base, fc.content)


def planner_call(gw, spec, base):
    return gw.call("alice", open_(gw), "repo.pr.open",
                   {"repo": "jfillman/parachute", "branch": "agent/plan", "title": "plan",
                    "files": [planner_cicd_file(spec, base)]})


def test_planner_app_repo_cicd_patch_with_ground_envs_is_allowed(gw, backends):
    r = planner_call(gw, SPEC, SCAFFOLD_CICD)
    assert r.ok, r.as_dict()
    assert backends.git.names() == ["git.open_pr"]


def test_planner_cicd_patch_keeps_a_check_ride_already_in_the_file(gw):
    # patch_cicd used to rewrite pipelines.ci.steps whole, so a check ride already in the file was lost (GP-SCOPE-002).
    base = copy.deepcopy(SCAFFOLD_CICD)
    base["pipelines"]["ci"]["steps"].append({"stage": "test", "env": "dev", "role": "check-ride"})
    r = planner_call(gw, SPEC, base)
    assert r.ok, r.as_dict()
    steps = yaml.safe_load(planner_cicd_file(SPEC, base)["content"])["pipelines"]["ci"]["steps"]
    assert {"stage": "test", "env": "dev", "role": "check-ride"} in steps


def test_planner_puts_flight_envs_in_a_human_step_not_the_agents(gw):
    # It used to write Flight environments into the agent's patch (GP-SCOPE-003). Now the agent's half passes and the
    # human-merge half is exactly what R021 would refuse an agent.
    spec = {**SPEC, "environments": {"ground": ["dev", "test"], "flight": [{"name": "staging", "cluster": "kind-prod"}]}}
    assert planner_call(gw, spec, SCAFFOLD_CICD).ok
    human = ap.plan(spec, REG, base_cicd=SCAFFOLD_CICD).step("cicd-flight")
    assert human.gate == "human-merge"
    f = human.files[0]
    r = gw.call("alice", open_(gw), "repo.pr.open", {"repo": "jfillman/parachute", "branch": "agent/plan", "title": "plan",
                                                     "files": [whole_file(f.path, f.before, f.content)]})
    assert not r.ok and "GP-SCOPE-003" in rules_of(r)
