"""Hangar's policy bundle (policy/hangar/bundle.json) and the names Hangar passes the core (policy/hangar/core-env.json),
which the Clearance core loads from configuration since v0.29.0 (R-5). The tool registry is the gateway's
(autopilot.hangar_tools): the bundle names the same tools with the same tiers and arguments, and the core-env names
the same vocabulary the gateway itself uses. The replay of Clearance's published golden corpus through the Go gateway and a
core with this bundle is gateway/internal/replay (TestCorpusReplaysThroughGateway)."""
import dataclasses
import json
from pathlib import Path


from autopilot import manifests
from autopilot.engine import dispatch, profile
from autopilot.hangar_tools import TOOLS
from coreenv import HANGAR_BUNDLE, HANGAR_CORE_ENV

BUNDLE = json.loads(HANGAR_BUNDLE.read_text())


def test_the_bundle_governs_exactly_the_gateways_hangar_tools():
    def spec(t):
        d = dataclasses.asdict(t)
        d.pop("extra")
        d["tier"] = int(t.tier)
        d["required_args"], d["receipt"] = list(t.required_args), list(t.receipt)
        return d
    assert BUNDLE["tools"] == [spec(t) for t in TOOLS]


def test_the_core_env_is_the_gateways_own_vocabulary():
    env = HANGAR_CORE_ENV
    assert env["CLEARANCE_BASELINE_DENY_PATHS"].split(",") == list(profile.BASELINE_DENY_PATHS)
    assert env["CLEARANCE_BASELINE_DENY_FIELDS"].split(",") == list(profile.BASELINE_DENY_FIELDS)
    assert env["CLEARANCE_RUN_IDENTITY_NAMESPACE"] == manifests.RUN_NAMESPACE
    assert set(env["CLEARANCE_ENV_LOWER_NAMES"].split(",")) == set(dispatch.LOWER_ENVS)
    # env_tier_of: the gateway's record `target` and the core's R012 read arguments the same way.
    spec = next(t for t in TOOLS if t.name == "glidepath.run.rerun")
    for args, want in (({"project": "x-lower"}, "lower"), ({"env": "pr-7"}, "lower"), ({"env": "agent-x"}, "lower"),
                       ({"env": "prod"}, "upper"), ({"repo": "o/gitops-x"}, "upper"), ({"repo": "o/x"}, "lower")):
        assert dispatch.env_tier_of(spec, args) == want, args
    assert env["CLEARANCE_ENV_LOWER_PREFIXES"] == "pr-,agent-" and env["CLEARANCE_ENV_LOWER_PROJECT_SUFFIXES"] == "-lower"
    assert env["CLEARANCE_ENV_UPPER_REPO_PREFIXES"] == "gitops-"
    src = (Path(__file__).resolve().parents[1] / "src" / "autopilot" / "github_pr.py").read_text()
    assert f'\\n{env["CLEARANCE_TRAILER_PREFIX"]}{{k.title()}}' in src, "the trailers the PR adapter writes"
