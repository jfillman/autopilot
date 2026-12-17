"""Autopilot's profile sections layered on Clearance's published agent-definition schema (agent-definition.overlay.json).

Clearance's schema (v0.72.0 on) names only the sections Clearance reads and passes any other object through. The overlay adds
glidepath and airframe and closes the profile again; it is one file, which the Go gateway embeds and Python reads through a link.
These cases are held to what the Python reference decided with Clearance v0.64.0's schema (the Go side: overlay_pin_test.go).
"""
from __future__ import annotations

import copy
import json
from pathlib import Path

import pytest
import yaml

from autopilot.engine import profile

ROOT = Path(__file__).resolve().parent.parent
FIXTURES = ROOT / "gateway" / "internal" / "definitions" / "testdata" / "definitions.json"

AS_AT_V064 = {
    "unknown field in profile": "profile: Additional properties are not allowed ('extra' was unexpected)",
    "unknown field in glidepath": "profile/glidepath: Additional properties are not allowed ('extra' was unexpected)",
    "unknown field in airframe": "profile/airframe: Additional properties are not allowed ('extra' was unexpected)",
    "glidepath.apps: uppercase": "profile/glidepath/apps/0: 'Gate' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'",
    "glidepath.apps: 64 characters": f"profile/glidepath/apps/0: '{'a' * 64}' does not match '^[a-z0-9*][a-z0-9*-]{{0,62}}$'",
    "glidepath.apps: a duplicate": "profile/glidepath/apps: ['a', 'a'] has non-unique elements",
    "glidepath.apps: empty": "profile/glidepath/apps/0: '' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'",
    "glidepath.apps: a leading dash": "profile/glidepath/apps/0: '-a' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'",
    "airframe.apps: uppercase": "profile/airframe/apps/0: 'Gate' does not match '^[a-z0-9*][a-z0-9*-]{0,62}$'",
    "airframe.proposeFlight: a string": "profile/airframe/proposeFlight: 'yes' is not of type 'boolean'",
    "airframe.proposeFlight: a number": "profile/airframe/proposeFlight: 1 is not of type 'boolean'",
}


def _cases() -> dict[str, dict]:
    return {c["name"]: c for c in json.loads(FIXTURES.read_text())["cases"]}


@pytest.mark.parametrize("name", sorted(AS_AT_V064))
def test_a_profile_section_is_checked_as_at_clearance_v064(name):
    doc = yaml.safe_load(_cases()[name]["text"])
    with pytest.raises(profile.DefinitionError) as e:
        profile.parse(doc)
    assert str(e.value) == f"gate-triage: {AS_AT_V064[name]}"


def test_the_overlay_is_the_gateways_file():
    assert profile.OVERLAY_PATH.resolve() == ROOT / "gateway" / "internal" / "definitions" / "agent-definition.overlay.json"


def test_the_layered_schema_is_clearances_with_the_profile_closed():
    base = json.loads(profile.SCHEMA_PATH.read_text())
    layered = profile._schema()
    assert "$id" in layered
    p = layered["properties"]["profile"]
    assert p["additionalProperties"] is False
    assert list(p["properties"])[-2:] == ["glidepath", "airframe"]
    assert {k: v for k, v in layered.items() if k != "properties"} == {k: v for k, v in base.items() if k != "properties"}


def test_the_overlay_may_not_add_a_section_clearance_names():
    overlay = json.loads(profile.OVERLAY_PATH.read_text())
    with pytest.raises(ValueError, match="already names profile.glidepath"):
        profile.with_overlay(profile._schema(), copy.deepcopy(overlay))
