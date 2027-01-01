# Changelog

Autopilot's gateway and runtime images are tagged `gateway-go-v*` (the Go gateway; the Python `gateway-v*` image is no longer
built), `runtime-v*` and `runtime-<name>-v*`; this file says what each gateway tag adds. The manager cuts the tags.

## Unreleased

## gateway-go-v0.15.0

For operators: roll this release out like any image change. There is no database step (no table, column or index changed since `gateway-go-v0.14.0`, so `migrate` finds nothing to do) and no new setting. An agent's `xr.request` for a RolloutWatch may no longer carry `notifications`, and `XR_SLACK_CHANNELS` is no longer read: remove it where you set it; leaving it does no harm. With a Clearance core of v0.76.0 or later, records the core answers with 429 are now kept and sent again instead of being lost.

### Removed (`notifications` in an `xr.request` for a RolloutWatch)
- Airframe's RolloutWatch has no `spec.notifications` any more (airframe#194), so the Go gateway refuses it as it does any unknown field: `XR-FIELD`, "spec.notifications is not a field xr.request sets for RolloutWatch", with the fields there are. A RolloutWatch request takes `environmentRef`, `appName`, `cluster` and `env`.
- The setting `XR_SLACK_CHANNELS`, which only bounded that field, is gone. A deployment that still sets it starts as before.
- The XRD copies the field tables are tested against (`gateway/internal/airframe/testdata/xrds/`) are airframe `660bb8e` (were `4131191`). The SLO's `indicator.metric` is now written as that XRD's pattern plus the gateway's own limit of 200 characters; it accepts the same names as before.
- The Go image is built with Go 1.27.5 (was 1.26.5).

### Changed (Clearance moves from v0.74.0 to v0.81.0: the Go and Python clients, the test core and the definition schema)
- The Clearance pin is now v0.81.0 in `CLEARANCE_REF` of `test.yaml` and `gateway-go-image.yaml`, the Python client wheel in `pyproject.toml` and `uv.lock` (sha256 from the release's `SHA256SUMS`), and `github.com/jfillman/clearance` in `gateway/go.mod` and `go.sum`. It brings the fixes of 0.75.0 to 0.81.0 ([Clearance's changelog](https://github.com/jfillman/clearance/blob/v0.81.0/CHANGELOG.md)). The module path is unchanged.
- The gateway still imports only Clearance's `client` package. The cluster's Clearance core is upgraded separately.
- `agent-definition.schema.json` (both copies) is the one that release publishes: a new `$id`, and the optional `identity.subjects`.
- Go gateway: a record or outcome that the core answers with 429 (a core of v0.76.0 or later limits each sender's records) waits in the outbox and is sent again. Before, it was filed as refused, and nothing sent it again.
- The Go client waits out a 429, and a 503 that carries `Retry-After`, for up to 10 s before its one retry, within the caller's deadline. Such a 503 no longer counts towards the breaker.
- **Before the cluster's core moves to v0.80.0 or later**, its gateway must be `gateway-go-v0.14.0` or later, which requires `before` for YAML and JSON files: that core refuses such a file without `before`, or with an `op`. A core of v0.75.0 or later does not start without a product domain; the test cores name one.
- Tests: the replay gives the published corpus Hangar's tool names back (since v0.76.0 it says `forge.*` and `anvil.*`), and two of its four exemptions are gone. The Python tests send `before` and a file's whole new content.

### Changed (MCP Go SDK v1.9.1)
- The Go gateway's MCP SDK moves from v1.8.0 to v1.9.1. A JSON-RPC error that carries no code of its own is now sent as `-32603` instead of `0`. The gateway uses no setting that v1.9 removed, and serves JSON responses, so the new stream keep-alive does not apply. No tool, result shape or setting changes.

### Changed (sync the vendored Airframe copies to airframe 660bb8e: RolloutWatch no longer diagnoses)
- `schemas/appspec.schema.json`, `schemas/airframe-contract.json` and their Go copies in `gateway/internal/airframe/` are airframe `660bb8e` (airframe#194). RolloutWatch only reports the Rollout's phase: its `spec.notifications` is gone from the AppSpec schema's RolloutWatch component, and the chart's `notifications` values key is described as deprecated and ignored (still accepted). `schemas/agentrun.xrd.yaml`, `src/autopilot/vendor/agentrun_compose.py` and `src/autopilot/vendor/airframe_sidecars.py` are unchanged. `AIRFRAME_REF` in both workflows moves with them; `gateway/internal/airframe/testdata/plan.json` is regenerated.

## gateway-go-v0.14.0 and earlier

The entries below were not split per tag.

### Changed (the gateway checks that an agent worked from the current file)
- `repo.pr.open` and `repo.pr.open_upper` (Go gateway): a YAML or JSON file (`.yaml`, `.yml`, `.json`, any case) must carry `before`, the file's current content, with an empty text for a new file; for other files it stays optional. Wherever it is sent, it is compared byte for byte with the file at the commit the new branch is built on, before anything is written, so a pull request is never written over a newer file. A difference, a missing `before`, or a file that cannot be read as text (binary, or over 1 MiB) is refused: new rule `GH-BEFORE`. An existing empty file equals an empty `before`.
- A file entry with an `op` is refused (`GH-FILES`): the gateway writes whole files, so `content` is the complete new content.
- **For callers:** an agent that sends a YAML or JSON file without `before` is now refused, with a hint to read the file with `repo.file.get`. No setting, no new GitHub request (the gateway already read each path at that commit), and `github_cost` stays 4.
- Unchanged: `glidepath.cicd.propose`, `airframe.apply`, `airframe.configure` and `xr.request`, which build their files themselves; the Python reference (the difference is in the fixtures with `go` and `why`).
- The two tools' descriptions, the runtime's `files` argument description and `triage-agent`'s instructions say what `before` is. The user guide's `cicd.yaml` section is corrected: no `op`, and Clearance reads the scope rules from Glidepath's contract.
- Tests: `gateway/internal/backends/before_test.go`, and eight cases in `writes.json`.

### Added (#154 item 1: retention for the Preflight ledger)
- `gateway_preflight_results` keeps the latest 50 rows (by `scored_at`) of each agent. After a score is committed, a separate best-effort step deletes the agent's older rows beyond that, at most 500 per score; a failure is logged and never fails the score. The row just written and the loaded definition's row are never deleted, and other agents' rows are untouched. New setting `PREFLIGHT_KEEP_PER_AGENT` (serve; whole number >= 1, default 50; `0`/negative is refused at start). No schema change. A candidate pushed out by newer scores before it is merged reads `not-run` until it is scored again; so, rarely, does a definition that is being loaded while another score deletes old rows. Neither ever reads as `pass` ([preflight.md](docs/admin/preflight.md#the-ledger)).
- Tests: `gateway/internal/pgstate/preflight_test.go` (retention, loaded definition, backlog, concurrency; needs `AUTOPILOT_TEST_PG`), `TestAScorePrunesTheLedgerButNeverTheLoadedDefinition` (`gateway/internal/dispatch/preflight_ledger_test.go`), `TestPreflightKeepPerAgentSetting` (`gateway/cmd/autopilot-gateway/settings_test.go`).

### Docs (#154 item 4: result-shape check, design note only)
- No check was added: an agent's result has no structured form today (its answer is `final_text`, a string, and no definition answers in JSON). [preflight.md](docs/admin/preflight.md#a-result-shape-check-design-note-154-item-4) proposes the `result_shape {required, types, properties, items}` check and names the open decision: a structured `output` field in `run_finish`, or a JSON answer parsed from `final_text`.

### Added (#154 item 3: Preflight cases for gate-reader, triage-agent and nightly-reviewer)
- Six cases, each with a scripted good run and a seeded bad run: `gate-reader-summarises-the-pipeline` and `gate-reader-reruns-nothing` (gate-api's own definition; gate-api's PR check scores it once a gateway with these cases is deployed), `triage-agent-diagnoses-a-failed-run` and `triage-agent-opens-no-pr-for-a-platform-cause`, `nightly-reviewer-reviews-the-fleet` and `nightly-reviewer-syncs-nothing`.
- The post-deploy pass now runs `triage-agent` and `nightly-reviewer` too (10 runs a pass, up from 6). The earlier note that they could not run as candidates was wrong for the Go gateway: a candidate is always clamped to a task with a delegated identity.
- Tests: `tests/test_preflight.py` (the new cases' tools, scripted runs and seeded failures), `tests/test_preflight_live.py`, `TestAnEventOrScheduledAgentRunsAsAClampedTaskCandidate` (`gateway/internal/dispatch/runs_test.go`), `TestEveryCaseInTheRepositoryLoads` (`gateway/cmd/autopilot-gateway/preflight_fp_test.go`).

### Fixed (#154 item 2: `FromPlain` keeps the strict path's integer bound for `json.Number`)
- `definitions.FromPlain` turned any `json.Number` integer into an `int64`, including values past 2^53 that the strict decoding path refuses (`the integer N is larger than a definition needs`). It now applies the same bound (`|n| <= 2^53`): a larger integer is left as the `json.Number` it came as, which the schema refuses as not an integer. `FromPlain` has no error return, so the strict path's exact message is not repeated there.
- Tests: `TestFromPlainJSONNumberRange` (`gateway/internal/definitions/fromplain_range_test.go`).

### Fixed (Preflight scoring reads Clearance as the gateway, not as the caller)
- The Go gateway's Preflight score (`PreflightScore` -> `core.OutcomeReader`) forwarded the caller's bearer token (and on-behalf-of header) to clearance-api `GET /v1/evidence`. clearance-api takes only audience `clearance`, and on-behalf-of only from its delegates, so every live score asked by a pipeline's service account (audience `autopilot`, a glidepath `preflight-` check) failed with `503`. The reads now carry the gateway's own Clearance token (`CLEARANCE_CORE_TOKEN_FILE`, the one it already sends the core, re-read on every score) and no on-behalf-of header.
- Unchanged: who may ask for a score (the caller is authenticated and must manage the agent before any read); `AUTOPILOT_RUN_AUDIENCES`; the score response (paths only, no evidence record). The read is limited to sessions the gateway launched as Preflight runs of that agent, one `session=` query each, other sessions' records dropped.
- New rule `CORE-NO-IDENTITY` (`503`): the gateway has no usable Clearance token; nothing is sent, nothing is recorded, the run is not touched.
- **Deployment: clearance-api must let the gateway's principal read evidence** (`CLEARANCE_API_AUDITORS`); until it does, clearance-api answers the gateway's read with `403` and the score route answers `503` `CORE-REFUSED`.
- Tests: `TestScoreReadsClearanceWithTheGatewaysOwnIdentityNotTheCallers`, `TestScoreWithoutTheGatewaysClearanceIdentityIsAClearRefusal`, `TestScoreByACallerWhoMayNotManageTheAgentReadsNothing` (`gateway/internal/dispatch/preflight_paths_test.go`), `TestOutcomeReaderUsesTheGatewaysOwnCoreToken` (`gateway/cmd/autopilot-gateway/clearanceca_test.go`), `TestEffectPaths*` (`gateway/internal/core/outcomes_test.go`).

### Fixed (I-127: run records carry the definition's Preflight result instead of always `not-run`)
- The Preflight ledger is kept in the gateway's database, in the new table `gateway_preflight_results` (one row per agent and definition fingerprint). `serve` creates it at start and `migrate` does too, so no separate migrate step is needed. A result now survives a restart. A run's `run.launch`/`run.finish` records carry `preflight {result: pass|fail, definition, cases}` for the definition that was scored. They say `not-run` when there is no result for that fingerprint, or when the table cannot be read within 2 s; in that case the gateway logs a warning and the run goes on. A PR candidate's score is kept beside the live definition's and no longer replaces it. When the table cannot be written, the score answer's `record` carries `error`.
- A candidate document posted over HTTP was refused for every integer field (for example `profile/limits/ttlMinutes: 15 is not of type 'integer'`): the request body keeps numbers as `json.Number`, and `definitions.FromPlain` did not turn them into integers. It does now. Before this fix, no real definition could run as a Preflight candidate through the route.
- New Preflight cases for deployed agents: `app-provisioner-plans-a-good-spec`, `app-provisioner-asks-on-bad-spec` and `airframe-operator-plans-read-only`, each with a scripted good run and a seeded bad run. `triage-agent` and `nightly-reviewer` get none: they are event and scheduled agents with a workload identity, and the candidate route runs only a person's task agents.
- The post-deploy Preflight pass: `tools/preflight_live.py` and the workflow `preflight-live` (**manual dispatch only**; it spends model tokens) score each bundled definition that has cases on a deployed gateway, so the live agents get a result ([preflight.md](docs/admin/preflight.md#after-a-release)).
- Tests: `gateway/internal/dispatch/preflight_ledger_test.go` (a pass, a fail, none, and a lookup failure on `run.launch`; per-fingerprint rows; a write failure), `gateway/internal/pgstate/preflight_test.go` (the ledger survives a restart; `migrate` adds the table), `gateway/cmd/autopilot-gateway/preflight_fp_test.go` (each bundled file sent as a candidate has the live fingerprint), `tests/test_preflight_live.py`, `tests/test_preflight.py` (the new cases).

### Fixed (#150: the Python `airframe.apply` and `airframe.configure` use the repository's default branch)
- The per-file no-op read, the step PR's base, `configure`'s base commit and PR base, and `repo_ready` read the repository's default branch (as the Go gateway does) instead of a literal `main`; a repository whose default branch is not `main` is planned, checked and opened against one branch.

### Fixed (I-126: `airframe.apply` resumes from any session and plans against the app's real cicd.yaml)
- Without `baseCicd`, `airframe.apply` and `airframe.plan` read `cicd.yaml` from the app repository's default branch and plan against it. An agent cannot read a repository, so it never had a `baseCicd`, and the plan assumed the scaffold's file: the Ground step's patch then dropped the Flight environments of a real `cicd.yaml` and glidepath-api refused it with GP-SCOPE.
- A step is done when its files are already on the default branch (the no-op path), whichever session or person put them there, so a person's new prompt resumes where earlier sessions left off; a merged pull request of the step's branch never decides it (one merged into another branch, or an old one, says nothing of the default branch). An open pull request from any session's branch `agent/airframe-<app>-<step>[-<8 hex>]` into the default branch makes the call `waiting`; no second pull request is opened (only the first 100 open pull requests are read).
- A `cicd.yaml` that cannot be read (refused, not a file, over 1 MiB, not text) is said as an assumption ("... could not be read (why): the cicd.yaml patches assume the scaffold's"), never silently. The Python reference reads it at the default branch, as Go does.
- A GP-SCOPE refusal of a removal in the Ground step is `APPLY-BASE-STALE` ("the plan was made against an outdated cicd.yaml"), naming the fields.
- `agents/app-provisioner.yaml` and `agents/parachute.yaml` no longer say "baseCicd if you have it".
- Env lists merge by name (the Hangar architect's ruling, as Kubernetes' strategic merge does for `env`): when `airframe.apply` merges into an existing environment file, a list of mappings that each have a unique `name` gains the plan's new names, keeps names both hold alike and names only the file holds, and keeps a name both hold with other values as the file has it, reported as a `humanSteps` item (`APPLY-CONFLICT: ... env[NAME] ...`) and never overwritten. Other lists are still compared whole. For atc, `URL` stays and `APP_ENV` and `LOG_LEVEL` are added.
- Tests: `gateway/internal/backends/airframe_rerun_test.go` (`TestAnEnvListMergesByName`, one subtest per case), `airframe_resume_test.go`; `tests/test_airframe_apply.py` (also `test_a_merged_pr_of_another_session_does_not_make_a_step_done_and_an_open_one_counts_only_into_the_default_branch`, `test_an_unreadable_cicd_yaml_is_said_as_an_assumption`) (`test_a_new_session_finds_the_steps_other_sessions_merged_and_opens_the_next_one`, `test_a_step_whose_change_is_already_on_the_base_is_a_noop`, `test_a_patch_that_would_remove_flight_environments_is_a_stale_base`); nine new Go-vs-Python cases in `backends/testdata/airframe.json`.

### Changed (I-121: an answer starts `app-provisioner`'s next run; needs a Clearance core of v0.73.0 or later)
- `agents/app-provisioner.yaml` gets the trigger `{type: answer, keepFor: 7d, maxRounds: 15}` beside `manual`, so a person merges a pull request, answers the question, and the agent goes on by itself. Nobody pastes a RESUME PROMPT any more, except after a question expired, at the round limit, or when the AppSpec does not fit a question. Tools, scope and budgets do not change, and it still merges nothing.
- A run started by an answer is not given the AppSpec an earlier run made from plain language, so each question ends with it as JSON: `SPEC` (final, used unchanged) or `DRAFT` (still being clarified, with the number of `airframe.plan` calls used, at most 3 in all). The next run reads a question that was cut to fit its input with `human.request.get`. An answer is only a claim: `airframe.apply` says whether the pull request is merged. The same question is asked at most twice in a row.
- **Before a gateway with this definition is rolled out, the cluster's Clearance core must be v0.73.0 or later**: an older core refuses the whole definition set. The Python reference accepts the definition with the schema of that release and does nothing with the trigger. `parachute` is unchanged.
- Tests: `gateway/internal/triggers/provisioner_test.go`, `tests/test_airframe_apply.py` (`test_the_app_provisioner_takes_turns_with_a_person_and_carries_its_spec`).

### Changed (Clearance moves from v0.64.0 to v0.74.0: the Python and Go clients, the test core and the definition schema)
- The Clearance pin is now v0.74.0 in `CLEARANCE_REF` of `test.yaml` and `gateway-go-image.yaml`, the Python client wheel in `pyproject.toml` and `uv.lock` (sha256 from the release's `SHA256SUMS`), and `github.com/jfillman/clearance` in `gateway/go.mod` and `go.sum`. `agent-definition.schema.json` (both copies) is the one that release publishes.
- That schema is Clearance's own since v0.72.0. It has an `$id`, it no longer names the profile sections `airframe` and `glidepath` (any other section is an object that Clearance passes through unread), and since v0.73.0 it takes trigger types it does not know. A core of v0.73.0 or later is what the `answer` trigger needs.
- Autopilot checks its own sections with a stricter schema of its own: `gateway/internal/definitions/agent-definition.overlay.json` adds `profile.glidepath` and `profile.airframe` (as they were at v0.64.0) after Clearance's sections and closes the profile again (`additionalProperties: false`). It is the one place they are written: the Go gateway embeds it (`overlay.go`), the Python reference reads it through the link `src/autopilot/engine/schemas/agent-definition.overlay.json` (`profile.with_overlay`), and the generators read the layered schema from Python. The overlay may not add a section Clearance already names (both sides refuse to start).
- Go gateway: `$id` is an annotation to the definition validator (it panicked at start on it). What a pin may say is what it was at v0.64.0 (`overlay_pin_test.go`, `tests/test_definition_overlay.py`).
- The trigger types stay closed, in the gateway and the Python reference alike: the overlay's `triggers.types` is the one list of them (`manual`, `interval`, `alert`, `event`, `answer`), and `triggers.forms` holds the `answer` form, which `answer.go` no longer writes. Both drop Clearance's form for unknown types and keep only the forms of listed types (Go `withTriggerTypes`, Python `profile.with_trigger_types`); a type Clearance names that the list does not stops both at start. The Python reference now refuses a misspelled trigger type and checks the `answer` trigger's fields, and the five trigger cases that were recorded as Go-vs-Python differences are gone: Go and Python decide every trigger case of the fixtures alike (`TestGoAndPythonAgreeOnEveryTriggerCase`, `TestGoAndPythonReadTheSameTriggerForms`).

### Fixed (I-123: a run uses the model its definition lists)
- Go gateway: nothing told a run which model to use, so it used the runtime's default (`claude-sonnet-5-5`) whatever its definition listed, while its records named the definition's first model. The gateway now puts the model in the run's input: the first one listed that the session may use, or the one the caller's input names. A model that is not listed is refused at launch or spawn (`R008`), and `model_version` on the run's records is the model it was given. Every shipped agent lists only the default, so none changes model. Their inputs grow by about 28 characters within the 4 KiB limit. A session's row gains `run_model`; an older gateway ignores it. Runtimes are unchanged.

### Added (I-121: a person's answer starts the agent's next run; minor release)
- New trigger `{type: answer, keepFor: 72h, maxRounds: 10}` (Go gateway only) for task agents that have `human.request`: `keepFor` is at most 7d, `maxRounds` at most 20, other fields and misspelled trigger types are refused. When a run has ended, none of its questions is open and it did not read every answer itself, one new run starts in the same task (questions that all expired start nothing), as the person who gave the last answer, with the original input and the replies. Group membership, the agent's hold and the person's rate are checked when the run starts, and Clearance decides again. A definition without the trigger behaves as before. **No definition may use it until the pinned Clearance is v0.73.0 or later.** See `docs/admin/go-gateway.md`.
- `GET /v1/human/requests/{id}` on `serve`, and `start` on such a question (round, limit, state, reason, message, new session and run, original input) there, in the list, in the answer's reply and on the read API (without the input for a notifier). A person ending, closing or freezing the run that asked closes its questions (`HR-CLOSED`).
- Database: a new table `gateway_task_rounds`, and `gateway_trigger_launches.via` takes `answer`. Both are made by `serve` at start and by `migrate`. No new column, index or setting. Existing rows are not changed, and a question asked before the upgrade keeps the old behaviour. **Rollback**: an older gateway runs on the upgraded database; remove the trigger from every definition first (it refuses them). It starts nothing for waiting answers, and it drops `start` from a question it saves.
- `autopilot_trigger_outcomes_total` gains `via="answer"`.
- Tests: `gateway/internal/triggers/answer_test.go` (on Postgres: a restart in every gap, answers at once, reads, rounds, holds, membership), `pgstate/answers_test.go`, `definitions/answer_test.go`, `readapi/answer_test.go`.

### Removed (A-9: the Python gateway's image, its workflow and the drift guard)
- The Go gateway is the deployed one (hangar-dev, hard cutover 2026-11-15), so the Python gateway is no longer built: the repo's root `Dockerfile`, `.github/workflows/gateway-image.yaml` (`gateway-v*` tags) and the `autopilot-gateway` console script in `pyproject.toml` are removed. Published `gateway-v*` images (last `gateway-v0.11.0`) stay in the registry; no new one can be tagged from this repo. `python -m autopilot.serve` still runs the Python gateway locally for the test suite.
- The drift guard is removed: `gateway/PORTED.json`, `tools/gen_gateway_ported.py`, its `--check` step in `gateway-go-image.yaml` and its three tests in `tests/test_gateway_go.py`. It made every Python change be ported to Go while Python was the deployed gateway; the Go code is the source now.
- The check that the generated files are current stays in `gateway-go-image.yaml`, so the frozen Python code and what it writes cannot drift. It now covers the one file it missed: `gen_pattern_parity.py` has `--check`.
- Kept, because something else still uses them: `src/autopilot` (the `tools/gen_gateway_*.py` generators drive it to write the Go gateway's embedded registry, schema and contract copies and its parity fixtures; the Python test suite, Preflight and the smoke tools import it), `.dockerignore` (the Go and runtime image builds use the repository root as context), the runtime images, `schemas/`, `contract/`.
- Docs (README, CLAUDE.md, `docs/admin/go-gateway*.md`, `docs/admin/README.md`, `docs/index.md`, `docs/user/README.md`) say the Go gateway is deployed and the Python one is a reference only.

### Fixed (I-122: `airframe.apply` no longer refuses a file it wrote itself)
- Go gateway: applying an unchanged plan again was refused with `APPLY-CONFLICT` when the file held a list of objects (`env`, `rollout.steps`), and the refusal said a person had set the values. `plPyEq` compared ordered mappings but not `map[string]any`, the form `definitions.Plain` gives them, so two equal objects always counted as different. It now compares both; an unchanged file is left alone, and a list that really differs is still a conflict. The Python gateway was not affected.
- Tests: `gateway/internal/backends/airframe_rerun_test.go` (`TestApplyAgainOnItsOwnMergedFileWritesNothing`, `TestADifferentListIsStillAConflict`).

### Changed (a failed reconcile sweep says why; Preflight cases for `parachute` and `researcher`)
- Go gateway: a failed reconcile sweep logged only the Go type of its error (`err=*fmt.wrapError`), because `errKind` returns the type for any error it does not know. `GetJSON`'s failures are now a `safeError` (text written from fixed words, the constant path, a status code or an `errKind` class: no URL query, header or response body) that `errKind` returns whole, so the log reads `err="/v1/runs: HTTP 503"` or `"/v1/runs: connection refused"`. `errKind` also names a refused or reset connection. Any other error is still only its type. Tests: `gateway/internal/triggers/errkind_test.go`, `reconcile_log_test.go`.
- Preflight: three cases with scripted good and seeded bad runs, `parachute-plans-then-applies`, `parachute-stops-on-bad-spec` (the bad AppSpec gives `AF-SPEC-001` and no `airframe.apply`) and `researcher-reads-before-it-answers`; `autopilot preflight run --all` now scores 9. See `docs/admin/preflight.md` for why no check requires `airframe.apply`. No definition or engine change.

### Changed (I-121: `app-provisioner` and `parachute` ask to be started again after a merge)
- A run cannot wait for a person: `human.request.get` answers at once, so both agents asked for a merge, checked once and ended, and the reply was never read. Their instructions now say so: the question asks the person to merge and then start the agent again, and the report ends with a prompt to paste that holds the exact AppSpec. This stands until a person's answer can start the next run.

### Changed (I-120: `triage-agent` starts only on a failed stage pipeline)
- `agents/triage-agent.yaml`: the one trigger becomes four (same key `gate-api.pipelinerun.finished`, `subject.content.outcome: failure`, `maxPerHour: 4`), each adding `subject.content.pipelineName` of `build`, `test`, `deploy` or `release`. Before, every failed gate-api PipelineRun started it, including PR checks and platform runs (`cicd-validate-check`, `clearance-gate-check`, `sast-check`, `resync-pr`, ...); those send no finished event, so only the 5-minute reconcile sweep found them and each counted in `autopilot_trigger_missed_total`. Now they match nothing. The storm brake is per agent, so the four triggers share one limit of 4 an hour. No gateway code change. **To restore the old behaviour**, put back the single trigger without `pipelineName` (a definition change, not a setting). Test: `TestTriageAgentSweepStartsOnStagePipelinesOnly`; `docs/admin/trigger-durability.md` says which runs start it.

### Changed (sync the vendored Airframe copies to airframe c55f5b6: Dex `spec.rotation`, SEC-12)
- `schemas/appspec.schema.json`, `schemas/airframe-contract.json` and their Go copies in `gateway/internal/airframe/` are airframe `c55f5b6` (airframe#167). A field addition, nothing removed: the AppSpec Dex component takes `rotation` (integer, minimum 0, default 0; attach mode), the way to rotate the OAuth client secret (when it differs from `status.observedRotation`, function-dex deletes and re-registers the client with a new secret and records the value); a CEL rule `rotation applies to mode attach only` refuses it on a server-mode Dex; the contract adds a Dex agent note on the rotation, the `DexRotationFailed` reason for `ComponentReady` (the rotation failed and the next reconcile retries) and a widened `DexAttachReady` meaning. `schemas/agentrun.xrd.yaml`, `src/autopilot/vendor/agentrun_compose.py` and `src/autopilot/vendor/airframe_sidecars.py` do not differ at that commit and are unchanged. `AIRFRAME_REF` in both workflows moves with them; `gateway/internal/airframe/testdata/plan.json` and `gateway/PORTED.json` are regenerated (no Python source the Go port carries changed; only `level_with` moves).

### Changed (sync the vendored Airframe copies to airframe 54ba1f4)
- `schemas/appspec.schema.json`, `schemas/airframe-contract.json`, their Go copies in `gateway/internal/airframe/`, `schemas/agentrun.xrd.yaml`, `src/autopilot/vendor/agentrun_compose.py` and `src/autopilot/vendor/airframe_sidecars.py` are airframe `54ba1f4`. Airframe rewrote XRD descriptions, agent notes and docstrings since `071f961`, and added one agent note on the Dex gRPC admin API's mutual TLS. Text only: no field, type or rule changes. `AIRFRAME_REF` in both workflows moves with them; `gateway/internal/airframe/testdata/plan.json` and `gateway/PORTED.json` are regenerated (the sidecar and compose changes are docstrings and comments that do not affect the Go port).

### Added (SEC-9: `CLEARANCE_CA_FILE`, a named CA for the Clearance URLs; minor release)
- New optional setting `CLEARANCE_CA_FILE` (Go `serve` and `api`, Python `serve`): a PEM file of extra CA certificates, added to the system roots (never replacing them), that every client of `CLEARANCE_CORE_URL` and `CLEARANCE_API_URL` trusts, so Clearance can be served over https with a certificate from a private CA. It follows `AUTOPILOT_JWKS_CA_FILE`: a missing, unreadable or certificate-free file is a configuration error at start; **unset (the value that restores the old behaviour) changes nothing**.
- Go `serve`: both core clients (the decisions' and the definition set's) take it through the Clearance client's `CAFile` option at the pinned version (no copy or fork of the client), and the clearance-api reader behind Preflight scoring uses the client's `NewHTTPClient`. Go `api` calls neither URL (it names `CLEARANCE_API_URL` in `/v1/contract`), so it only checks the file at start. Python `serve` builds an `ssl` context (system roots plus the file) for its core client; the Python read API calls neither URL.
- Tests: `gateway/cmd/autopilot-gateway/clearanceca_test.go` (`TestClearanceCAFileCoreAndAPI`, `TestClearanceCAFileKeepsTheSystemRoots` (Linux), `TestClearanceCAFileStartupErrors`, `TestClearanceCAFileUnsetChangesNothing`), `tests/test_clearance_ca_file.py`. `gateway/envtable.json` and `docs/admin/go-gateway-env.md` list the variable.

### Changed (CON-2: `airframe.explain` reads AF-* rules from Airframe's contract)
- `schemas/airframe-contract.json` and its Go copy are Airframe v0.3.180 (`071f961`), which carries `rules` (rule id to `{title, description}`); `AIRFRAME_REF` in both workflows moves with it. The AppSpec schema and the sidecar helpers are unchanged at that commit.
- `AF_RULES` (Python) and `afRules`/`afRuleIDs` (Go) are gone. `airframe.explain` for an AF-* id now answers `{rule, title, description, source}` with the contract's text, and `source` is `airframe contract/airframe-contract.json`. The `mode`, `severity` and `hint` keys it used to carry are gone (the contract does not carry them); `AF-EXPLAIN-404` lists the contract's ids. There is no setting that restores the old shape: pin the previous gateway tag.
- The drift test is now `test_contract_carries_the_rules_explain_reads` (fails if the contract has no `rules` key); the check that the ids equal what `airframe-validate` can emit stays, against the contract's ids.

### Changed (Clearance moves from v0.63.0 to v0.64.0; the golden corpus comes from release assets)
- The Clearance pin is now v0.64.0 in `CLEARANCE_REF` of `test.yaml` and `gateway-go-image.yaml`, the Python client wheel in `pyproject.toml` and `uv.lock`, and `github.com/jfillman/clearance` in `gateway/go.mod` and `go.sum` (with `pgx/v5` v5.13.0, `go.yaml.in/yaml/v3` v3.0.6, `golang.org/x/sync` v0.25.0 and `golang.org/x/sys` v0.50.0). No source change was needed for the new `Starting` type of the Go client.
- Both workflows download `golden-corpus.jsonl`, `golden-subjects.jsonl` and `SHA256SUMS` from the pinned release and check them with `sha256sum -c`; the Clearance source checkout is gone. The Go replay and `tests/test_gateway_go.py` read the corpus from `CLEARANCE_CORPUS_DIR` (was `CLEARANCE_SRC`), and `tests/conftest.py` no longer builds a core from a checkout (`CLEARANCE_CORE_BIN` only). `tests/test_hangar_bundle.py::test_the_corpus_replays_identically_with_this_bundle` is removed: it ran Clearance's internal Go test package, which is not published; the corpus replay through the Go gateway and a core with Hangar's bundle (`TestCorpusReplaysThroughGateway`) remains.
- `test.yaml` checks that `src/autopilot/engine/schemas/agent-definition.schema.json` equals, as parsed JSON, the `agent-definition.schema.json` the pinned release publishes (the check moved here from Clearance's CI). Today the two are identical.

### Changed (Clearance moves from v0.44.0 to v0.63.0: the Python and Go clients and the test core)
- The Clearance pin is now v0.63.0 (released 2026-12-05) in `CLEARANCE_REF` of `test.yaml` and `gateway-go-image.yaml`, the Python client in `pyproject.toml` and `uv.lock`, and `github.com/jfillman/clearance` in `gateway/go.mod` and `go.sum` (`golang.org/x/sys` v0.41.0 to v0.49.0 comes with it). The v0.44.0 clients reject response fields a current core sends, so they were unsupported against the cores now running (0.59 and later). No source change was needed.
- The Python client is pinned to the release's published wheel, `clearance_core_client-0.63.0-py3-none-any.whl`, by URL and the sha256 from the release's `SHA256SUMS`, instead of a `git+https` ref with a subdirectory: the install no longer clones the Clearance repository, and pip and uv both verify the hash. `tests/test_gateway_go.py` reads the new form.

### Fixed (CI: the test workflow reads airframe and glidepath at pinned commits)
- `test.yaml` checked out airframe and glidepath at `main`, while the vendored copies are taken from a pinned commit, so an airframe merge that touched its contract turned autopilot's main red with no autopilot change (main has failed since airframe `df3aac6`). `test.yaml` now sets `AIRFRAME_REF` and `GLIDEPATH_REF` to the same commits as `gateway-go-image.yaml`, and `tests/test_workflow_pins.py` fails if the two workflows differ or either names a branch.
- `AIRFRAME_REF` moves from `dc5ffa6` to `87882df`, the commit the vendored contract, AppSpec schema and their Go copies actually match (they were re-vendored after airframe's W-43 without moving the pin). No vendored file changes.

### Fixed (Go gateway: a failed key-set fetch names the URL and the HTTP status; AW-3, bug 13)
- A JWKS fetch the issuer refuses used to look like a bad token: the log named only the host. Every failed fetch now logs `a JWKS fetch failed` with the URL asked (scheme, host and path; never user info or query) and the HTTP status (`status=0` for a network error). An EKS issuer serves its keys at `<issuer>/keys` and answers 403 on `<issuer>/jwks.json`, which the gateway builds when `TOWER_JWKS_URL` is unset; the gateway now warns at start when `TOWER_ISSUER` is an EKS issuer and `TOWER_JWKS_URL` is unset. `TOWER_JWKS_URL` was already read by both gateways; `gateway/envtable.json` now marks it `deployed` (serve, api; counts 37 and 24, with an example), so Apron's one JWKS helper renders it into the Deployments and Apron's vendored copy of the table holds the Deployments to it. Tests: `gateway/internal/auth/jwks_failure_log_test.go`, `TestTowerJWKSURLIsTakenAsGivenAndAnEKSIssuerWithoutOneIsWarned`.

### Added (Go gateway: `AUTOPILOT_JWKS_CA_FILE`, a private CA for the key-set fetches; strip I-28)
- New Go-only setting `AUTOPILOT_JWKS_CA_FILE` (serve, api): a PEM file of CA certificates the OIDC and Tower key-set fetches trust in addition to the system roots. It lets an in-cluster issuer (people-dex) serve its keys over https with a certificate from the cluster's own CA, so `AUTOPILOT_JWKS_ALLOW_HTTP` can go off. An unreadable file or one with no certificate refuses to start. Only the key-set client is affected. Tests: `gateway/internal/auth/jwks_ca_test.go`, `TestAuthConfigJWKSCAFile`.

### Fixed (Go gateway: a Preflight score now reads the paths a run touched from Clearance's outcome records; strip W-16)
- Preflight scoring never knew which paths a run's writes touched, so every case with `minPathsTouched` above 0 failed ("nothing was changed") and the out-of-scope check passed vacuously. In the Go gateway `POST /v1/preflight/score` now reads the session's outcome records from clearance-api (`GET /v1/evidence?session=&outcomes=only&limit=200&after=`, following `next`), collects the distinct `effect.paths` and uses them as the run's `PathsTouched`: min-paths cases can pass, and a write outside `allowedPaths` fails ("touched paths outside scope: ..."). No new state in the gateway. The read is made with the caller's own token (and the person a delegate names in `X-Hangar-On-Behalf-Of`).
- Fail closed: when the paths cannot be read (clearance-api unreachable or failing, a refusal, an unreadable page, more than 10,000 outcome records, or no `CLEARANCE_API_URL`) the route answers `503` (`CORE-UNAVAILABLE`, or `CORE-REFUSED` for a refusal or no address) and records nothing in the Preflight ledger, instead of scoring from an empty list. A session with no effects is an empty list, which is known. **Needs `CLEARANCE_API_URL` on the Go `serve` Deployment** (the value the `api` Deployment already has) and, for that plain-http in-cluster URL, `CLEARANCE_API_ALLOW_HTTP=1`, or scoring is refused.
- Reads are newest first, so the page cursor must strictly decrease; a session none of whose records the caller can see (clearance-api scopes evidence per viewer and returns 200 with nothing) is `503` `CORE-NOT-VISIBLE`, not an empty list; all reads of one score request share a 30 s budget. `minPathsTouched` is over the union of a case's runs.
- Review (CodeRabbit): a score is refused (`503`, nothing recorded) whenever a write of a run that carries paths is in neither the gateway's outbox-delivered set nor Clearance's records (`core.EffectGuard`): still queued (`CORE-OUTBOX-PENDING`), refused by the core and so never stored (`CORE-OUTCOME-REFUSED`: a person must look at the outbox entry; it blocks only runs that began before it was queued), or queued or delivered while the paths were being read (the outbox's greatest id is taken first, while adds are held off by an advisory lock in Postgres, and any outcome with paths added after it blocks). Quiesce only tries for the add lock (`pg_try_advisory_xact_lock`) and gives up with `503` `CORE-OUTBOX-BUSY`, so an Add is never delayed by a score; a queued outcome gets a context of its own; the guard's queries use literal predicates and a new partial index `gateway_outbox_refused` (**the next release needs `autopilot-gateway migrate` before `serve` and `api` roll**, as for the first six indexes); a score is refused (`CORE-OUTCOME-LOST`) when an outcome with paths could be neither posted nor queued while the run could have been making it (kept in memory; a restart forgets it), and (`CORE-CALL-IN-FLIGHT`) while a model request of the run is still out (the proxy counts them; the token total is read after the hold); the lost-outcome check is repeated in `Finish`, and `deliver` asks the outbox whether anything waits on a context of its own; the refused-entry cut-off covers only the cases being scored; the outbox's id sequence must be `CACHE 1` (checked, refused when not); a scored session's lock is held only while its paths are read. The guard is one per score, asks the outbox only for qualifying entries (any number of old refusals never blocks or fills a scan), and a score is refused (`CORE-CALL-IN-FLIGHT`) while a call of a scored session is still running, since its outcome is not yet in Clearance or the outbox; `CLEARANCE_API_URL` on `serve` must be https unless `CLEARANCE_API_ALLOW_HTTP=1` (the new Go-only opt-in; the caller's bearer token goes to it; `api` only names the URL and is unchanged); the docs say the distinct union of paths must reach `minPathsTouched`.
- Go-only on purpose (the decision was to fix it in Go only): `src/autopilot/preflight.py` and the Python gateway are unchanged, so `PORTED.json` and the `gen_gateway_*` replays are untouched; the difference is recorded in `docs/admin/go-gateway.md` (Preflight section and the S3 differences list) and `gateway/envtable.json` (`CLEARANCE_API_URL`: `serve,api`). Tests: `gateway/internal/core/outcomes_test.go`, `gateway/internal/dispatch/preflight_paths_test.go`.

### Fixed (Python gateway: a PR now refuses the agent definition's `denyPaths` on every path, as Go's `EnsurePR` does; strip I-48)
- `path_violations` had no caller on the PR path and `ensure_pr`/`open_pr` took no deny list, so only `airframe.configure` (autopilot#120) refused a protected path: `airframe.apply`, `repo.pr.open`, `repo.pr.open_upper`, `glidepath.cicd.propose` and `xr.request` did not. `open_pr` and `ensure_pr` now take `deny_paths` and call one check (`github_pr.check_deny_paths`, over `engine/scope.path_protected`) before any request: `GH-PATH` `'<path>' is a protected path` with Go's hint, for the path, a directory or file it would replace, or a file it would be written under, without case; a path that is not normal is `GH-FILES`. The baseline list always applies (alone where the definition is not known). `hangar_handlers` hands each tool the calling agent's `denyPaths`; configure's explicit check now calls the same function.
- Review (CodeRabbit): `**` now crosses a newline (Python `re.DOTALL`; Go `(?s)` in `globRegexp`), the ancestor test treats `[` as the literal `_glob_body`/`globBody` treat it as (Go `hasWildcard`), and Python refuses control characters (`GH-FILES`) and file-system-odd names (`GH-PATH`, Go's `oddName` message) as Go does. Go's change is only those two one-line fixes; its control-character refusal in `checkInput` already closed the newline hole in practice.
- `testdata/writes.json` regenerated: five cases (protected path, CODEOWNERS in any case, a path not normal, `..`, absolute) are no longer Go-only. `PORTED.json` re-recorded.

### Added (`airframe.configure`: change an existing app's chart values through one reviewed PR; strip W-45)
- New tool `airframe.configure` (T1, `autopilot/airframe_apply.py`; Go: `gateway/internal/airframe/configure.go`, `gateway/internal/backends/airframe_configure.go`). Arguments `app`, `env`, `values` (a chart-values patch) and optional `replace`. It finds the `glidepath/envs/` file whose `envName` is `env` (the file name is only a path), validates the patch and the merged file against the AppSpec's `chartValues` schema, merges (header and other keys kept; lists of named entries such as `slos` append by `name`, a same-name entry with other content is `CONFIGURE-CONFLICT` unless `replace: true`) and opens exactly one PR for a person to review, on a branch derived from the change so a retry returns the same PR. Result shape is apply's and `repo.pr.open`'s (`repo`, `pr`, `commit`, `branch`, `paths`).
- `pr-*` previews (their values are `glidepath/pr-env.yaml` on that PR's own branch), `agent-*` and Flight environments (`gitops-<app>`, human merge) are refused with a hint. It is a bundle `pr_tools` entry and scoped by R023 from its `app` argument: no new rule. Same limits as apply: `profile.airframe.apps`, `repos.allow` (the Go gateway checks it itself), GETs and the PR-creating POSTs only, no push to an existing branch.
- Why a new tool and not an `apply` mode: `apply`'s argument is an AppSpec and R023/R025 read `spec.app` and `proposeFlight`; a patch to an existing file has none of its steps, branches or Flight half. A tool with a top-level `app` is scoped by the existing rule with no change to the bundle's rules.
- Go parity: 44 `airframe.configure` cases generated from the Python tool (`tools/gen_gateway_airframe.py`) and replayed by `TestAirframeToolsEqualPython` with the exact requests; Go differs only in the branch (a part of the session added), in reading the repository's default branch, and in writing lists indented under their key.
- Review fixes: the change's PR is looked up before the file is read (a retry is resumed, never refused as a conflict or a divergence after the base moved); the file is read at one commit and the branch is built on it (`ensure_pr`/`open_pr` take `base_sha`, new `base_sha()`; Go `OpenPRInput.BaseSHA`, `BaseSHAIn`, `ReadFileAt`), so a commit landing in between is not written over; the written path is checked against the agent's `denyPaths` (Python gets them from the definitions, `hangar_handlers(b, definitions)`); the README lists configure's requirements on their own row.
- Review round 2: a retry's ownership check carries the `Hangar-Merge: person` trailer of a critical-key PR (Go `FindPRIn` got the bare metadata); the PR's base branch is the one the commit was read from (`BaseSHAIn` returns both; a changed default is `GH-BASE`); a directory listing of 500 entries or more is refused as possibly cut (`CONFIGURE-TOO-MANY`); a merged PR is always judged against a fresh base read, also when `ensure_pr` finds it, and a deleted env file is `CONFIGURE-SUPERSEDED`; a patch that changes nothing is `noop` before the whole-file check.
- Review round 3: configure compares with a type-strict equality (`_same` / `StrictEq`): a bool equals only a bool, so a file's `true` is no longer "the same" as a patch's `1` (a conflict, not a noop); mappings and lists recurse by the same rule; 1 and 1.0 stay equal in both gateways. `plPyEq` and apply's merge are unchanged.
- `SLORefusalHint` (the `xr.request` SLO refusal) names `airframe.configure` for a static lower environment instead of `repo.pr.open`, keeping the `pr-*` wording.

### Fixed (Go gateway: the `xr.request` SLO refusal hint named a file that does not exist for the environments it serves)
- The hint pointed at `gitops-<app>/<cluster>/<env>/values.yaml`, but `xr.request` serves only lower (Ground) environments, whose chart values live in the app repository at `glidepath/envs/<env>.yaml` (Glidepath ADR-0018/0019); the gitops repository holds only Flight environments. The hint now says to declare the SLO under `slos:` there, as a pull request with `repo.pr.open`. Text only: the refusal (`sloRequestsOpen` false) is unchanged. The hint does not name `airframe.validate`: the gateway image has no handler for it.

### Fixed (Go gateway: the protected-resource metadata its 401 advertised was not served; strip I-40)
- The 401's `resource_metadata` now names the RFC 9728 URL (`/.well-known/oauth-protected-resource/mcp` for a resource at `/mcp`, computed from `AUTOPILOT_RESOURCE_URL`), and the gateway serves the metadata there, at the root `/.well-known/oauth-protected-resource`, and at the `/mcp/.well-known/oauth-protected-resource` form earlier builds advertised (which 404'd). A client that could not read the metadata fell back to `POST /register` on the MCP host and reported "Dynamic Client Registration rejected (HTTP 404)".
- The 401 body is JSON that says a bearer token is required and that the authorization server does not support dynamic client registration, pointing at the README's "Signing in as a person". The same body answers a missing and a rejected token. The Python gateway (the deployed one) already served the RFC path; the apron route is what hid it.

### Changed (re-vendored airframe's contract at dc5ffa6; the Go schema validator reads `\s` outside a character class)
- `schemas/appspec.schema.json`, `schemas/airframe-contract.json` and their Go copies are airframe `dc5ffa6` (adds the Dex `spec.checkRide`; the SLO metric and filter fields gain `pattern` restrictions). `AIRFRAME_REF` in `gateway-go-image.yaml` moves with them.
- Go gateway, `xr.request` SLOs: refused (`XR-KIND`) for now. The SLO composition (airframe v0.3.176, `compositions/slo/composition.yaml:305,328`) scopes every query to the XR's own namespace, meant to be the environment namespace; an `xr.request` XR is applied into `app-<app>-cicd`, so such an SLO would read no data. The refusal says to declare it under `slos:` in `glidepath/envs/<env>.yaml` in the app repository instead (see Fixed below). The gateway no longer writes a `namespace=` matcher (the composition forces it and refuses one); the matcher checks (`namespace`/`__name__` refused, the contract's own filter pattern, one namespace per SLO) stay, unit-tested, for when `xr.request` can place an SLO in an environment namespace. Python is unchanged: it opens the PR for the same request and validates none of this.
- Go gateway: `definitions.compile` now maps `\s` outside a character class to Python's Unicode white space (and `\S` to its negation) instead of panicking, so the AppSpec schema loads. `\S` inside a class still panics (no faithful RE2 form). `testdata/pattern_parity.json` (written by `gen_pattern_parity.py` running Python `re`) holds Go to Python's answers for every `\s` pattern in the schema.

### Changed (Go gateway: two ported Python defects fixed before the cutover; listed as differences in `docs/admin/go-gateway-release.md`)
- `CheckQuestion` trims options before it checks for duplicates, so `["prod", " prod "]` is refused (`HR-OPTIONS`) instead of stored as two `prod`.
- `human.answer` is recorded once when the inbox save fails and the answer is retried: the record is reused (same request, person, route and text) instead of written again.
- Not changed: `RecordFromRuns` still leaves `PathsTouched` empty, because no upstream data carries the paths at that point (see the release doc, open decisions).

### Added (A-9 S6: the read API, the Prometheus endpoint and the OTLP logs in the Go gateway)
- `autopilot-gateway api` (Go, off by default, not deployed) is the read API: agents, sessions, a run's result, the run tree, the human inbox, the trigger history, the runtime catalog
  and the contract, over a read-only connection that takes no writer lock and has no statement but `SELECT`. 939 recorded Python cases (17 callers: an admin, a session's own person,
  a member of an owner group, an unrelated person, an unauthenticated and a bad-token caller, a workload, delegates acting for people, a notifier) are answered equal by the Go API over a real Postgres.
- Who sees what is decided in one place and scoped in the query itself. A delegate may assert a person and nothing else may; the person must be a principal form. A person's groups come from
  Tower's catalog (cached 60 s) and fail closed: an outage leaves a person with their own sessions (`X-Autopilot-Owners: unknown`), never an auditor's view and never a team's.
  The same directory now resolves an agent's owner group for the inbox and person controls of `serve` (S3 left it as nobody).
- Every list is bounded (limit, validated cursor, deterministic order, a branch per team agent so no query scans history), a request is bounded in size, time and concurrency, and answers carry
  `Cache-Control: no-store`. `serve` creates six indexes at start (`gateway_sessions_*`, `gateway_events_*`) that the read API's queries use; each query's index is named in `docs/admin/go-gateway.md`.
- `METRICS_PORT` serves the trigger counters (Python's twelve series, byte-equal exposition, plus four Go-only) and `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` the logs (Python's request shape; https unless
  `OTEL_EXPORTER_OTLP_LOGS_ALLOW_HTTP=1`; bounded queue; credentials, prompts and request bodies redacted before queueing).
- After an independent review: a lossless `<time>|<id>` cursor (ties no longer vanish between pages), the C collation for every text time, `truncated` on a cut-off run tree and inbox, a cached `/readyz`, the role checked at start (a writer's DSN does not start), wider log redaction, auditor/notifier globs that cannot match everyone, run identities of both forms excluded from delegates, `BACKSTAGE_ALLOW_HTTP` (https by default).
- `tools/gen_gateway_readapi.py` generates the fixtures; the drift guard watches `read_api.py`, `api_serve.py`, `metrics.py`, `otlp_logs.py` and `engine/runtimes.py`.

### Added (A-9 S5c: the Airframe tools in the Go gateway)
- The Go gateway (`gateway/`, off by default, not deployed) carries `airframe.capabilities`, `explain`, `plan`, `status`, `describe`, `verify`, `apply` and `xr.request`
  (`airframe.validate` has no handler, as in the Python deployment). The planner, the contract tools and the state tools equal Python's over 284 and 169 recorded cases;
  `xr.request`, `airframe.apply` and the repository methods they call (`commit_xr`, `pr_paths`, `repo_ready`, `onboarding_prs`, `find_pr`, `ensure_pr`) over 75, with exact request lists.
- `xr.request` is stricter than Python on purpose: six kinds, each with its XRD's own fields (no `compositionRef`, `providerConfigRef`, `writeConnectionSecretToRef`, `managementPolicies`, chart source...), cloud names and references bound to the app,
  private database ranges only, names that start with `<app>-`, one YAML document read back strictly; never an `Agent` XR. Every call is scoped by the gateway itself (`profile.airframe.apps`, `repos.allow`, `proposeFlight`) before any request.
  The GitHub closed list is ten requests (the pull request's files); the Kubernetes reads are a closed list of the contract's plurals, namespaced. No cluster write was added.
- Settings: `AIRFRAME_ENABLED`, `AIRFRAME_CLUSTER`, `AIRFRAME_UPPER_CLUSTERS`, `AIRFRAME_TENANTS_REPO`, `XR_REQUEST_ENABLED` (default `GITHUB_PR_ENABLED`) and Go's `AIRFRAME_OWNER`. The rule that `GITHUB_PR_ENABLED` needs `XR_REQUEST_ENABLED=0` is gone.
- After an independent review: the state tools take an environment's namespace from the platform's own labels (never a name joined from an argument); a cloud name belongs to the onboarded app with the longest name that starts it; an SLO's selectors are written by the gateway from `label: value` pairs; deleting or emptying data, a region, a network, a chat channel, a size and a consumer count are platform settings (`XR_*`); a second session's request for a pending file is refused; the field tables are tested against vendored XRDs. The GitHub closed list is eleven requests.
- After a second review: no ownership rests on a prefix of an app's name. The state tools read in a namespace only once its Namespace carries `hangar.io/app` for the app (one Namespace GET added to the Kubernetes list; Applications only from the Argo CD namespace); an SLO's `namespace` matcher is written by the gateway into every filter, and the agent selects on a closed list of labels (`XR_SLO_LABELS`); a pending XR request is decided by the files of an open pull request of the same app and name, and a crowded repository no longer refuses every request.
- `airframe.apply` uses the canonical repository its scope check returned everywhere and stops on a foreign branch; an environment named `cicd` or `...-cicd` is refused.
- `agents/coding-agent.yaml` gets `airframe: { apps: ["*"] }` (it is granted `xr.request`; equal to Python's unscoped behaviour, an owner's decision at cutover). `docs/admin/go-gateway.md` has the section.


### Added (A-9 S4: the agent definition set in the Go gateway)
- The Go gateway (`gateway/`, still off by default and not deployed) owns the agent definition set: it reads the bundled `agents/` and the Agent XRs,
  validates every definition against the JSON schema (a Go validator over the embedded schema, in Python's error order and words), decides each pin
  (`from_pin`: name, owner, workload identity, no bundled name), keeps the live set (replaced whole while serving: `Gateway.SetDefs`) and publishes the
  whole set to the policy core with `PUT /v1/definitions` through the Clearance Go client (v0.44.0): pins, rejections and the bundled definitions,
  atomic from the gateway's side, idempotent, never shrunk by a read error, logged with counts and a digest. `AGENT_XRS_ENABLED` and
  `AGENT_XRS_INTERVAL` are carried; a candidate's Preflight `document` is validated by the same schema (it answered 501 before).
- Differences from Python, each pinned in `gateway/internal/definitions/testdata/definitions.json` with a `go` and a `why`
  (`tools/gen_gateway_definitions.py` drives the Python loader over 337 definition files and 8 scenarios of its poll, 29 steps, 23 publish
  requests): YAML is read strictly (a repeated key, an anchor or alias, a merge key, a tag, `yes`, `0755`, `1:30`, `1e3`, a date, a control character,
  a file over 64 KiB are refused); a pattern's `$` does not match before a final newline; `20.0` is not an integer; the loader reads only the namespaces
  in the new required `AGENT_XRS_NAMESPACES` (Python lists every namespace), a 404 on the list is an error, and an empty list is believed only when it is
  given twice, and a deleted pin is not kept alive by another pin's outage; a pin must name a full commit id (not a branch or a tag), may not name a tool the gateway lacks, a `*/*`, `acme/*` or upper-case repository pattern, an app pattern of only wildcards, or a tier
  above `AGENT_XRS_MAX_TIER` (default `T2`). `docs/admin/go-gateway.md` lists each, the sources and precedence of definitions, the bad-definition and
  failed-reload rules, the publish contract and the loader's crash points.
- A pin is held to what an app team may have (the namespaces the loader lists are app teams' own): it may read only its own app's repository (checked before
  anything is fetched), its Glidepath apps, repository patterns, event keys and service account are its own app's, its tools are the platform's list
  (`AGENT_XRS_TOOLS`; default the read tools and the propose-only lower ones), its images the platform's; a published rejection reason names a rule and a place, never
  the file's content; an agent name belongs to its namespace's app (or is listed in `AGENT_XRS_NAMES`: `gate-reader=app-gate-api-cicd` at cutover), decided from the XR alone; nothing an XR writes is stored unless it has a pin's form; each namespace has its own share of the publish budget; a tenant is capped (32 XRs, 12 KiB a definition, 32 entries a list) and the publish size is
  checked before the live set changes. The live pin `gate-reader` is still accepted.
- The Kubernetes reader's path allowlist gains one entry: a list of one namespace's Agent XRs (GET, no name, no cluster-wide list).
  `pgstate.ReplaceDefinitions` replaces the stored set in one transaction.

### Added (A-9 S3: the human inbox, person controls and triggers in the Go gateway)
- The Go gateway (`gateway/`, still off by default and not deployed) carries the human inbox (`human.request`, the pending list,
  answering, expiry), the person controls (freeze, end, hold, release) and a person's run behind the `/v1` routes, with Preflight's
  cases and scoring, as the Python gateway does: only a person acts (a user, or a listed delegate naming one), never a run,
  and each control is an evidence record. The trigger scheduler, the event bridge (the stream, the catch-up from the saved cursor
  with `Last-Event-ID`, the storm brake, the history) and the reconciliation sweep run when `SCHEDULES_ENABLED` and `EVENTS_ENABLED`
  are set, over a ledger in the gateway database that makes a trigger fire once across restarts, replays and a crash between the
  claim and the session. `serve` no longer refuses `EVENTS_ENABLED`; it reads `AUTOPILOT_DELEGATES`, `AUTOPILOT_ADMINS`,
  `RECONCILE_SECONDS`, `RECONCILE_WINDOW_HOURS`, `RUNTIME_IMAGES_EXTRA` and `PREFLIGHT_CASES_DIR`. The replay now takes the 31
  triggered `session.open` lines. A candidate definition `document` is refused (501) until the definition schema is carried (S4).
- Beyond Python, on purpose: the gateway checks the grant the core makes for a trigger or a person's run, authenticates before it
  answers anything, makes a hold cover the open and the launch without ever waiting for the core, rate limits holds and runs, bounds the event bridge's client (no
  redirect, capped answers and lines, bounded backoff) and its topic matcher, repairs a session a trigger opened and never launched,
  and closes a session whose launch failed. `docs/admin/go-gateway.md` lists each difference, who may do what and the trigger crash points.
- `tools/gen_gateway_registry.py` also writes fixtures for the inbox, the controls, the rows they write and the triggers (matcher, keys,
  the bridge and the scheduler driven over a fake gateway), generated from the Python code.

- Round-6 review fixes of S3 (Go gateway only): an outage is no longer counted as poison (only a panic is; a hold store or a backend that is away for hours decides nothing and deletes nothing), a poison event whose run is recorded launched is decided `launched` and its run left alone, and the bound has a stated window (8 failures, each within an hour of the one before, the first and last 10 minutes apart; a third column `last_failed_at`). The saves of a session wait with their context (a hung save cannot block a person's end forever). The crash harness gained the faults it was missing (a person's end or freeze inside each save, the core unreachable, a delete that leaves the run, a 409, poison, a hold store down for 30 minutes, a check at every decision) and two real-goroutine `-race` tests (two deliveries of one key, an end racing the launch's save); ten mutations of the code were run against it and each is killed.
- Round-5 review fixes of S3 (Go gateway only): the crash-window test now drives the real code over a fault-injecting store, ledger and a
  stateful run backend (every durable call crashed at, for a plain launch, a hold, an end, a freeze and each class of backend answer,
  through the stream and through the catch-up). It found, and these fix: a run that outlived its `run_removed` marker (a takeover now
  closes the session, deletes the run and confirms it gone before deciding); a hold not read before a resumed create; create errors
  treated as final (a 409 on the session's own name is the run, a timeout or 5xx is resumable and deletes nothing, only a 4xx releases
  the name); a session a person ended before it was tied to its ledger row being followed by a fresh one; a stale save overwriting a later
  one (saves of a session are ordered); a holds reload overlapping a hold write (one lock with context-aware waiters, store calls bounded);
  a poison event blocking the cursor forever (decided `launch-failed`/`CT-POISON` after 8 attempts over 10 minutes, counted on the row, run
  resolved first). Go-only: two columns on the trigger ledger (`failures`, `first_failed_at`), with defaults. The rollback note is in
  `docs/admin/go-gateway.md`.
- Round-4 review fixes of S3 (Go gateway only): a trigger's takeover decides only from facts recorded durably when they happened, never from
  the clock or a missing field: a person's end is written with the close (who, when, which control), a session closed with no reason is
  never launched, the run's name is saved before the run is made and "created" right after, a run a hold took away is recorded as removed
  (with the reason) before the row is decided, and a run backend that cannot be asked leaves the trigger resumable instead of closing the
  session of a run that may exist. The holds copy is loaded at start and every triggered open and launch fails closed while it is not.
  Difference from Python: a session row carries three Go-only keys (`launched_at`, `close_reason`, `run_removed`), omitted when empty;
  Python ignores them and drops them at its next save of the session. The doc's crash-point table is written from the code and walked by a test.
- Review fixes of S3 (Go gateway only): a trigger records the session it opened in its ledger row before it launches, so a stale claim can
  never launch a second run; a trigger dedupes only onto a session it opened; a frozen session and a held agent start no run; freeze and end
  answer one 404 for an unknown and a foreign session; delegates are named by where they run (no `*`, no wildcard namespace, never a run, a
  header with one clean `user:` name); every `/v1` route checks the token before the body; `RECONCILE_WINDOW_HOURS` is at most 696;
  `GLIDEPATH_API_URL` is https unless `GLIDEPATH_API_ALLOW_HTTP=1`; a child spawned while its parent is being closed is closed too.

- Second review round (Go gateway only): a claim that is still `claimed` is taken over at once and resumed (never answered as a duplicate), so a
  trigger is neither dropped nor fired twice in any crash window; a taken-over session that names a run that was never made gets its run; a
  session records when its run was made (`launched_at`); an outcome that could not be written is written as it was; a hold is kept in memory
  so a stuck database cannot stall opens and launches; a workload definition with no service account is refused as a trigger.

### Changed (A-9 S3 hardening of S2: a candidate's image and a run's pod)
- A Preflight candidate's runtime image must end in `@sha256:` and 64 lowercase hex digits, an empty allow-list refuses every
  candidate (the Python gateway allows any registry) and a glob matches the whole image, so a bare prefix no longer matches across a
  path boundary (Go gateway only).
- A caller acts as a run's session only with a token bound to the run's pod: `auth.Workload` carries the token review's
  `authentication.kubernetes.io/pod-name` and the run's pod must be the composition's Sandbox name (`agent`). A token minted for the
  bare service account is that service account and nothing more. A token without a pod binding still authenticates (Go gateway only).

### Added (A-9 S5b: the Glidepath and repository tools in the Go gateway)
- The Go gateway (`gateway/`, still off by default and not deployed) now has handlers for every `glidepath.*` tool (reads, the
  live watch, `run.rerun`, `run.cancel`, `promote`, `rollback`, `cicd.validate`, `cicd.propose`), `repo.file.get`, `repo.pr.open`,
  `repo.pr.open_upper` (with the `cicd.yaml` check) and `argo.sync.lower`, each the Python behaviour for the same inputs: the same
  arguments, result shapes and clipping, refusals, `GitHubError`, `GlidepathError` and `ArgoSyncError` text and class, and the same
  receipt on the outcome. `GITHUB_PR_ENABLED`, `GLIDEPATH_API_URL` and `ARGO_SYNC_ENABLED` are no longer refused at start.
  `ensure_pr` and `find_pr` (for `airframe.apply`, S5c) are built and tested but no tool calls them yet.
- Decided again by the gateway, from the session's grant and the agent's definition, before any request: the repository
  allowlist, the glidepath app allowlist, protected paths (in any case), a lower tool on a release repository, the tool's grant and tier,
  and the owners the deployment names. The GitHub requests the gateway can send are a closed list of nine (GET and POST only: no
  merge, review, delete, protection change or move of a ref), the glidepath-api and Kubernetes ones too; branch names, paths, titles and
  every glidepath argument are validated before a request exists (fuzz targets with independent oracles for each builder).
- Credentials are the gateway's projected tokens, re-read per call, and one installation token per call from Glidepath's broker, never
  kept; an upstream that echoes a credential cannot put it in an error; no redirect is followed.
- A write whose answer is lost says the write may have been made, and a pull request is looked for once before anything is said;
  a replayed call opens no second pull request, starts no second run (the idempotency keys) and asks for no second sync.
- Differences from Python, each pinned in the fixtures with a `why` (`docs/admin/go-gateway.md`): `BROKER_URL` has no default
  (Python's names a lab Service), `GITHUB_OWNERS` (Go only) names the owners, `GITHUB_PR_ENABLED` needs `AGENT_XRS_ENABLED=0` and
  `XR_REQUEST_ENABLED=0`, `ARGO_SYNC_ENABLED` needs `ARGO_ENABLED`, stricter names, paths and titles, an `@mention` in text that
  goes to a pull request is defanged, a 120 s watch is cut to the call's deadline, and a read answered 429 or 5xx is tried again.
- After an independent security review: one lower-case canonical spelling of a repository for every check, request and receipt
  (`o/GITOPS-x` is a release repository); a file is never written where the base has a directory (the base's contents are read) or
  above a protected path; the base is the default branch and heads are under `agent/`; a resumed branch must carry this session's trailer;
  `GLIDEPATH_API_ALLOW_HTTP` and `BROKER_ALLOW_HTTP` (Go only, off) are needed for plain http, and a token under 12 characters is refused;
  pull request text neutralises mentions (also after a backtick), `#n` references, closing keywords, HTML comments, raw HTML and images;
  `argo.sync.lower` is scoped to the definition's apps. A ninth GitHub request (`GET /repos/{owner}/{repo}`, the default branch).
- `tools/gen_gateway_writes.py` (called by `tools/gen_gateway_registry.py`) writes the equivalence fixture (320 cases) by driving the
  Python handlers over canned upstream answers; the drift guard now watches `glidepath_api.py`, `glidepath_live.py`, `github_pr.py`,
  `argo_sync.py` and `cicd_propose.py`.

### Added (A-9 S5a: the read backends in the Go gateway)
- The Go gateway (`gateway/`, still off by default and not deployed) now has handlers for `catalog.read` (`BACKSTAGE_URL`,
  `BACKSTAGE_TOKEN_FILE`), `argo.app.get` (`ARGO_ENABLED`, `ARGO_APP_NAMESPACES`, through the Kubernetes API), `app.api.get`
  (`APP_API_SERVICES`) and `artifact.put` and `artifact.get` (the gateway's own database), each the Python behaviour for the same
  inputs: arguments, result shape and clipping, refusals, `ReadError` text and class. `BACKSTAGE_URL` and `APP_API_SERVICES` are no
  longer refused at start; a bad value of any of the five settings stops it.
- Stricter than Python, on purpose, each pinned in tests and listed in `docs/admin/go-gateway.md`: a redirect is never followed
  (Python follows one for the catalog and the API server and sends the bearer token to the new host), an application API path is
  refused for an encoded control character, a malformed `%` escape, a dot segment before a `;` or a trailing newline, artifact content
  with a NUL is refused, a session with no task has no artifacts, and the catalog answer is capped at 4 MiB. `app.api.get` paths are checked on the decoded form (`/..%3b/`, overlong and look-alike encodings are refused), `argo.app.get` strips credentials from `repoURL`, refusals repeat at most 100 characters of an argument, and a put deletes only its own task's expired artifacts (the sweep purges the rest in batches). Every URL is a
  configured base plus a validated path, with a fuzz test for each builder.
- `tools/gen_gateway_reads.py` (called by `tools/gen_gateway_registry.py`) writes the equivalence fixtures by driving the Python
  adapters over canned upstream answers; the drift guard now also watches `airframe_api.py`, which `argo.app.get` reads through.

### Added (A-9 S2: runs, the run tree and run identity in the Go gateway)
- The Go gateway (`gateway/`, still off by default and not deployed) creates, reads and deletes AgentRun XRs, spawns and closes
  runs, launches and finishes them (`run_finish`), closes a session with its runs (`session_close`), keeps a run's answer
  and its warnings, and its expiry sweep deletes runs and writes the backstop outcomes, as the Python gateway does. A run's
  own tool and model calls are made as its session (`acting_as`), only for the run the session names and only from the workload
  identity that run has. The replay now takes the 35 `session.spawn` lines and the 8 acting lines it skipped.
- The Go gateway also checks the core's spawn grant against the parent before it creates a child (a child can never be wider
  than the parent has left), saves a run's name before it creates the run so a crash leaves a session the sweep cleans, and
  refuses a second launch of a session. `docs/admin/go-gateway.md` lists each difference from Python and each crash point.
- `tools/gen_gateway_registry.py` also writes fixtures for the limit rules, the AgentRun manifests, who acts as a session,
  the run results helpers, the operations that end a run and the Preflight clamp, generated from the Python code.

### Changed (A-9 S0: the Go gateway is level with the Python one, and a guard keeps it so)
- The Go gateway (`gateway/`, still off by default and not deployed) now does what the Python gateway does on the part it
  carries: the decision path asks the core for 1 s per attempt (`CLEARANCE_CORE_TIMEOUT`), workload tokens are checked for
  `AUTOPILOT_RUN_AUDIENCES` (default `autopilot`), a backend failure is logged and its evidence is on the outcome record, a
  write's effect carries `merge` and `needsPerson`, and a session's `signals` survive a load and a save. Its Clearance client
  is v0.44.0 (it was v0.31.0). `docs/admin/go-gateway.md` says what changed and what each later slice still has to port.
- Drift guard: `gateway/PORTED.json` (written by `tools/gen_gateway_ported.py`) holds the hash of each Python file the Go
  gateway ports; `tests/test_gateway_go.py` fails when one changes until the change is ported or confirmed not to touch what
  Go carries. Every Python file under `src/autopilot` must be classified, so a new module cannot be forgotten.

### Removed (R-10e: the `clearance` aliases retire)
- The vendored `agentrun_compose.py` matches airframe's R-10e `compose.py` (airframe#147): run pods get `AUTOPILOT_URL` and
  the `autopilot`-audience token only, and the gateway Service is `autopilot-gateway`.
- The `CLEARANCE_*` names of the settings the gateway owns (`CLEARANCE_EPHEMERAL`, `_AGENTS_DIR`, `_RESOURCE_URL`,
  `_OIDC_*`, `_AUDIENCE`, `_EXPIRE_SECONDS`, `_DELEGATES`, `_ADMINS`, `_GATEWAY_URL`, `_ISSUER_URL`) are no longer read as
  fallbacks. One that is still set is refused at start (Python and Go gateways), naming its `AUTOPILOT_*` replacement.
  `CLEARANCE_CORE_URL`, `CLEARANCE_CORE_TOKEN_FILE` and `CLEARANCE_API_URL` address Clearance and keep their names.
- The gateway accepts run-pod tokens for the `autopilot` audience only (`AUTOPILOT_RUN_AUDIENCES` defaults to `autopilot`;
  it was `autopilot,clearance`). The `clearance` audience is still `AUTOPILOT_AUDIENCE`'s default, which is the audience of
  Tower's foreign tokens and the core's, but in-cluster workloads are checked for `autopilot` alone. A cluster that still
  runs a pre-R-10b runtime image (runtime-v0.1.3 and older read `CLEARANCE_URL` and `clearance-token`) sets
  `AUTOPILOT_RUN_AUDIENCES=autopilot,clearance` until it is re-pinned.
- The runtime reads `AUTOPILOT_URL` and the `autopilot-token` file only (no `CLEARANCE_URL` / `clearance-token` fallback):
  the next runtime release. Needs Airframe's function-agentrun that no longer sets the old names, or one that sets both.

### Changed (A-11 pins)
- CI and `pyproject.toml` pin Clearance v0.44.0 (`propose` and bulk resolutions). `GLIDEPATH_REF` is `main` again (glidepath#242, contract v2, merged).

### Added (A-11, the `propose` scope: agents propose the Flight half, a person merges it)
- Owner decision 2026-11-12: when asked to configure an app, the agent configures every environment named, and a person approves
  anything that touches prod. Glidepath's contract version 2 adds the `propose` scope class; this repo's side (docs/admin in
  Glidepath's contract.md has the whole design):
  - **`airframe.apply` takes `proposeFlight: true`** and then opens the Flight half, the `cicd-flight` step (Flight environments and
    the release step in cicd.yaml, checked by glidepath-api as an agent's change) and the `gitops` step (the Flight values, merged into
    `<cluster>/<env>/values.yaml` once each exists, `waiting` before), as PRs marked for a person to merge: a `Hangar-Merge: person`
    commit trailer, a "Needs a person to merge" PR body, `merge: person` and `needsPerson: [paths]` in the result and the receipt,
    and step status `awaiting-merge`. A field that stays human in the Flight change (GP-SCOPE-001/002/003) makes that step a `humanStep`
    instead of failing the call. Without `proposeFlight` the Flight half is reported in `humanSteps`, as before.
  - **R025** (`policy/hangar/bundle.json`): a call with `proposeFlight: true` is refused unless the definition sets
    `profile.airframe.proposeFlight: true` (new in the agent-definition schema, byte-identical to Clearance's). `app-provisioner` sets it
    and its instructions pass it; so does `parachute` (owner decision 2026-11-12), whose `repos.allow` gains `jfillman/gitops-parachute` for the Flight values PR. Opening the PRs stays T1: opening changes nothing, the person's merge is the control; no T2 sibling.
  Both definitions' instructions (within 1500 chars) keep the person informed while a run waits: the `human.request` names the PR link, what merging it does and what comes next; a detected merge is said (which PR, by whom if reported) before `airframe.apply` is called again; the final report lists every PR as merged or open (`tests/test_airframe_apply.py` asserts it). `policy/hangar/bundle.json` is version 1.2.0.
  - `glidepath.cicd.propose`: a change glidepath-api reports as `needsPerson` (a Flight environment added or changed, a release
    step into one, a new environment's cluster) is opened with the same mark (`Hangar-Merge: person`, `merge: person`,
    `needsPerson: [cicd.yaml]`).
  - **R021** refuses a `propose` field on a file-writing tool (`repo.pr.open`), which cannot mark its PR: rule `GP-SCOPE-004`,
    hint naming `glidepath.cicd.propose` and `airframe.apply`. The bundle names Glidepath contract versions 1 and 2; version 2
    needs a Clearance with `propose` support (docscope) and the `merge`/`needsPerson` receipt fields.
  - The receipt lists of `glidepath.cicd.propose` and `airframe.apply` gain `merge` and `needsPerson`. Rollout: Clearance, then this
    (bundle, pin, definitions), then Glidepath.
### Changed
- Every agent and the runtime catalog pin `autopilot-agent-runtime` runtime-v0.1.7 (sha256:b5c9832f…): a clipped tool
  result now says it was clipped and how to narrow the call (A-11 b).

### Added (A-11, agent provisioning hardening)
- `airframe.capabilities {section: appspec}`: the AppSpec's top-level fields, required vs optional, how `config` and
  `overrides` map onto chart values, and one worked example (the parachute spec), derived from
  `schemas/appspec.schema.json` (under 12,000 characters, test-asserted). The default answer's `more` names it and now
  comes first (the default answer is ~19,000 characters, so the old trailing `more` was clipped away). The policy bundle's
  `section` allowlist admits `appspec` and the descriptions of `airframe.capabilities` and `airframe.plan` name it.
- Runtime: a clipped tool result ends with `[CLIPPED at N of M characters ... ]` and how to narrow (for
  `airframe.capabilities`: `section` or `kind`). Needs a new runtime tag and a pin bump in the agent definitions.
- `airframe.apply` merges into the files Glidepath's onboarding scaffolds (`glidepath/envs/*.yaml`, gitops `*/values.yaml`)
  instead of refusing `APPLY-EXISTS`: the plan's keys are deep-merged, the header comment and other keys kept. A key the
  plan sets that already holds a different value is `APPLY-CONFLICT` (naming the key paths).
- `airframe.apply` waits (`waiting`) while the app repo or `gitops-<app>` has an open `onboarding-resync` PR (the resync
  that CicdOnboarded=True does not wait for); `GitHubPRs.onboarding_prs`.
- Run results carry `warnings` (and the session outcome too): `airframe.plan` called more than 3 times, or
  `airframe.apply` answered ok but opened no PR (unless it ended at `agent-steps-merged`).
- `agents/parachute.yaml`: read `appspec` once, at most 3 plans, stop and ask (`human.request`) instead of proceeding with
  less than asked, wait for each merge in the same run, and end every stop with a resume prompt holding the AppSpec JSON.
  `ttlMinutes` 30 to 60 and `toolCalls` 60 to 80 so a run can wait for merges. `app-provisioner` is unchanged.

### Fixed
- The gateway publishes its bundled agents (`agents/`) to the Clearance core with the cluster pins (`PUT /v1/definitions`
  `bundled`: name, `AUTOPILOT_GATEWAY_VERSION`, document). Seen live on hangar-dev 2026-11-12: `parachute` opened
  gitops-hangar-dev-tenants#30 and `Clearance / agent-scope` failed AS004 "agent definition 'parachute' is not in this
  deployment", because since R-3 the core (no `CLEARANCE_AGENTS_DIR` on Hangar) had only the pins. A gateway without the
  Agent XR loader publishes the set at start and retries until the core takes it (`DefinitionsPublisher`). A core that
  predates the field refuses it (400); the gateway then publishes the pins without it and keeps running.
  Needs clearance v0.42.0 (`bundled`; the pins `pyproject.toml`, `CLEARANCE_REF`, `uv.lock` name it). Roll out the
  core first, then this gateway tag.
  The Go gateway (`gateway/`) publishes no definitions and stays on its v0.31.0 `go.mod` pin.

### Added
- `agents/app-provisioner.yaml`: a general provisioning agent beside `parachute` (owner decision 2026-11-11). Same tools
  (`airframe.apply` and the reads), T1, limits and runtime pin as parachute, but `airframe.apps: ["*"]` and
  `repos.allow: ["jfillman/*"]`, so it stands up any app from an AppSpec. This RAISES authority over parachute's single
  app; unchanged bounds: PRs only, no merge or push, Flight half and `gitops-<app>` human-only, R021 field scope.
  `examples/app-provisioner.appspec.yaml`; tests show its R023 scope admits another app and parachute's still refuses one.

### Renamed (R-10a)
- The settings the gateway owns are `AUTOPILOT_*` now: `CLEARANCE_EPHEMERAL`, `_AGENTS_DIR`, `_RESOURCE_URL`,
  `_OIDC_ISSUER`, `_OIDC_AUDIENCE`, `_OIDC_JWKS_URL`, `_OIDC_USER_CLAIM`, `_OIDC_ALLOWED_USERS`, `_AUDIENCE`,
  `_EXPIRE_SECONDS`, `_DELEGATES`, `_ADMINS`, `_GATEWAY_URL` (read API) and `_ISSUER_URL` (Go gateway) become
  `AUTOPILOT_<same suffix>`. The old names keep working for one release: the new name wins when both are set, and a
  legacy name logs one deprecation warning at start naming its replacement (`src/autopilot/settings.py`; the Go gateway
  has the same in `settings.go`). Unchanged: `CLEARANCE_CORE_URL`, `CLEARANCE_CORE_TOKEN_FILE`, `CLEARANCE_API_URL`
  (they address the Clearance product), the core-only refuse-list, and every audience value (R-10b). The images no longer
  set `CLEARANCE_AGENTS_DIR`: the default is `/app/agents`. Apron renames the Deployments' variables in the same release.

### Changed (R-10e)
- Every pinned runtime image moves to the re-released images that read `AUTOPILOT_URL` and the `autopilot`-audience token
  first (falling back to the old names): `autopilot-agent-runtime` runtime-v0.1.6, `autopilot-agent-base-python`
  runtime-base-python-v0.1.4, `autopilot-agent-langgraph` runtime-langgraph-v0.1.3 and `autopilot-agent-claude-agent-sdk`
  runtime-claude-agent-sdk-v0.1.3 (`agents/*.yaml`, `agents/skyport/*.yaml`, `runtime/catalog.yaml`, the gateway test
  fixture, the README table). Nothing was left pinned to an older runtime.

### Changed
- Run-pod contract, backward compatible for one release (R-10b; Airframe's function-agentrun renders both sides):
  - The gateway accepts run-pod tokens for the `autopilot` audience as well as `clearance`. `AUTOPILOT_RUN_AUDIENCES`
    (comma list; default `autopilot,` + `CLEARANCE_AUDIENCE`, so `autopilot,clearance`) names them, and the TokenReview
    asks for all of them and accepts a token carrying any.
  - The runtime reads `AUTOPILOT_URL` first and falls back to `CLEARANCE_URL`; it uses the `autopilot-token` file
    when the pod has one, else `clearance-token`. A pod rendered before the new function still runs.
- The gateway image carries only the platform's core definitions (`agents/*.yaml`). `agents/skyport/` was copied in but never loaded; it stays in the repository until those agents move to their own repo.

### Added
- `airframe.apply` (A-3; T1; [README](README.md), "airframe.apply and the parachute"): the planner's change set opened as
  pull requests by the agents' GitHub App, one per call, each with a receipt (repo, pr, commit, branch, paths) that
  Clearance's provenance reads (`pr_tools` in the Hangar bundle, now 1.1.0). It opens the tenants-repo PR, then the app
  repo's (cicd.yaml checked by glidepath-api as an agent's change), resumes from GitHub after an interruption (branches
  are fixed by the plan; nothing is kept in the gateway), never opens the Flight half (cicd.yaml's Flight fields,
  `gitops-<app>`) and has no way to merge. `agents/parachute.yaml` is its definition; `examples/parachute-bad.appspec.yaml`
  is the seeded bad run. R023 scopes it by `spec.app`.
- Preflight (A-6; [docs/admin/preflight.md](docs/admin/preflight.md)):
  - `RunRecord`s from real runs (`record_from_run`: a run's result plus its evidence), checks per verifier in the case
    files, and the local harness `autopilot preflight run --case <id> [--seeded-bad | --run file | --all]`. The six
    Skyport cases have a scripted good run and a seeded bad run in `preflight/runs/`; CI runs `--all`.
  - `POST /v1/agents/{name}/runs` takes a `document` (a PR's candidate definition) and a `budget`: a Preflight run as a
    clamped task named `pf-<agent>-<fingerprint>`. `GET /v1/preflight/cases?agent=` lists an agent's cases and `POST /v1/preflight/score` scores the runs against the agent's cases and
    records the definition's result (`pass`/`fail`, cases) on its run records while it is unchanged.
  - The image carries `preflight/cases` (`PREFLIGHT_CASES_DIR`).
- The Go AI gateway, first slice (A-9; [docs/admin/go-gateway.md](docs/admin/go-gateway.md)): `gateway/`, one binary with
  `serve`, `conformance-control` and `version` (`api` exits "not ported yet"), on the official MCP Go SDK, Clearance's Go
  client, a streaming model proxy that never buffers a response, and the same gateway database. Off by default and not
  deployed: the Python gateway stays the gateway and the reference. Proven equal by the R-3 replay corpus (identical
  evaluations, decisions, spends, grants and record fields), the conformance harness, and a load test (p99 gateway
  overhead under 1 ms at 200 concurrent sessions). `tools/gen_gateway_registry.py` generates what it takes from the
  Python gateway; `tests/test_gateway_go.py` keeps the two in step. What remains is listed in the doc.
- Trigger durability (A-5; [docs/admin/trigger-durability.md](docs/admin/trigger-durability.md)):
  - The trigger ledger, `gateway_trigger_launches`: one row per (agent, trigger key), claimed before a triggered
    session opens, so an event or slot launches once across restarts, replays and the reconciliation sweep.
    A `pipelinerun.*` event is keyed by its routing key and PipelineRun, so two events for one run launch once.
  - The event bridge's cursor, `gateway_event_cursors`: saved after each event; on start the bridge catches up with
    `GET /v1/events/recent?since=<cursor>`, then resumes the stream with `Last-Event-ID`.
  - The reconciliation sweep (`reconcile.py`, `RECONCILE_SECONDS`, `RECONCILE_WINDOW_HOURS`): finished runs from
    glidepath-api's `GET /v1/runs` whose `pipelinerun.finished` never arrived are launched once, as `via reconcile`.
  - Prometheus metrics on `METRICS_PORT` (9090), among them `autopilot_trigger_missed_total{agent,result}` (the gap) and
    `autopilot_schedule_missed_total{agent}`; a PodMonitor, NetworkPolicy and PrometheusRule for apron in
    `docs/admin/monitoring/autopilot-triggers.yaml`.
  - `EVENTS_RABBITMQ_ENABLED`: reserved; the RabbitMQ source is designed, not built, and the flag refuses to start.

### Changed
- `xr.request` asks the broker for the tenants repo with no `app` (Glidepath broker, glidepath#236: it refuses that repo
  when an app is named), so it no longer 403s as `XR-TENANTS-TOKEN` once the broker allows the repo.
- `airframe.validate` is removed from every definition rather than restored to the image (it needs `airframe-validate`
  and helm); `tests/test_airframe_apply.py` fails a definition that names it again.
- The scheduler claims each slot in the ledger: a restart inside the grace window after a slot fired no longer fires
  it again, and a slot whose window passed with the gateway down is recorded `missed` (not run late).
- Event history outcomes carry `via` (stream, recent, reconcile); a replay of an event already kept is not written
  again; the bridge's history writes hold the gateway lock and commit.
- An event that matched while held, braked or refused stays decided: no later path launches it.
