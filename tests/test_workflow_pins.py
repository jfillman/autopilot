"""The two workflows that run the suite read airframe's and glidepath's contracts at the same pinned commits.

test.yaml once checked both out at main while the vendored copies (schemas/airframe-contract.json and others) were taken
from a pinned commit, so every airframe merge that touched the contract turned autopilot's main red with no autopilot
change. Pinning both workflows to one commit makes the drift tests deterministic; a bump is a deliberate PR.
"""
import re
from pathlib import Path

import pytest

WORKFLOWS = Path(__file__).resolve().parent.parent / ".github" / "workflows"


def _ref(workflow: str, name: str) -> str:
    m = re.search(rf"^  {name}: (\S+)", (WORKFLOWS / workflow).read_text(), re.M)
    assert m, f"{workflow} does not set {name}"
    return m.group(1)


@pytest.mark.parametrize("name", ["AIRFRAME_REF", "GLIDEPATH_REF"])
def test_contract_refs_are_pinned_commits_and_agree(name):
    ci, rel = _ref("test.yaml", name), _ref("gateway-go-image.yaml", name)
    assert re.fullmatch(r"[0-9a-f]{40}", ci), f"test.yaml {name} is {ci!r}: pin a full commit SHA, not a branch"
    assert ci == rel, f"test.yaml tests against {name} {ci}, gateway-go-image.yaml against {rel}: bump both together"
