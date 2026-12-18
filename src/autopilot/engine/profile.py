"""Agent definitions: durable, schema-validated, loaded from git-managed YAML."""
from __future__ import annotations

import json
import re
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import jsonschema
import yaml

from .limits import ComputeClass, Limits, Network
from .tiers import Tier

PLACEHOLDER_DIGEST = re.compile(r"@sha256:0{64}$")
SCHEMA_PATH = Path(__file__).resolve().parent / "schemas" / "agent-definition.schema.json"
# Autopilot's own profile sections (glidepath, airframe), layered on Clearance's published schema. The file is
# gateway/internal/definitions/agent-definition.overlay.json, which the Go gateway embeds; this path is a link to it.
OVERLAY_PATH = Path(__file__).resolve().parent / "schemas" / "agent-definition.overlay.json"

# Always denied, for every agent, in addition to whatever a definition adds. A definition
# can extend this list but cannot shrink it: an agent must never be able to edit the
# controls that constrain it.
#
# cicd.yaml is not here (2026-10-25): an agent may change it in a pull request, but only field by
# field, under Glidepath's own scope rules (GP-SCOPE-001/002/003, vendored from glidepath into
# src/clearance/packs/hangar/vendor/cicd_scope.py): `open` fields freely, `tighten` fields only the strict
# way, never a `human` field, a Flight environment, a check-ride step or a required test step. The Hangar
# pack's R021 runs that check on every changed cicd.yaml. The generated pipeline (.tekton/) stays denied whole.
BASELINE_DENY_PATHS: tuple[str, ...] = (
    ".tekton/**", "**/.tekton/**",
    "CODEOWNERS", "**/CODEOWNERS", ".github/**",
    "**/appproject*.yaml", "**/AppProject*.yaml",
    # D9/AF-5 release files (release.image, releaseTracking): machine-owned, written only by
    # Glidepath's deploy/release stages - see hangar/docs/autopilot/release-file-split.md.
    "release.yaml", "**/release.yaml", "*.release.yaml", "**/*.release.yaml",
)

# AF-9a: field-level equivalent of BASELINE_DENY_PATHS - these JSON pointers (and anything
# under them) can never be the field an agent's diff touches, even inside an otherwise-writable
# file, and even if a definition's own fieldDeny omits them. Same risky fields AGENTS.md already
# names by convention (extraManifests, networkPolicy, httpRoute need a human's approval) plus the
# release-owned keys, for a file that hasn't done the AF-5 split yet. These pointers are not
# file-qualified, so they also apply to a cicd.yaml now that one can be written; none of them is a
# cicd.yaml field (its top-level keys are apiVersion, kind, build, test, pipelines, deploy,
# governance, secrets, notifications, ephemeralEnvironments, api), so they never collide with
# Glidepath's scope rules there.
BASELINE_DENY_FIELDS: tuple[str, ...] = (
    "/extraManifests", "/networkPolicy", "/httpRoute",
    "/release", "/releaseTracking", "/rollout/image",
)


class DefinitionError(ValueError):
    pass


@dataclass(frozen=True)
class AgentDefinition:
    name: str
    kind: str
    identity_type: str
    service_account: str | None
    limits: Limits
    repos_allow: tuple[str, ...]
    api_allow: tuple[str, ...]
    deny_paths: tuple[str, ...]
    field_allow: tuple[str, ...]
    field_deny: tuple[str, ...]
    image: str | None
    framework: str
    sandbox: str
    sidecars: tuple[dict[str, str], ...]
    triggers: tuple[dict[str, Any], ...]
    # What a run starts with (runtime.instructions), passed in its input; None for agents that take their task from
    # whoever opens the session.
    instructions: str | None = None
    # The owning team (a Backstage group ref): its members may answer this agent's human.request (inbox.py).
    owner: str | None = None
    # The profile as written. Core reads only the fields above; a pack reads its own sections from
    # here (clearance.packs.hangar: profile.glidepath.apps, profile.airframe.apps).
    raw_profile: dict[str, Any] = field(default_factory=dict, compare=False)
    # One line: what the agent is for (required from v0.23.0).
    description: str = ""
    # The document as parsed: what the gateway publishes to the core for a bundled definition (Definitions.bundled_set).
    doc: dict[str, Any] = field(default_factory=dict, compare=False, repr=False)

    @property
    def runs_in(self) -> str:
        """Where the agent's loop runs: "cluster" when the definition names a runtime image (an AgentRun runs it,
        its model calls go through the model proxy), else "client": a person's own MCP client is the loop and
        Clearance enforces this envelope on every tool call (the model budget and instructions do not apply)."""
        return "cluster" if self.image else "client"


def with_overlay(schema: dict, overlay: dict) -> dict:
    """The definition schema with Autopilot's overlay layered on it (as the Go gateway's withOverlay does): each key of
    overlay["profile"]["properties"] is added after Clearance's sections, which must not name it already, and every other
    key of overlay["profile"] replaces Clearance's in place (additionalProperties false closes the profile again)."""
    profile = schema["properties"]["profile"]
    for key, value in overlay["profile"].items():
        if key != "properties":
            profile[key] = value
            continue
        for name, section in value.items():
            if name in profile["properties"]:
                raise ValueError(f"the definition schema already names profile.{name}; the overlay must not add it again")
            profile["properties"][name] = section
    with_trigger_types(schema, overlay["triggers"])
    return schema


def _trigger_type(form: dict) -> Any:
    """The trigger type a form names (its properties.type.const), or None for a form that takes more than one type."""
    t = form.get("properties", {}).get("type")
    return t.get("const") if isinstance(t, dict) else None


def with_trigger_types(schema: dict, triggers: dict) -> None:
    """Close the trigger types (as the Go gateway's withTriggerTypes does): triggers["types"] is the one list of the types a
    definition may name. Of Clearance's trigger forms only those whose type is a const in the list are kept (the form Clearance
    v0.73.0 on adds for a type it does not know is dropped), each of triggers["forms"] is added after them, and every type in the
    list must then have a form and every form a type in the list."""
    types = triggers["types"]
    if len(set(types)) != len(types):
        raise ValueError(f"the overlay's trigger types repeat one: {types}")
    items = schema["properties"]["triggers"]["items"]
    kept = []
    for form in items["oneOf"]:
        t = _trigger_type(form)
        if t is None:
            continue
        if t not in types:
            raise ValueError(f"the definition schema has a trigger type the overlay does not list: {t!r}; name it there or leave it out")
        kept.append(form)
    for form in triggers["forms"]:
        t = _trigger_type(form)
        if t not in types:
            raise ValueError(f"the overlay adds a trigger form of a type it does not list: {t!r}")
        if any(_trigger_type(f) == t for f in kept):
            raise ValueError(f"the definition schema already has the trigger type {t!r}; the overlay must not add it again")
        kept.append(form)
    missing = [t for t in types if not any(_trigger_type(f) == t for f in kept)]
    if missing:
        raise ValueError(f"the overlay lists trigger types that have no form: {missing}")
    items["oneOf"] = kept


def _schema() -> dict:
    """The schema a definition is validated against: Clearance's, with Autopilot's overlay."""
    return with_overlay(json.loads(SCHEMA_PATH.read_text()), json.loads(OVERLAY_PATH.read_text()))


def parse(doc: dict[str, Any]) -> AgentDefinition:
    try:
        jsonschema.validate(doc, _schema())
    except jsonschema.ValidationError as e:
        path = "/".join(str(p) for p in e.absolute_path) or "<root>"
        raise DefinitionError(f"{doc.get('name', '?')}: {path}: {e.message}") from e
    p = doc["profile"]
    lim = p["limits"]
    limits = Limits(
        tier_ceiling=Tier[p["tierCeiling"]], ttl_minutes=lim["ttlMinutes"],
        tool_calls=lim["toolCalls"], github_calls=lim["githubCalls"], open_prs=lim["openPrs"],
        model_tokens=lim["modelTokens"], children=lim["children"],
        # human.request grants human.request.get with it: an agent that may ask may read its own answers.
        tools=frozenset(p["tools"]) | ({"human.request.get"} if "human.request" in p["tools"] else set()),
        models=frozenset(p.get("models", [])),
        network=Network.parse(p.get("network", "clearance")),
        compute=ComputeClass.parse(p.get("compute", "small")),
    )
    repos = p.get("repos", {})
    extra_deny = tuple(repos.get("denyPaths", []))
    extra_field_deny = tuple(repos.get("fieldDeny", []))
    rt = doc.get("runtime", {})
    if PLACEHOLDER_DIGEST.search(rt.get("image") or ""):
        raise DefinitionError(f"{doc['name']}: runtime/image: {rt['image']} is a placeholder digest (all zeros); "
                              "name a real runtime image, or leave runtime.image out for an agent that runs in a person's client")
    return AgentDefinition(
        name=doc["name"], kind=doc["kind"], identity_type=doc["identity"]["type"],
        service_account=doc["identity"].get("serviceAccount"), limits=limits,
        repos_allow=tuple(repos.get("allow", [])),
        api_allow=tuple(p.get("apis", {}).get("allow", [])),
        deny_paths=tuple(dict.fromkeys(BASELINE_DENY_PATHS + extra_deny)),
        field_allow=tuple(repos.get("fieldAllow", [])),
        field_deny=tuple(dict.fromkeys(BASELINE_DENY_FIELDS + extra_field_deny)),
        image=rt.get("image"), framework=rt.get("framework", "generic"),
        sandbox=rt.get("sandbox", "standard"), sidecars=tuple(rt.get("sidecars", [])),
        triggers=tuple(doc.get("triggers", [{"type": "manual"}])),
        instructions=rt.get("instructions"), owner=doc.get("owner"),
        raw_profile=p, description=doc["description"], doc=doc,
    )


def load_dir(directory: str | Path) -> dict[str, AgentDefinition]:
    out: dict[str, AgentDefinition] = {}
    for f in sorted(Path(directory).glob("*.yaml")):
        d = parse(yaml.safe_load(f.read_text()))
        if d.name in out:
            raise DefinitionError(f"duplicate agent name {d.name!r} ({f.name})")
        if f.stem != d.name:
            raise DefinitionError(f"{f.name}: file name must match agent name {d.name!r}")
        out[d.name] = d
    return out
