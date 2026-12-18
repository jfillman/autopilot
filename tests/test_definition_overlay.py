"""Autopilot's profile sections layered on Clearance's published agent-definition schema (agent-definition.overlay.json).

Clearance's schema (v0.72.0 on) names only the sections Clearance reads and passes any other object through. The overlay adds
glidepath and airframe and closes the profile again; it is one file, which the Go gateway embeds and Python reads through a link.
It also holds the one closed list of trigger types (overlay `triggers`), which the Go gateway reads too.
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
    # the trigger types are closed by the overlay's list, as they were before Clearance v0.73.0 opened them
    "trigger: interval missing every": "triggers/0: {'type': 'interval'} is not valid under any of the given schemas",
    "trigger: manual with an extra": "triggers/0: {'type': 'manual', 'x': 1} is not valid under any of the given schemas",
    "trigger: unknown type": "triggers/0: {'type': 'cron'} is not valid under any of the given schemas",
    "trigger: event without source": "triggers/0: {'type': 'event', 'bindingKey': 'a'} is not valid under any of the given schemas",
    "trigger: two triggers one bad": "triggers/1: {'type': 'cron'} is not valid under any of the given schemas",
}


def _cases() -> dict[str, dict]:
    return {c["name"]: c for c in json.loads(FIXTURES.read_text())["cases"]}


@pytest.mark.parametrize("name", sorted(AS_AT_V064))
def test_a_profile_section_and_a_trigger_are_checked_as_at_clearance_v064(name):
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


def _definition(triggers: list) -> dict:
    doc = yaml.safe_load(_cases()["trigger: manual"]["text"])
    doc["triggers"] = triggers
    return doc


def test_the_trigger_types_are_the_overlays_list():
    overlay = json.loads(profile.OVERLAY_PATH.read_text())
    forms = profile._schema()["properties"]["triggers"]["items"]["oneOf"]
    assert {profile._trigger_type(f) for f in forms} == set(overlay["triggers"]["types"])
    assert "answer" in overlay["triggers"]["types"]


@pytest.mark.parametrize("trigger,ok", [
    ({"type": "answer"}, True),
    ({"type": "answer", "keepFor": "7d", "maxRounds": 20}, True),
    ({"type": "answer", "maxRounds": 21}, False),
    ({"type": "answer", "keepFor": "3w"}, False),
    ({"type": "answer", "rounds": 3}, False),
    ({"type": "anwser"}, False),
    ({"type": "Answer"}, False),
    ({"type": "x-platform"}, False),
])
def test_the_python_reference_closes_the_trigger_types_as_the_gateway_does(trigger, ok):
    doc = _definition([trigger])
    if ok:
        profile.parse(doc)
    else:
        with pytest.raises(profile.DefinitionError, match="triggers/0"):
            profile.parse(doc)


def _layer(types: list, forms: list) -> dict:
    schema = json.loads(profile.SCHEMA_PATH.read_text())
    profile.with_trigger_types(schema, {"types": types, "forms": forms})
    return schema


def test_the_overlays_trigger_list_must_match_the_forms():
    overlay = json.loads(profile.OVERLAY_PATH.read_text())["triggers"]
    answer = overlay["forms"][0]
    with pytest.raises(ValueError, match="does not list: 'alert'"):
        _layer(["manual", "interval", "event", "answer"], [answer])
    with pytest.raises(ValueError, match="have no form"):
        _layer(overlay["types"], [])
    with pytest.raises(ValueError, match="already has the trigger type 'answer'"):
        _layer(overlay["types"], [answer, answer])
    with pytest.raises(ValueError, match="repeat one"):
        _layer(overlay["types"] + ["manual"], [answer])


def test_no_trigger_case_is_a_recorded_go_python_difference_on_the_trigger_form():
    doc = json.loads(FIXTURES.read_text())
    for c in doc["cases"]:
        go = c.get("go", {}).get("rejected", "")
        assert "is not valid under any of the given schemas" not in go or "triggers/" not in go, c["name"]
    assert doc["trigger_forms"] == profile._schema()["properties"]["triggers"]["items"]["oneOf"]
