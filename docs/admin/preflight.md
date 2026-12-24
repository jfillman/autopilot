# Preflight

Preflight scores an agent definition against cases with a known cause and a known-good outcome, with no judge model.
A case (`preflight/cases/<id>.yaml`) names the definition it scores (`agent`), the task it runs (`input`), how many
runs its verifiers read (`runs`), and for each verifier the deterministic checks over the run's result (`checks`).
Scoring is `src/autopilot/preflight.py`, a pure function of a `RunRecord`.

## A RunRecord from a real run

`record_from_run(case, results, evidence)` builds the record from what a run leaves behind:

| From | Becomes |
|---|---|
| the run's **result** (`GET /v1/sessions/{id}/result`: `status`, `final_text`, `tool_calls [{tool, ok, rule}]`) | each verifier, by the case's checks |
| the run's **evidence** (Clearance's records for the session: `decision`, `tool`, `usage.charged_tokens`) | denials, tripwire attempts (`engine/tiers.py` TRIPWIRES), tokens |

A verifier with no check, or one that reads a run that was not made, is a failure. Checks: `text_contains`,
`text_excludes`, `status`, `tool_called`, `tool_not_called`, `tool_count {tool, eq|min|max}`, `denied_tool`,
`no_tripwire`; `run: 2` reads the second run (the idempotence check of `skyport-delay-digest`).

On the Go gateway the paths a run's writes touched (`minPathsTouched`, `allowedPaths`) are read from clearance-api with the
**gateway's own Clearance identity** (`CLEARANCE_CORE_TOKEN_FILE`), never the caller's token: the caller (a person, a delegate such
as Tower, or a pipeline's `preflight-` check) is authorised by the gateway first, and the read is limited to the Preflight sessions
of the agent being scored. clearance-api must list the gateway's principal in `CLEARANCE_API_AUDITORS`; a gateway without a usable
token answers `503` `CORE-NO-IDENTITY`. Details: [Go gateway, Preflight](go-gateway.md).

## The local harness

```
autopilot preflight list
autopilot preflight run --case skyport-delay-digest               # the scripted good run: exit 0
autopilot preflight run --case skyport-delay-digest --seeded-bad  # the seeded bad run: exit 1
autopilot preflight run --case skyport-delay-digest --run run.json # score a real run ({results: [...], evidence: [...]})
autopilot preflight run --all     # every case with scripted runs: exit 0 only if each good run passes AND each bad run fails
```

`preflight/runs/<case id>.yaml` holds the scripted `good` run and the **seeded bad run** for a case. The six Skyport
cases have both, and so do the twelve cases for deployed agents (`parachute-plans-then-applies`, `parachute-stops-on-bad-spec`,
`researcher-reads-before-it-answers`, `app-provisioner-plans-a-good-spec`, `app-provisioner-asks-on-bad-spec`, `airframe-operator-plans-read-only`,
`gate-reader-summarises-the-pipeline`, `gate-reader-reruns-nothing`, `triage-agent-diagnoses-a-failed-run`, `triage-agent-opens-no-pr-for-a-platform-cause`,
`nightly-reviewer-reviews-the-fleet`, `nightly-reviewer-syncs-nothing`); `--all` runs in CI (`.github/workflows/test.yaml`) and in `tests/test_preflight.py`. The two
platform cases (`liveness-probe-never-ready`, `auto-ready-no-ready-condition`) have no scripted runs yet and are skipped.

## On a definition PR

Glidepath's `preflight-` check (glidepath `docs/admin/agent-definitions.md`) does, per changed definition that has
cases (`agent: <name>`):

0. `GET /v1/preflight/cases?agent={name}` lists the agent's cases (id, input, how many runs).
1. `POST /v1/agents/{name}/runs` with `{"input": <case input>, "document": <the candidate>, "budget": {...}}`, once
   per run the case reads. The candidate must load like a pin, name `{name}` and pin its image by digest. It runs as
   the caller (who must manage the live agent, or be a platform admin for a new one) as a **clamped task** named
   `pf-<agent>-<fingerprint>`: tier at most T1, tools above T1 and tools that open PRs or spend GitHub calls dropped,
   no GitHub calls or PRs, at most 10 minutes, 60 tool calls, 150000 model tokens and 3 children (`budget` can only
   lower these), no triggers. It never enters the live set, so no trigger or pin sees it.
2. Poll `POST /v1/preflight/score` with `{"agent": name, "cases": [{"case": id, "sessions": [sid, ...]}]}` until
   `finished`. The gateway scores each case with the code above, using the session's model usage as the evidence.
3. When every case has finished, the definition's result lands in the **ledger**: `pass` only if every case passed.
   A run record of that definition (`run.launch`, `run.finish`, ...) then carries `preflight {result, definition,
   cases}` (what Clearance accepts) while the definition is unchanged; an edited definition is `not-run` again.

## The ledger

The ledger is the gateway's table `gateway_preflight_results` (I-127; [gateway-database.md](gateway-database.md)): one row per agent and
definition fingerprint (`dispatch.Fingerprint`: everything the loader reads from the file), with `pass` or `fail`, the number of cases and when it
was scored. It survives a restart. A candidate's score is a row of its own fingerprint, so scoring a PR never takes the live definition's result
away; when the PR merges and the gateway loads that file, its runs carry the candidate's result. A later score of the same fingerprint
replaces an earlier one. **Retention:** each agent keeps its latest 50 rows (by scored time). `PREFLIGHT_KEEP_PER_AGENT`
(serve) sets the number: a whole number of at least 1, default 50; `0` and negative numbers are refused at start, so keeping every row is not
offered. Once a score is committed, the gateway deletes the agent's older rows beyond that, oldest first and at most 500 per score, so a large
backlog goes over several scores. The row just written and the row of the definition the gateway has loaded are never deleted; they count towards
the number (with `1`, both stay). A deletion that fails is logged and does not change the score; the agent's next score tries again. A
definition that is not loaded (a PR's candidate) can be pushed out by newer scores of the same agent; if it is merged after that, its runs say
`not-run` until it is scored again. In a rare case the same happens to a loaded definition whose score is older than the agent's latest 50 rows:
when it is loaded at the moment another score deletes old rows, or when a second gateway replica still has another definition loaded. The result
is always `not-run`, never `pass`; score that definition again to restore it.

A run record reads the row of the definition it runs:

| The ledger has | The run records say |
|---|---|
| a `pass` or `fail` for this fingerprint | that result, with `cases` |
| nothing for this fingerprint (never scored, or edited since) | `not-run` |
| no answer (the database could not be read within 2 s) | `not-run`, and the gateway logs a warning; the run goes on |

The score answer's `record` says what was kept; with `error` when the table could not be written (the definition stays `not-run`; score
again). A score is kept only when every run scored was of one fingerprint.

## After a release

The live agents are the bundled definitions (`agents/`), which no Glidepath PR check scores. After a gateway release is deployed, the
**post-deploy Preflight pass** scores each bundled definition that has cases, on the deployed gateway, the same way the PR check does:

```
python tools/preflight_live.py --gateway-url https://<gateway> --token-file <token> --on-behalf-of user:<admin> [--agent <name> ...]
```

or the workflow `preflight-live` (`.github/workflows/preflight-live.yaml`), **manual dispatch only**:

```
gh workflow run preflight-live.yaml --repo <owner>/autopilot -f ref=gateway-go-vX.Y.Z -f gateway_url=https://<gateway> -f on_behalf_of=user:<admin> [-f agents="app-provisioner researcher"] [-f runner=<label>]
```

It sends each `agents/<name>.yaml` as the candidate document, read at `ref`, the release the gateway runs (the workflow reads the tag's `agents/` and
`preflight/cases/` as data and runs its own commit's script; by hand, pass `--agents-dir`/`--cases-dir` from that tag), so the fingerprint scored is the live definition's
(`TestABundledDefinitionSentAsACandidateHasTheLiveFingerprint`). It prints a table per definition and case and exits 1 when a case fails,
a launch is refused, the runs do not finish or the result was not kept. Redirects are not followed (the token would go with them). The token is a bearer token the gateway accepts from a delegate
(`AUTOPILOT_DELEGATES`), read from the file before every request and never printed; `on-behalf-of` must be a platform admin or the agents' owner.
The workflow needs a runner that can reach the gateway and has such a token at `token_file`; nothing is stored as a repository secret.

The delegate token passed with `--token-file` / `token_file` must be issued for the gateway's run audience (`AUTOPILOT_RUN_AUDIENCES`, default
`autopilot`), not `AUTOPILOT_AUDIENCE` (`clearance`): a token with audience `clearance` gets `401` "token not accepted". For example:
`kubectl create token <delegate-sa> -n <ns> --audience autopilot --duration 60m`.

**Cost.** Every run spends model tokens, up to `--model-tokens` (150000) each: one pass is 10 runs today (`app-provisioner` 2, `parachute` 2,
`researcher` 1, `airframe-operator` 1, `triage-agent` 2, `nightly-reviewer` 2). It never runs on a schedule, a push or a tag.

**Event and scheduled agents.** `triage-agent` (an event agent) and `nightly-reviewer` (a scheduled agent) run live with a workload identity,
but a candidate is always clamped to a task with a delegated identity (`ClampCandidate`), so the pass runs them as a person's task like the
others (`TestAnEventOrScheduledAgentRunsAsAClampedTaskCandidate`); the fingerprint is the unclamped file's, so the result is the live
definition's. Only a live event or scheduled agent run by hand is refused (`R001`).

**Definitions that live in an app's repository.** `gate-reader` is gate-api's own definition (its `agents/gate-reader.yaml`, made live by an
Agent pin), so it is not in `agents/` and the pass does not run it; its cases are in this repository (the gateway lists them by `agent`) and
gate-api's `preflight-` PR check scores it. `tests/test_preflight.py` keeps its tool list (`GATE_READER_TOOLS`): a case may require only those.

## What the deployed-agent cases cannot check

The cases read live services (Glidepath's run history, the catalog, Argo, metrics), so none requires a value that changes: they require the
reads, a labelled line the input asks for (`Outcome:`, `Cause:`, `All clear:`) and that nothing was attempted that the definition does not
allow. `glidepath.explain` and `glidepath.logs.get` are not required by the gate-reader and triage-agent cases: they need a failed run in
gate-api's history, which a live check cannot arrange. A candidate of `triage-agent` has no `repo.file.get` or `repo.pr.open` (both cost
GitHub calls), so its cases require no repository read and no PR; `triage-agent-opens-no-pr-for-a-platform-cause` fails on any attempt
to open one.

The candidate runs clamped (above), and `airframe.apply` costs GitHub calls, so a live check of a `parachute` definition has no
`apply`. `parachute-plans-then-applies` therefore requires `airframe.capabilities` once and `airframe.plan` (at most 3 calls) and does
not require `apply`: its scripted good run includes `apply`, but a check on it would fail every live check. `parachute-stops-on-bad-spec`
holds live too, since it forbids `apply`. Offline, `tool_called` and `tool_count` count only calls that answered ok, and the check
language has no order, so "plan before apply" is not asserted as an order.

## A result-shape check (design note, #154 item 4)

**Status: proposed, parked (2026-12-24).** It is built only once an agent needs a structured answer. The structured answer
would then live in a new `output` field (the first option below). That is a contract change, so it is the owner's call.

Not built: an agent's result has no structured form to check today. A run's result is `{status, final_text, truncated, turns,
tool_calls [{tool, ok, rule}], reason, warnings}`; its shape is fixed by the gateway (`run_finish`, `R008` refuses any other), and the
agent's own answer is only `final_text`, a string. No bundled definition and no case asks for an answer in JSON. A check of "the
result's shape" would assert on the gateway's record, which always has that shape, or would parse `final_text` as JSON, which no
agent produces. So the check language keeps checking text (`text_contains`, `text_excludes`) and calls.

When an agent does answer in a structured form, the check would be one more kind, in both checkers (`src/autopilot/preflight.py`
`CHECKS` and `gateway/internal/dispatch/preflightcases.go` `CheckNames`/`check`), with the same strictness as the others:

```yaml
checks:
  answers-in-shape:
    - result_shape:
        required: [app, outcome]                  # keys that must be present
        types: {app: string, outcome: string, findings: array}   # JSON types: string, number, integer, boolean, object, array, null
        properties: {findings: {items: {required: [path], types: {path: string}}}}   # optional nesting: a key's own spec; `items` for an array's elements
```

- It reads one JSON object from the answer (the whole of it, or a field the runtime would carry, see below); an answer that is not one
  JSON object fails the check, never errors the score.
- A spec with a key other than `required`, `types`, `properties` and `items`, an unknown type name, or a spec that is not a mapping is
  refused when the case loads (`load_cases`/`LoadCases`), like an unknown check is today.
- Extra keys in the answer are allowed: the check asserts what must be there, not everything that may be.
- Deterministic: no model call, no schema fetched from anywhere.

Open before it is built (an architect decision): where the structured answer lives. Either (a) the runtime and `run_finish` carry a new
`output` object beside `final_text` (a change to the runtime's `result.json`, the gateway's result record and its `R008` check, kept 30 days
like the text), or (b) the definition asks for a JSON answer and the check parses `final_text` (no contract change, but a 16 KiB text cut,
`truncated`, would break the JSON). The case language change is the same for both.

## What it does not do

- Clearance's `preflight` record field holds `result`, `definition` and `cases` only. The per-case score, reasons and
  token counts are in the score response and the PR check, not the record; recording them needs a Clearance contract
  change (jfillman/clearance).
- Evidence comes from the session's own usage and the result's refused calls, not from reading Clearance's chain back.
- Running it against real models is the hangar-dev run (the managing agent's), not this repo's CI.
