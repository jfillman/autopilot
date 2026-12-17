<div align="center">
  <img src="docs/brand/autopilot-tile.svg" width="88" height="88" alt="Autopilot mark" />
  <h1>Autopilot</h1>
  <p><i>Any AI agent workload, bounded and audited.</i></p>
</div>

Autopilot is the sixth [Hangar](https://github.com/jfillman/hangar) product: it runs AI agent workloads with authority
that is bounded and every action on the record. This repo holds the **AI gateway** (the MCP surface agents call, sessions, the run
tree, budgets, tool dispatch, the model proxy: `src/autopilot/engine/`), the code that plugs Hangar into it and into
**Clearance** (`src/autopilot/`), plus agent definitions, the Preflight evaluation cases and the AppSpec planner.
Docs: [docs/](docs/index.md). Mark and brand files: [docs/brand/](docs/brand/README.md).

## The gateway here, Clearance in its own repo

Clearance is its own product and repo (https://github.com/jfillman/clearance): it decides and records; the gateway
enforces (Hangar's boundary of 2026-11-02, amending D16). Its core installs where there is no Airframe and no
Glidepath. Hangar's policy over the `glidepath.*` and `airframe.*` tools (R021 to R023 and their argument checks) is a
**policy bundle** that ships here, `policy/hangar/bundle.json`, beside the names Hangar passes the core,
`policy/hangar/core-env.json`; Apron deploys both to the core, which loads them from configuration (Clearance v0.29.0,
R-5) and reads R021's cicd.yaml scope from glidepath-api's `GET /v1/contract` at start. A Glidepath contract change
needs no Clearance release.

**R-5 (Built, live on hangar-dev since R-4):** the bundle replaces Clearance's compiled Hangar pack. `tests/test_hangar_bundle.py`
proves it governs exactly the gateway's Hangar tools (`hangar_tools.py`) and replays Clearance's golden corpus
identically; the suite's test core reads its scope from a glidepath-api stand-in (`tests/clearance_core/contractsrv.py`).

**R-3a (Built):** the AI gateway's Python moved here from clearance at v0.26.1, with its history (`git filter-repo`),
behaviour unchanged: `src/autopilot/engine/` is clearance's `server.py`, `dispatch.py`, `session.py`, `limits.py`,
`tiers.py`, `modelproxy.py`, `backends.py`, `profile.py` (and `schemas/agent-definition.schema.json`), `runtimes.py`,
`inbox.py`, `control.py`, `results.py` and `events.py`, and `tests/engine/` their tests.

**R-3b (Built, live on hangar-dev since R-4, 2026-11-03):** the gateway stopped deciding and recording in process. Every tool call,
model call, session open and spawn is an evaluation the Clearance core decides and records
(`POST /access/v1/evaluation`, through `clearance-core-client` pinned at clearance v0.31.0); the gateway applies the
spend the core names to its own session, acts only on an allow, and reports the result
(`POST /v1/decisions/{id}/outcome`). Its runtime records (`run.launch`, `run.delete`, `human.answer`,
`session.freeze`, `trigger.hold`; from R-3f also `run.finish`, `session.end`, `trigger.release`) go to
`POST /v1/records`. `engine/core.py` is the one module that talks to the
core. The gateway keeps its runtime state in its own database (`GATEWAY_DSN`) and has no evidence DSN; when the core
is unreachable it follows [the outage policy](#the-outage-policy). The deployment gate, PR provenance, definition
review and the GitHub App are the core's routes now, so the gateway serves none of them. Deployed at R-4: hangar-dev
runs gateway-v0.4.0 against clearance v0.29.0's core.

**R-3f (Built, live on hangar-dev since R-4):** the gateway adopts the Clearance core of v0.28.0 (the client pinned at
clearance v0.28.0). The core takes every record kind the gateway writes, so nothing
waits in the outbox for a core kind any more: `run.finish`, `session.end`, `trigger.release` and the outage policy's
`tool.call` (which now names the tool that ran) go to `POST /v1/records`. A person's run (`Gateway.run_agent`) asks
for `session.open` with `run: true` and `via`, so the core's record is clearance v0.26.1's (`opened to run via
<delegate>`). A handler's refusal after an allow (R001, HR-*, ART-*, GP-*) goes on the outcome as `refusal {rule,
message}`. The cluster-pinned definition set is published whole to the core (`PUT /v1/definitions`), which decides
each pin again and writes `definition.load`, `.unload` and `.reject` itself; the gateway writes none of them. The same
publish carries the image's bundled agents (`bundled`: name, gateway version, document), so the core knows every agent the
gateway can run (provenance's `Clearance / agent-scope` needs the definition). The
core registers the gateway with `"definitions": true` in `CLEARANCE_PROVIDERS`.

**R-3d (Built):** nothing imports the `clearance` package, and it is no dependency: not of the image, not of the
tests (it left clearance in v0.30.0). The only Clearance dependency is the generated client. What the tests compare
with clearance v0.26.1 (the tables it created, its read API's operations) is vendored in `tests/fixtures/clearance-v0.26.1-*`.
`tests/engine/test_boundary.py` fails on any `clearance` import under `src`, `tools`, `tests` or `runtime`, and on a
`clearance` requirement in `pyproject.toml`.

**A-1 (Built; not yet on hangar-dev):** the gateway is a conformant Clearance runtime provider
([docs/admin/provider.md](docs/admin/provider.md)). It passes `clearance conformance --role runtime` in CI, against
the released core image and the plain binary, through a test-only control interface (`autopilot-gateway
conformance-control`, off unless `GATEWAY_CONFORMANCE_CONTROL=1`, loopback only). The model proxy reports every
allowed model call's outcome as the gateway's provider, with `receipt.stream` saying whether it streamed. The MCP
tool `session_close` lets a session's own caller end it (owner-only; `session.end`, its runs deleted). The image
knows its own tag (`AUTOPILOT_GATEWAY_VERSION`), and the start line prints `provider=autopilot-gateway/<tag>`; the
core's `CLEARANCE_PROVIDERS` entry must carry the same version, since that is what every record names.

**R-3c (Built, live on hangar-dev since R-4):** the gateway serves its own read API, the `autopilot-api` Deployment
(two replicas, on the gateway's own database `autopilot-pg`, `gateway_*` only); Tower reads it through
`AUTOPILOT_API_URL`. `autopilot-gateway api` is
`gateway/internal/readapi` (`src/autopilot/read_api.py` is its Python reference), no longer clearance's `api.py`: the nine runtime reads the Go `clearance api` (clearance
v0.27.0) left for the gateway (agents with their trigger hold, sessions, a run's result, the run tree, the human inbox,
trigger history, the runtime catalog), ported with the same paths, parameters, answers, status codes and roles, and
its contract `contract/autopilot-api.json`. Clearance's reads (evidence, receipts, provenance, clearances, policy) are
clearance-api's; `/v1/contract` names it (`CLEARANCE_API_URL`). See [Running the read API](#running-the-read-api).

| Part | Where | What it owns |
|---|---|---|
| The Clearance core (a service) | `clearance core` (ghcr.io/jfillman/clearance), called through `clearance-core-client`, the release's published wheel pinned by sha256 (`pyproject.toml`: v0.74.0) | the decision (CEL rules, the core's and Hangar's policy bundle, scope, tiers, the narrow-only rule, spawn and open checks, the model decision), the evidence chain and its store, the cluster-pinned definitions the gateway publishes and their `definition.*` records, the deployment gate, PR provenance, definition review and the GitHub App |
| The gateway engine | `src/autopilot/engine/` (from clearance v0.26.1; R-3b adds `core.py`, `outbox.py`, `pg.py`, and the copied `auth.py`, `definitions.py`, `scope.py`) | the MCP surface over stdio and streamable HTTP (`server.py`), sessions, the run tree and `Gateway.expire` (`session.py`, `dispatch.py`), budgets and requested limits (`limits.py`), the tool registry and tier vocabulary (`tiers.py`), dispatch to backends (`dispatch.py`, the protocols and fakes in `backends.py`), the model proxy (`modelproxy.py`, streaming in `server.py`), agent definitions and their schema (`profile.py`), the runtime catalog (`runtimes.py`), the human inbox, person controls, run results and trigger history (`inbox.py`, `control.py`, `results.py`, `events.py`), callers' authentication (`auth.py`), the cluster pin set (`definitions.py`), the gateway's own database (`pg.py`) and outbox (`outbox.py`); `core.py` is the core's client |
| Autopilot | `src/autopilot/` | Hangar's tool implementations and everything around agents on Hangar: `glidepath_api.py`, `airframe_api.py`, `airframe_tools.py`, the planner `airframe_plan.py`, the AgentRun manifest `manifests.py`, `triggers.py`, `preflight.py`, the Hangar backends and fakes `backends.py`, the AgentRun store over the Kubernetes API `kube_runs.py`, the T0 read adapters `reads.py`, the deployable server `serve.py`, the vendored airframe files `vendor/`, `hangar_tools.py` (the `glidepath.*` and `airframe.*` tool specs: the gateway's registry, which `policy/hangar/bundle.json` governs), and `gateway.py`, which builds the Hangar Gateway: the engine's Gateway + Hangar's tools + a handler per tool + AgentRun as the run backend + the core |

```python
Gateway(definitions, store, core, auth, clock, packs=(HANGAR,), handlers=hangar_handlers(backends),
        runs=AgentRunBackend(backends.runs))       # what autopilot.gateway.hangar_gateway() does
```

A change to Clearance's policy (a rule, a re-vendored Glidepath contract) is a clearance release, deployed as the
core; the client pin here moves with it (`pyproject.toml` and `CLEARANCE_REF` in `.github/workflows/test.yaml`, which
builds the core the tests run against from the same ref, and the core container from its released image, or from the
same checkout while the pin is a commit). A new tool is a spec here (`engine/tiers.py`,
`hangar_tools.py`) and in the core's bundle. `tests/test_cicd_scope.py` checks the vendored Glidepath files against
glidepath.

### The outage policy

Decided 2026-11-02 (Hangar spec R-3). When the core is unreachable (a connection failure, a timeout, a 5xx: the
client's `CoreUnavailable`), the gateway:

| Call | Outcome |
|---|---|
| a T1, T2 tool call; `run.spawn`; a model call; a session open (MCP, a trigger, a person's run) | denied, rule `CORE-UNAVAILABLE`, with a hint; nothing runs, nothing is charged |
| a T0 read | denied the same way, unless `GATEWAY_OUTAGE_ALLOW_READS=true` |
| a T0 read with the switch on | runs if the gateway can stand behind it alone: a live, untripped session of the caller's that was granted the tool, budget left, and arguments that name no `repo`, `app` or `service` (scope only the core checks; those stay denied). It is charged, and written to the outbox as a `tool.call` record with `coverage: coverage-unavailable` |
| a person control (freeze, end, hold, release), a run's `run_finish`, a run deletion | takes effect; its record waits in the outbox |
| a human answer, a run launch | refused (the answer is not given, the run is deleted again): each stands only with its record |

The outbox (`gateway_outbox`, `engine/outbox.py`) is posted in order once the core answers: by the expiry sweep, and
before any new record, so nothing overtakes what waits. The client's timeout is 1 s per attempt (`CLEARANCE_CORE_TIMEOUT`; a 306 ms ledger write once cancelled a 250 ms request) with one retry
(a timeout, a connection failure or a 503; never a 4xx), and its breaker opens after 5 consecutive failures, so later calls are denied at once without a request (it lets one
probe through every 5 s). A core that answers but refuses a request (a 4xx, an unreadable answer) is a deny too,
rule `CORE-REFUSED`. `GET /healthz` shows the breaker (`"core": "closed" | "open" | "half-open"`).

Since clearance v0.28.0 (R-3f) the core takes every kind the gateway writes, so no entry waits for a core kind. The
`held` reason stays for a rolling upgrade (a client that does not list a kind holds it rather than send it), and a
`run.finish`, `session.end` or `trigger.release` row an older gateway held is posted by the next drain. An outage
read is posted as the core's `tool.call` record, naming the tool, `tier` 0, `coverage: coverage-unavailable`, and no
rule. The definition set is never in the outbox: the gateway publishes it whole (`PUT /v1/definitions`) after every
poll that changed it and on its first poll; a publish the core does not take (unreachable, or refused) is made again
on the next poll, whole. That call has its own client, a 5 s timeout and its own breaker, so a set of up to 256 pins
never trips the decisions' breaker. Held `definition.*` rows an older gateway wrote are deleted when the
gateway opens its database (they can never be posted: the core is their one writer).

Design, plan and diagrams: `../hangar/docs/autopilot/` (start at `README.md`).

## What is built and tested

`./.venv/bin/python -m pytest -q` runs 925 tests (A-7 on main with A-1, A-4 and A-5, clearance v0.31.0, 2026-11-04: 915 pass and 10 skip without `AUTOPILOT_TEST_PG` or a core container), no cluster needed, against a real Clearance core:
`tests/conftest.py` runs the unmodified clearance binary (`CLEARANCE_CORE_BIN`; CI copies it out of the released image at the
ref the client is pinned at; Clearance's source is not read) as
`clearance core --memory --insecure-dev-auth --max-clock-skew 0 --listen 127.0.0.1:0` (the tests run on a fixed
clock), reading its address from the core's "clearance core serving" log line and the chain it wrote from
`GET /v1/dev/records` (`tests/clearance_core/coreenv.py`). The Go replay reads Clearance's published `golden-corpus.jsonl` from `CLEARANCE_CORPUS_DIR` (CI downloads it from the pinned release and checks it against the release's `SHA256SUMS`). Three tests need more and skip without it:
`tests/test_gateway_pg.py` (`AUTOPILOT_TEST_PG`, a Postgres server for scratch databases) and
`tests/test_core_container.py` (`AUTOPILOT_CORE_CONTAINER_URL`, the released core image, unmodified); CI runs both.
One more skips without a gitops-cluster-dev checkout.

`clearance/...` paths below are in the clearance repo, under `src/clearance/`; `engine/...` paths are here, under `src/autopilot/engine/`.

| Piece | Where | What it does |
|---|---|---|
| Tool tiers and tripwires | `engine/tiers.py`, `autopilot/hangar_tools.py` | the registry the gateway dispatches against; T0 to T2 tools; T3 names are tripwires. The core's bundle names the same tools and tiers |
| Path and repo scope | the core (`internal/scope`); `engine/scope.py` for Preflight | traversal-safe |
| cicd.yaml field scope | `policy/hangar/bundle.json` (R021: the `cicd_scope_problems` document, its pointer rules read from glidepath-api's `GET /v1/contract` at the core's start; Glidepath's structural GP-SCOPE-002/003 rules as the bundle's invariants), evaluated by the Clearance core | an agent may change cicd.yaml in a PR within Glidepath's `open`/`tighten`/`human` field rules; a denial carries the `GP-SCOPE-00x` rule id and hint |
| Glidepath reads and run control | `policy/hangar/bundle.json` (`glidepath.*`, R022), `autopilot/glidepath_api.py`, `autopilot/gateway.py` (handlers), `agents/cicd-explainer.yaml` | six T0 tools over glidepath-api: runs, one run, step logs, `explain` (a failed run's knownFailures id, hint and field), releases, the contract; and two T1 writes, `glidepath.run.rerun` and `glidepath.run.cancel` (spec phase 3), which retire `pipeline.rerun`: a re-run sends an Idempotency-Key made from the session and the run, so a retried call starts no second run, and Clearance names the session principal so glidepath-api audits both identities. `profile.glidepath.apps` (globs; none listed means none) scopes them per agent, arguments must be valid path segments, and the adapter calls as Clearance's own identity, re-reading its token file every call. A 400/404 from glidepath-api (no such run, no archived log) comes back as data with its `GP-*` rule; a 401/403 is a denial with that rule |
| Glidepath live runs, release runs, evidence, tests, events and previews | `policy/hangar/bundle.json` (Clearance v0.24.0), `autopilot/glidepath_live.py`, `autopilot/glidepath_api.py`, `autopilot/gateway.py` | nine T0 reads over glidepath-api. `glidepath.live.list` is the runs in the cluster now (`runs.list` reads Results, finished runs only), summarised to each run's tasks and step containers; `glidepath.live.logs.get` is a running step's log (its last 256 KiB). `glidepath.live.watch` is the live stream as one bounded call: it follows one PipelineRun until it finishes or `timeoutSeconds` (1-120, default 60) passes and returns the run then and every task change it saw; a stream that cannot open (503 at a replica's limit) or drops is replaced by polling `live` every 3 s, so the answer is the same. `glidepath.releaseRun.get` follows a promote or rollback; `glidepath.evidence.get`, `glidepath.tests.list`, `glidepath.tests.report`, `glidepath.events.recent` (the app's CDEvents from glidepath-api's buffer) and `glidepath.previews.list` (preview environments, read only) round out the reads. Fleet-wide reads have no tool: agents are app-scoped |
| Glidepath release proposals | `policy/hangar/bundle.json` (`glidepath.environments.*`, `glidepath.promote`, `glidepath.rollback`), `autopilot/glidepath_api.py`, `autopilot/gateway.py` (`release_key`), `agents/release-proposer.yaml`, `tools/glidepath_release_smoke.py` | spec phase 4. Two T0 reads (the release plan; a Flight environment's rollback plan) and two T2 propose-only writes: `glidepath.promote` and `glidepath.rollback` start the app's release run, whose `open-release-pr` step opens the gitops PR with the platform's GitHub App, and a person merges it. Not capped by the tier ceiling (R007 admits propose-only at T1) but only for a definition that lists them. The Idempotency-Key is the session, app, target environment and cluster, and the source (or rollback target), never `dryRun` or the reason, so a retry replays and a dry run names the run the real call starts; `dryRun` goes as `X-Glidepath-Dry-Run`. A 422 (out of order, a Ground target, an ineligible target, admission) is a denial with glidepath-api's hint. `release-proposer` (gate-api only) holds these, the Glidepath reads, and nothing that reaches GitHub: no `repo.pr.open*`, `xr.request` or `run.spawn`, and zero GitHub, PR and child budgets; no tool in the registry merges or approves |
| Glidepath cicd.yaml changes | `policy/hangar/bundle.json` (`glidepath.cicd.validate`, `glidepath.cicd.propose`, a PR tool: `provenance.PR_TOOLS`), `autopilot/cicd_propose.py`, `autopilot/glidepath_api.py` (`validate_cicd`), `agents/coding-agent.yaml` | validate asks glidepath-api what a merge patch would mean (the cicd-validate check's verdict, every field it touches, the resulting file); propose asks the same and is refused with the GP rule when invalid, else opens one commit of cicd.yaml on the app's own repo as the agents' App, the verdict in the PR body, a human merges; its receipt names repo, PR, commit and path, so the agent gates vouch for it like `repo.pr.open`. A `repo.pr.open` that carries the app's root `cicd.yaml` gets the same verdict first (`cicd_propose.check_files`) |
| XR requests, application APIs, logs (A-7) | `autopilot/xr_request.py`, `autopilot/github_pr.py` (`commit_xr`), `autopilot/reads.py` (`AppAPIs`, `KubeArgo.get_app`), `autopilot/otlp_logs.py`, `tests/test_definitions_backed.py` | Built. `xr.request` opens one new XR request file on the tenants repo as the agents' App (the gateway builds the whole file; requestable kinds and lower environments only); `app.api.get` GETs an allowlisted application API with no credential; `argo.app.get` resolves an app's catalog name to its Applications by the `hangar.io/app` label; the gateway's log lines go to Loki through the OpenTelemetry collector; the AgentRun carries the run's tool grant in `limits.tools` (HANGAR_LIMITS). The done bar is a test: every bundled and Skyport definition names only tools a fully configured gateway backs, pins a catalog runtime that calls `run_finish`, and every Dockerfile base and CI service image is pinned by digest |
| Airframe reads | `policy/hangar/bundle.json` (`airframe.*`, R023), `autopilot/airframe_tools.py`, `autopilot/airframe_api.py`, `schemas/airframe-contract.json` + `autopilot/vendor/airframe_sidecars.py` (vendored from airframe, drift-tested), `agents/airframe-operator.yaml`, `tools/airframe_smoke.py` | seven T0 tools. `capabilities` answers from Airframe's contract bundle; `validate` runs airframe's own `airframe-validate` (a configured command or container, parsed from `--format json`) and returns AF-* rule ids, JSON pointers and hints; `explain` turns an AF-* rule, a condition reason or a knownFailures id into a description and fix; `plan` is the AppSpec planner; `status` normalises an app's or environment's XR conditions (reason, meaning, hint, observedGeneration against generation); `describe` joins an environment's XRs, the Argo CD Application syncing it (sync, health, revision per source) and its Rollout (phase, ready replicas, image); `verify` runs a kind's sidecar verify checks from the XR alone and returns anything needing a Secret, ConfigMap, port-forward or cloud CLI as `skipped` with the reason. The Kubernetes adapter is GET-only against a hard path allowlist (`catalog.hangar.io` XRs, `argoproj.io` applications and rollouts; no core group, no subresource, no watch), refused before any request is built, with the token and CA re-read every call. `profile.airframe.apps` (globs; none listed means none) scopes every call that names an app |
| Narrow-only limits | `engine/limits.py` | requested limits or a child can only narrow what they inherit |
| Agent definitions | `engine/profile.py` and its `engine/schemas/agent-definition.schema.json` (cluster-pinned definitions are still parsed by clearance's copy, `clearance/definitions.py`) | durable, schema-validated; baseline deny paths cannot be removed |
| Sessions and run tree | `engine/session.py` | budgets, expiry, breaker, parent-reserved child budgets |
| Policy and the record | the Clearance core | CEL deny rules with ids, an explicit order and fix hints, core plus Hangar's policy bundle; the evidence chain; fails closed |
| Gateway core | `engine/dispatch.py`, `engine/backends.py`, `engine/core.py` | authenticate, ask the core, apply its spend, call, report the outcome; handlers are registered per tool, the run tree goes through an injected run backend |
| Outbox and the gateway's database | `engine/outbox.py`, `engine/pg.py`, `tools/cutover/copy_runtime_tables.py` | what the core is owed, posted in order; sessions, inbox, results, artifacts, events, holds, pins; the R-4 copy from clearance-pg ([docs/admin/gateway-database.md](docs/admin/gateway-database.md)) |
| The Go AI gateway (A-9: the deployed gateway; hard cutover on hangar-dev 2026-11-15) | `gateway/` (`cmd/autopilot-gateway`, `internal/`), `tools/gen_gateway_registry.py`, `tools/gen_gateway_reads.py`, `tools/gen_gateway_writes.py`, `tests/test_gateway_go.py`, `tests/test_gateway_go_auth.py` | the same gateway in Go: MCP on the official SDK, Clearance's Go client, a streaming model proxy, the same database, the same sign-in (workload tokens, people's OIDC, Tower's foreign-cluster tokens), and runs as AgentRun XRs with the run tree, a run's identity (bound to its pod) and results, the human inbox, freeze, end, hold, release and a person's run behind the `/v1` routes, the trigger scheduler, event bridge and reconciliation sweep with a ledger that fires a trigger once, the read tools (`catalog.read`, `argo.app.get`, `app.api.get`, `artifact.put/get`) and the write tools (every `glidepath.*` tool, `repo.file.get`, `repo.pr.open`, `repo.pr.open_upper`, `argo.sync.lower`) with their URLs, credentials, redirects, sizes and scope confined, a closed list of the requests each can send, and a crash and lost-answer behaviour that never opens a second pull request or starts a second run; replay-corpus, conformance, load and Go-versus-Python authentication tests; the Python gateway is no longer built or deployed, and its code stays only as the reference the Go fixtures are generated from ([docs/admin/go-gateway.md](docs/admin/go-gateway.md)) |
| Model access | `engine/modelproxy.py` | the core decides each call (allowlist, network mode, breaker, budget); the gateway charges the usage and reports each allowed call's outcome (`receipt.stream`, `upstream_status`) |
| Flight recorder and cost (A-4: AP-C1, AP-C2) | `engine/server.py` (`create_model_app`), `engine/dispatch.py` (`model_usage`, `_record`, `pinned_model`, `preflight_of`, `run_cost`), `engine/modelproxy.py` (`usage_record`), `engine/session.py` (`Session.usage`) | the same one outcome per allowed model call (A-1's, `ok` or `error:<Kind>`) carries `model_version` (the model that answered: the response's `model`, a stream's `message_start`, else the route's upstream model) and `usage` (the four token kinds and `charged_tokens`, the call's weighted charge by `USAGE_WEIGHTS`; the session's `model_tokens` budget counts it up to its limit, and a call that overruns trips the breaker while the record keeps the whole charge). `run.launch`, `run.finish` and `run.delete` carry `model_version` (the definition's first model through its route) and `preflight` (`Gateway.preflight`, a callable A-6 fills; `not-run` until then); `run.finish` carries `cost` (the session's usage, model and tool calls, wall seconds, compute class). The session keeps its running cost as `usage` (the read API's sessions show it; `GET /v1/tasks/{id}` sums it as `cost`). clearance-api's `GET /v1/evidence/counts?by=cost&per=task|session|agent|principal` sums the records |
| Triggers | `autopilot/triggers.py` | interval and alert triggers for scheduled and event agents |
| Preflight (A-6) | `autopilot/preflight.py`, `autopilot/cli.py`, `preflight/cases/`, `preflight/runs/`, `Gateway.run_agent(document=)`, `Gateway.preflight_score` | deterministic scoring of RunRecords built from real runs (result + evidence); `autopilot preflight run --case`; a PR's candidate definition runs as a clamped task and its score lands in the record ([docs/admin/preflight.md](docs/admin/preflight.md)) |
| MCP surface | `engine/server.py` | six tools on the mcp SDK v2 (`tools_list`, `agents_list`, `session_open`, `call`, `run_finish`, `session_close`); `tools_list` lists the Gateway's own registry |
| Provider conformance (A-1) | `autopilot/conformance.py`, `tests/test_conformance.py` | the test-only control interface Clearance's `conformance --role runtime` drives; off by default, loopback only ([docs/admin/provider.md](docs/admin/provider.md)) |
| AppSpec and the planner | `autopilot/airframe_plan.py`, `schemas/appspec.schema.json` (vendored from airframe's contract) | the parachute test: one statement of intent to an ordered change set; its cicd.yaml patch is split by Glidepath's scope rules: the agent's half (Ground environments and their deploy steps, added without dropping a step) passes R021, and Flight environments, the release step and retiring pre-ADR-0019 keys are a separate `cicd-flight` step a human merges; `config`/`overrides` take any human-owned chart value (second sentence: `examples/mynewpythonapp.appspec.yaml`, five environments, canary with pauses, HPA, PDB, a prod-only route); validated against the real XRD schemas, Glidepath's cicd schema and a real `helm template` of every environment |
| `airframe.apply` and the parachute (A-3) | `autopilot/airframe_apply.py`, `autopilot/github_pr.py` (`ensure_pr`, `find_pr`, `repo_ready`), `agents/parachute.yaml`, `agents/app-provisioner.yaml`, `examples/parachute*.appspec.yaml`, `examples/app-provisioner.appspec.yaml` | the planner's change set as receipted PRs through the agents' App, one per call, resumable from GitHub, the Flight half never opened, nothing merged; see "airframe.apply and the parachute" below |
| Skyport agents | `agents/skyport/`, `preflight/cases/skyport-*.yaml` | one definition per workload shape, plus team members; event trigger, app-API allowlist, chat, artifacts, idempotent triggered runs |
| AgentRun composition | lives in airframe (`xrds/agentrun.yaml`, `compositions/agentrun/`, `functions/function-agentrun/`); `src/autopilot/vendor/agentrun_compose.py` and `schemas/agentrun.xrd.yaml` are byte-identical copies | the canary renders with the vendored `compose()`; Clearance's AgentRun manifests are validated against the vendored XRD; `tests/test_agentrun_vendor.py` fails on drift |
| AgentRun store | `autopilot/kube_runs.py` | the real `AgentRunStore`: POST to `/apis/catalog.hangar.io/v1alpha1/namespaces/autopilot-runs/agentruns` and DELETE of one named AgentRun there, nothing else (any other method, path, namespace, kind or a non-DNS-label name is refused before a request is built); a 404 on delete is success, a 409 on create an error; token and CA re-read every call |
| Read adapters | `autopilot/reads.py` | `argo.app.get` over the Application objects (the GET-only Kubernetes reader), `metrics.query` on a Prometheus-compatible API, `logs.query` on Loki; summaries and bounds, a rejected query as an answer |
| The Python gateway (reference only: no image, no console script) | `autopilot/serve.py` (`python -m autopilot.serve`) | builds the Hangar Gateway from environment variables and serves the engine's HTTP app (`engine/server.py`) with uvicorn; real backends only; the expiry sweep on a thread under the same lock as every gateway call. See [Running the gateway](#running-the-gateway) |
| The agent runtime | `runtime/` (`hangar_agent`, `runtime/Dockerfile`), `tests/test_runtime_*.py` | the program an AgentRun pod runs: a tool-use loop that offers Clearance's tools to the model, sends every call through Clearance in the run's existing session, writes `result.json` and hands it to Clearance (`run_finish`). See [The agent runtime](#the-agent-runtime) |
| Network-policy canary (AP-A1) | `tools/netpol_canary.py` | renders a run's real policies with `compose()` on a live cluster and proves each denial against a no-policy control; its pass is what a person attests when setting the registry's `airframe.autopilotReady` |

## Running the gateway

> **The deployed gateway is the Go one** (`gateway/`, image `ghcr.io/jfillman/autopilot-gateway-go`, tags `gateway-go-v*`;
> [docs/admin/go-gateway.md](docs/admin/go-gateway.md) and [go-gateway-release.md](docs/admin/go-gateway-release.md)). The Python gateway
> described below is no longer built (its `Dockerfile`, image workflow and `autopilot-gateway` console script are gone; published
> `gateway-v*` tags stay in the registry). Its code stays in `src/autopilot` as the reference the Go gateway's generated fixtures and
> the Python test suite are driven from; this section describes it as that reference.

`src/autopilot/serve.py` is the Python reference gateway, which is not deployed: the gateway engine, the Clearance
core's client, Hangar's tools and Autopilot's real backends, served as the engine's
streamable-HTTP MCP app (`/mcp`, bearer auth on every request,
an unauthenticated `GET /healthz`). It has no image any more; run it from a checkout (`pip install -e .`), for example
with the in-memory store, which only the Python reference has (the Go gateway refuses `AUTOPILOT_EPHEMERAL`; to run the
Go gateway see [docs/admin/go-gateway.md](docs/admin/go-gateway.md), "Running it (locally)"):

```shell
AUTOPILOT_EPHEMERAL=1 CLEARANCE_CORE_URL=http://<core>:8080 python -m autopilot.serve
curl -s localhost:8080/healthz                                   # {"ok":true,"tools":35}
```

**Renamed (R-10a), old names retired (R-10e).** The settings the gateway owns carry the `AUTOPILOT_` prefix. The
`CLEARANCE_` names were read as fallbacks for one release and are not read any more: one that is still set is refused at
start, naming its replacement (both gateways). Settings that address the Clearance product keep their names.

| Retired name | Use |
|---|---|
| `CLEARANCE_EPHEMERAL` | `AUTOPILOT_EPHEMERAL` |
| `CLEARANCE_AGENTS_DIR` | `AUTOPILOT_AGENTS_DIR` |
| `CLEARANCE_RESOURCE_URL` | `AUTOPILOT_RESOURCE_URL` |
| `CLEARANCE_OIDC_ISSUER`, `_AUDIENCE`, `_JWKS_URL`, `_USER_CLAIM`, `_ALLOWED_USERS` | `AUTOPILOT_OIDC_ISSUER`, `_AUDIENCE`, `_JWKS_URL`, `_USER_CLAIM`, `_ALLOWED_USERS` |
| `CLEARANCE_AUDIENCE` (the gateway's token audience setting; its value is unchanged) | `AUTOPILOT_AUDIENCE` |
| `CLEARANCE_EXPIRE_SECONDS` | `AUTOPILOT_EXPIRE_SECONDS` |
| `CLEARANCE_DELEGATES`, `CLEARANCE_ADMINS` | `AUTOPILOT_DELEGATES`, `AUTOPILOT_ADMINS` |
| `CLEARANCE_GATEWAY_URL` (read API) | `AUTOPILOT_GATEWAY_URL` |
| `CLEARANCE_ISSUER_URL` (Go gateway) | `AUTOPILOT_ISSUER_URL` |

Unchanged: `CLEARANCE_CORE_URL`, `CLEARANCE_CORE_TOKEN_FILE` and `CLEARANCE_API_URL` (they address the Clearance
product), the core-only names the gateway refuses, and the unprefixed gateway settings (`GATEWAY_*`, `MODEL_*`,
`TOWER_*`, `ARGO_*`, ...). The container images no longer set `CLEARANCE_AGENTS_DIR` (the default is `/app/agents`).

| Variable | Default | What it does |
|---|---|---|
| `GATEWAY_DSN` | required unless ephemeral | the gateway's own Postgres (`engine/pg.py`): sessions, the inbox, results, artifacts, trigger history, holds, the pinned definition set and the outbox; never evidence. One writer: a second replica on the same database stops at start (advisory lock `apg0`), so run one |
| `CLEARANCE_CORE_URL` | (required) | the Clearance core, e.g. `http://clearance-core.clearance-system:8080` |
| `CLEARANCE_CORE_TOKEN_FILE` | `/var/run/secrets/tokens/clearance-core` | the gateway's token for the core, re-read on every request: a projected service-account token whose audience is the core's `CLEARANCE_AUDIENCE` (default `clearance`). The core must register this identity as provider `autopilot-gateway` with `"definitions": true` (`CLEARANCE_PROVIDERS`), or it refuses the gateway's definition set |
| `GATEWAY_OUTAGE_ALLOW_READS` | `false` | `true`: during a core outage, unscoped T0 reads still run and are recorded later as coverage-unavailable ([the outage policy](#the-outage-policy)) |
| `AUTOPILOT_EPHEMERAL` | `0` | `1`: in-memory sessions and outbox, lost on exit. Local runs only; `GATEWAY_DSN` is ignored |
| `AUTOPILOT_AGENTS_DIR` | the repo's `agents/` (`/app/agents` in the image) | the agent definitions loaded at start (that directory only, not its subdirectories) |
| `AUTOPILOT_RESOURCE_URL` | `http://localhost:$PORT/mcp` | this server's public URL, for the OAuth protected-resource metadata |
| `AUTOPILOT_OIDC_ISSUER`, `AUTOPILOT_OIDC_AUDIENCE` | unset | set both to accept people's OIDC ID tokens from that issuer for that audience (Dex in the lab); unset, only workload tokens are accepted. The issuer is also the authorization server the metadata names (else the resource URL) |
| `AUTOPILOT_OIDC_JWKS_URL` | `$AUTOPILOT_OIDC_ISSUER/keys` | the issuer's JWKS (Dex's path) |
| `AUTOPILOT_OIDC_USER_CLAIM` | `email` | the claim that names the person (`user:<claim>`) |
| `AUTOPILOT_OIDC_ALLOWED_USERS` | (none) | comma-separated globs on that claim: who may sign in at all. Required with `AUTOPILOT_OIDC_ISSUER`, because an issuer that federates GitHub signs in anyone with a GitHub account |
| `AUTOPILOT_AUDIENCE` | `clearance` | the audience a workload's service-account token must carry (TokenReview) |
| `PORT` | `8080` | listen port, all interfaces |
| `AUTOPILOT_EXPIRE_SECONDS` | `60` | how often `Gateway.expire()` closes sessions past their deadline and deletes their AgentRuns (and their children's), on a background thread under the gateway lock; a failed sweep is logged and retried |
| `GLIDEPATH_API_URL` | unset | glidepath-api's base URL (e.g. `http://glidepath-api.platform-system:8080`); unset, the `glidepath.*` tools have no backend |
| `GLIDEPATH_TOKEN_FILE` | `/var/run/secrets/kubernetes.io/serviceaccount/token` | Clearance's token toward glidepath-api, re-read every call |
| `GLIDEPATH_ON_BEHALF_OF` | `0` | `1`: send the session principal in `X-Glidepath-On-Behalf-Of` (only when Clearance is one of glidepath-api's `api.delegates`; a non-delegate sending it is refused) |
| `AIRFRAME_ENABLED` | `1` | `0`: the `airframe.*` tools have no backend |
| `AIRFRAME_CLUSTER` | `hangar-dev` | the cluster the Airframe reader reads, and the planner's dev cluster |
| `AIRFRAME_UPPER_CLUSTERS` | `hangar-prod` | comma-separated: the clusters the planner may put a Flight environment on |
| `AIRFRAME_TENANTS_REPO` | `gitops-hangar-dev-tenants` | the dev cluster's tenants repo, where the planner commits XR requests |
| `ARGO_ENABLED` | `1` | `0`: `argo.app.get` has no backend |
| `ARGO_APP_NAMESPACES` | `argocd` | comma-separated: the namespaces `argo.app.get` and `argo.sync.lower` look for an Application in, in order (and, for an app name, list its Applications in by the `hangar.io/app` label) |
| `BACKSTAGE_URL` | unset | Tower's Backstage, e.g. `http://backstage.hangar-prod.local`: `catalog.read` searches its catalog |
| `BACKSTAGE_TOKEN_FILE` | `/var/run/clearance/backstage-token` | a projected token for audience `backstage`, re-read per call |
| `TOWER_ISSUER` | unset | another cluster's public service-account issuer (Tower's, e.g. `https://hangarplatform.dev/oidc/hangar-prod`): its tokens for audience `AUTOPILOT_AUDIENCE` are verified against `TOWER_JWKS_URL` (default `<issuer>/jwks.json`) (an EKS issuer serves its keys at `<issuer>/keys` and answers 403 on `/jwks.json`: set `TOWER_JWKS_URL` there, Apron's JWKS helper renders it, apron#313; the Go gateway warns at start when it is unset on an EKS issuer) as `<TOWER_CLUSTER>/<ns>/<sa>` |
| `TOWER_CLUSTER`, `TOWER_SERVICE_ACCOUNTS` | unset | required with `TOWER_ISSUER`: the name prefix, and the `namespace/name` globs that may call (the issuer signs a token for every pod there) |
| `AUTOPILOT_DELEGATES` | unset | comma-separated principal globs that may answer human requests for a person they name (`X-Hangar-On-Behalf-Of`), e.g. Tower's backend |
| `ARGO_SYNC_ENABLED` | `0` | `1`: `argo.sync.lower` starts a sync of a lower Application (needs the grant below) |
| `PROMETHEUS_URL` | unset | a Prometheus-compatible query API (e.g. `http://thanos-query.observability.svc:9090`); unset, `metrics.query` has no backend |
| `LOKI_URL` | unset | Loki's query API (e.g. `http://loki-gateway.observability.svc`); unset, `logs.query` has no backend |
| `GITHUB_PR_ENABLED` | `0` | `1`: `repo.pr.open` opens PRs as the agents' GitHub App through Glidepath's broker (`github_pr.py`) |
| `XR_REQUEST_ENABLED` | = `GITHUB_PR_ENABLED` | `1`: `xr.request` opens a PR adding one XR request to `AIRFRAME_TENANTS_REPO` as the agents' App (`xr_request.py`). Needs `GITHUB_PR_ENABLED=1` |
| `APP_API_SERVICES` | unset | a JSON object `{service: base URL}` (http or https, no credentials, no query): the application APIs `app.api.get` may GET. Unset, `app.api.get` has no backend |
| `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` | unset | an OpenTelemetry collector's OTLP/HTTP logs URL (e.g. `http://otel-collector-opentelemetry-collector.observability.svc:4318/v1/logs`): a copy of every INFO-and-above log line goes there, and on Hangar on to Loki (`otlp_logs.py`; DEBUG stays on stderr). `OTEL_SERVICE_NAME` (default `autopilot-gateway`) and `OTEL_RESOURCE_ATTRIBUTES` (`k=v,...`) name the source |
| `AGENT_TOKEN_FILE` | `/var/run/clearance/agent-installation-token` | a projected token for the broker's `agent-installation-token` audience, re-read per PR |
| `BROKER_URL` | `http://cdevents-broker-auth.platform-system.svc:8080` | Glidepath's token broker |
| `MODEL_KEY_FILE` | unset | the model provider's API key (a mounted Secret file, re-read per call); set, the model proxy listens on `MODEL_PORT` |
| `MODEL_PORT` | `8081` | the model proxy's port (function-agentrun's `MODEL_PROXY_URL` port) |
| `MODEL_ROUTES` | unset | comma-separated `alias=upstream-model`, e.g. `claude-sonnet-5-5=claude-sonnet-5-5`: the models a definition may name (`profile.models`), all on Anthropic's API |
| `MODEL_TOKEN_AUDIENCE` | `model-proxy` | the audience of a run's model-proxy token (TokenReview) |
| `EVENTS_ENABLED` | `0` | `1`: the event trigger bridge holds glidepath-api's `/v1/events` stream and launches each agent whose Glidepath event trigger matches (needs `GLIDEPATH_API_URL`). It resumes from its saved cursor (`/v1/events/recent?since=`, then `Last-Event-ID`) and launches each trigger once ([trigger durability](docs/admin/trigger-durability.md)) |
| `RECONCILE_SECONDS` | `300` | with `EVENTS_ENABLED`: the reconciliation sweep's interval (at least 30; `0` off): a `pipelinerun.finished` whose event never came, read back from glidepath-api's run records, still launches once (`reconcile.py`) |
| `RECONCILE_WINDOW_HOURS` | `24` | how far back the sweep reads run records (1..744) |
| `METRICS_PORT` | `9090` | Prometheus metrics (`GET /metrics`, `metrics.py`) on their own port; `0` off; must differ from `PORT` and `MODEL_PORT` |
| `EVENTS_RABBITMQ_ENABLED` | `0` | reserved for the RabbitMQ event source (designed, not built): `1` refuses to start |
| `SCHEDULES_ENABLED` | `0` | `1`: interval triggers (`src/autopilot/scheduler.py`): each scheduled workload agent starts once per interval, at its UTC-aligned start (every 24h: 00:00 UTC), within 10 minutes of it, with its instructions; once per slot across restarts, a slot the gateway was down for recorded `missed` |
| `AGENT_XRS_ENABLED` | = `GITHUB_PR_ENABLED` | `1`: Agent XR pins become definitions (`agent_xrs.py`, Autopilot M4): every `AGENT_XRS_INTERVAL` s (60) the gateway lists `Agent` XRs (airframe `xrds/agent.yaml`), fetches each pinned definition file once through the agents' App (the broker's repository rule applies) and loads it beside the bundled `agents/` (clearance `definitions.py`: a bundled name is never shadowed; every change is `definition.*` evidence once). Needs `GITHUB_PR_ENABLED=1` |
| `LOG_LEVEL` | `info` | |

The core's settings are refused on the gateway, so a cutover that leaves one behind fails at start rather than
running half-configured: `CLEARANCE_DSN`, `CLEARANCE_VERIFIERS`, `AGENT_LOGINS`, `CLEARANCE_GITHUB_APP_*` and
`CLEARANCE_GITHUB_OIDC_*` (the evidence DSN, provenance, the gate, the GitHub App and GitHub Actions callers are the
core's; set them there).

The start line names what is enabled (store kind, agent and tool counts, auth, Glidepath URL, Airframe cluster, expiry
interval, the core's URL and the outage switch) and never a DSN, token or file content.

What each backend needs. The gateway runs as one ServiceAccount (`autopilot-system/autopilot-gateway` on hangar-dev) with its
projected token and CA at the standard path; every adapter re-reads both on each call.

| Backend | Tools | Needs |
|---|---|---|
| Authentication (always) | every MCP request | `create` on `tokenreviews.authentication.k8s.io`: a ClusterRoleBinding to `system:auth-delegator`. Callers bring a projected token with audience `AUTOPILOT_AUDIENCE`. For people, network reach to the OIDC issuer's JWKS |
| AgentRuns (always) | `run.spawn`, `run.close`, the expiry sweep | Role `clearance-agentruns` in `autopilot-runs`: `create` and `delete` on `agentruns.catalog.hangar.io` (the adapter sends nothing else) |
| Airframe reads (`AIRFRAME_ENABLED`) | `airframe.capabilities`, `explain`, `plan`, `status`, `describe`, `verify` (`airframe.apply` is GitHub PRs below) | ClusterRole `clearance-airframe-reader`: get/list/watch on `catalog.hangar.io` and `argoproj.io` applications and rollouts, nothing else (gitops-hangar-dev#40). `airframe.validate` has no backend in the image |
| Glidepath (`GLIDEPATH_API_URL`) | `glidepath.*` | network reach to glidepath-api and RBAC there for Clearance's identity: glidepath-api checks it with a SubjectAccessReview (ClusterRoles `glidepath-api-reader`, `-operator`, `-releaser` for reads, run control and release proposals) |
| Argo CD reads (`ARGO_ENABLED`) | `argo.app.get` | the same `clearance-airframe-reader` ClusterRole: it reads the Application object through the Kubernetes API (no Argo CD account, no token) and returns a summary: sources, destination, sync, health, the last operation, conditions and the resources not synced or not healthy. Never the Helm values. Given an app's name rather than an Application's (the catalog component name, e.g. `flight-api`), it lists that app's Applications by the `hangar.io/app=<app>` label Hangar's tenant-onboarding stamps on each (`<app>-<env>`, `<app>-onboarding`, `<app>-xr-requests`), with each one's environment, sync and health, for a second call by name. The label, not a guessed name, keeps the answer deterministic |
| Argo CD syncs (`ARGO_SYNC_ENABLED`) | `argo.sync.lower` | Role `autopilot-clearance-argo-sync` in `argocd-apps` (get, patch applications) and the ValidatingAdmissionPolicy of the same name: for this identity an Application update must be in a `-lower` project, change only `operation`, start a sync and never override its source. The adapter checks first that the Application's own project is the `project` argument and ends in `-lower` and that nothing is in flight, then sends one merge PATCH with the resourceVersion it read (`argo_sync.py`). The operation's `initiatedBy` is `clearance:<agent>`, its `info` the task, session and principal |
| Backstage catalog (`BACKSTAGE_URL`) | `catalog.read` | a projected service-account token for audience `backstage` at `BACKSTAGE_TOKEN_FILE`, which Backstage verifies against this cluster's public issuer (`backend.auth.externalAccess` type `jwks`, `accessRestrictions` catalog `catalog.entity.read`); no stored secret. A full-text search, or a Backstage filter when the query has `=`; at most 25 entities, each a summary (ref, kind, title, description, type, owner, lifecycle, system), never annotations |
| Prometheus (`PROMETHEUS_URL`) | `metrics.query` | network reach to the query API. An instant query; at most 200 series returned (`truncated` says when more matched) |
| Loki (`LOKI_URL`) | `logs.query` | network reach to the query API. A range query over the last hour, newest first; at most 200 lines of at most 2000 characters. On hangar-dev the labels are the OpenTelemetry ones (`k8s_namespace_name`, `k8s_pod_name`, `service_name`) |
| The Clearance core (always) | every decision and record | network reach to `CLEARANCE_CORE_URL`, and a projected token for the core's audience at `CLEARANCE_CORE_TOKEN_FILE`; the core lists this identity in `CLEARANCE_PROVIDERS` as `autopilot-gateway`, with `"definitions": true` so the gateway may publish its cluster-pinned definitions (`PUT /v1/definitions`) |
| Postgres (`GATEWAY_DSN`) | sessions, the inbox, results, the outbox, and `artifact.put`/`artifact.get` (`PgArtifacts`: per task, 256 KiB each, 32 and 2 MiB per task, 7 days) | a database the gateway owns (not clearance-pg); it creates its tables at start. Losing the connection ends the process (exit 70): after a failed commit the sessions in memory are ahead of the database, and only a restart, which reloads them, puts the two back in step. The expiry sweep pings the database first, so this is noticed within one interval when no agent is calling |

| GitHub PRs (`GITHUB_PR_ENABLED`) | `repo.pr.open`, `repo.pr.open_upper`, `repo.file.get` | a projected token for audience `agent-installation-token` at `AGENT_TOKEN_FILE`, and `autopilot-system/autopilot-gateway` in the broker's `agentToken.callers`. Per PR the broker mints a token for the agents' App on that one repo (contents and pull_requests write, never workflows), only for an onboarded app's own repo (`<app>`, `gitops-<app>` or `gitops-infra-<app>`; `repo.pr.open_upper` is T2 and propose-only: a human merges it). The PR is built with the Git data API (no clone), on a new branch only (an existing one is refused, never forced); its commit trailer and body carry the agent, task, session and run. `repo.file.get` reads a file (or lists a directory) at a ref with the same per-call token, GET only; over 1 MiB or binary is named, not returned |
| `airframe.apply` (`GITHUB_PR_ENABLED` and `AIRFRAME_ENABLED`) | `airframe.apply` | the same token file and broker as `repo.pr.open`, the broker allowing the tenants repo (no `app`), and glidepath-api for the cicd.yaml check |
| `airframe.configure` (`GITHUB_PR_ENABLED` and `AIRFRAME_ENABLED`) | `airframe.configure` | the same token file and broker as `repo.pr.open`, for the **app's own repo only**: no tenants repo, no glidepath-api |
| XR requests (`XR_REQUEST_ENABLED`) | `xr.request` | GitHub PRs' token file and broker, and the broker allowing `AIRFRAME_TENANTS_REPO` for agent tokens (Glidepath `agentToken`; until then it answers 403 and the agent gets `XR-TENANTS-TOKEN`), with the agents' App installed there. The gateway writes the whole file: `tenants/<app>/xr-requests/<name>.yaml`, `apiVersion: catalog.hangar.io/v1alpha1`, namespace `app-<app>-cicd`, the Backstage source annotations; the agent gives the kind, an optional name and the spec. Only kinds Airframe's contract lists as dependency, observability or environment (no Agent, AgentRun, SecretStore, TektonCICD or app stack), only a lower `env` (the core decides that too), an onboarded app, and a new file (an existing request is never overwritten). An `ApplicationEnvironment` is named `<app>-<cluster>-<env>` with those three fields set by the gateway. A person merges the PR |
| Application APIs (`APP_API_SERVICES`) | `app.api.get` | network reach to each base URL. A GET of a path on the named service (no host, `..`, `//` or encoded separators), with no credential and no redirect followed; the definition's `profile.apis.allow` must list the service (the core checks it); the body is cut at 256 KiB and a non-2xx answer is data |
| Model proxy (`MODEL_KEY_FILE`) | a run's model calls | the provider key file, egress to `api.anthropic.com`, and the Service `model-proxy` on `MODEL_PORT` selecting this pod. A run sends its model-proxy token as `x-api-key` and its session as `x-hangar-session`; Clearance checks the session's model allowlist, network mode, breaker and token budget, forwards the body only, and charges the actual usage to the session in the same evidence chain (clearance `server.create_model_app`) |
| Event triggers (`EVENTS_ENABLED`) | Glidepath event triggers | glidepath-api's reader role (it already lists this identity; the sweep's `GET /v1/runs` is authorized like the events routes). One run per (agent, trigger key) across restarts, replays and the sweep (`gateway_trigger_launches`), a storm brake per agent (`maxPerHour`, default 6), the event summarised into the run's input beside the definition's `runtime.instructions` (`event_bridge.py`, `reconcile.py`; [trigger durability](docs/admin/trigger-durability.md)) |

A launched run's pod authenticates as `agent-<run>/run` (function-agentrun's run ServiceAccount). Clearance lets that
caller act as the run's session, and only that one (`AgentRunBackend.principal`); its records name the run.

A query Prometheus or Loki rejects (a parse error, a timeout, too many samples) comes back as data with `error` and
`message`, so the agent can fix it; any other failure is a "backend error".

`human.request` and `human.request.get` are the gateway's own inbox (`engine/inbox.py`), durable on Postgres
(`PgInbox`). A request is answered by the session's owner or a member of the definition's `owner` group, whose
membership is the person's Tower catalog `memberOf` (`reads.BackstageDirectory`, the catalog.read token), either signed in
themselves or through an `AUTOPILOT_DELEGATES` principal (Tower) at `GET/POST /v1/human/requests`. Every definition in
`agents/` names its `owner` (team-platform; the Skyport ones team-skyport).

Everything else (`xr.request`, `app.api.get`, `chat.*`) has no handler: a call is audited and refused with "no backend for this tool in this
deployment", charged nothing. `tools_list` still lists them, with their policy.

## Running the read API

`autopilot-gateway api` is the gateway's own read API (`gateway/internal/readapi`, R-3c; `src/autopilot/read_api.py` is the Python reference): the runtime's state as a
separate Deployment from the same image. It reads the gateway's tables through its own read-only DSN, never the writer
lock, so Tower's reads never queue behind agents and it can run several replicas. Writes (answering a human request,
the person controls, running an agent) stay on the gateway.

| Operation | Path | |
|---|---|---|
| listAgents, getAgent | `GET /v1/agents`, `/v1/agents/{name}` | the definitions with each one's trigger `hold`, `source` and the `rejected` pins; `full=1` (auditors) adds the instructions |
| listSessions, getSession | `GET /v1/sessions`, `/v1/sessions/{id}` | sessions you may see, newest first (`agent`, `principal`, `task`, `state`, `limit`, `after`); each with `usage`, its model calls' tokens and charge (A-4; zeros on a session saved before it) |
| getSessionResult | `GET /v1/sessions/{id}/result` | a finished run's answer, kept 30 days |
| getTask | `GET /v1/tasks/{task_id}` | the run tree: the task's sessions and their totals, `used` (budgets) and `cost` (the sessions' model usage summed, A-4) (sessions only, no evidence: nothing is asked of Clearance) |
| listHumanRequests | `GET /v1/human/requests` | the human inbox, and a notifier's feed of every pending request |
| listEvents | `GET /v1/events` | the trigger bridge's history |
| listRuntimes | `GET /v1/runtimes` | the runtime catalog and the custom-image globs |
| getContract | `GET /v1/contract` | `contract/autopilot-api.json`, plus `gateway` (where writes go) and `clearance` (where Clearance's reads are) |

`GET /healthz` is the process; `GET /readyz` reads `gateway_sessions`, so a DSN without the gateway's tables is not
ready. Clearance's reads (`/v1/evidence*`, `/v1/receipts`, `/v1/provenance`, `/v1/clearances*`, `/v1/clearance-policy`,
`/v1/policy*`, `/v1/definitions`) are 404 here: they are clearance-api's (the Go `clearance api`, clearance
`docs/clearance-api.md`). The contract is generated from the route table: `python3 tools/gen_api_contract.py` writes
it, `--check` (and `tests/engine/test_read_api.py`) fails when it is stale.

| Variable | Default | |
|---|---|---|
| `GATEWAY_API_DSN` | (required) | the read-only role's DSN on the gateway's own database; it reads `gateway_*` only (connections are forced read-only, 5 s statement timeout) |
| `GATEWAY_API_TABLES` | unset | retired at R-4: `gateway` (what apron's Deployment still sets) is accepted and ignored for one release; any other value, `clearance` included, is refused at start. Apron drops it before the next release |
| `GATEWAY_API_POOL` | `5` | connections per replica (1 to 50) |
| `GATEWAY_API_AUDITORS` | unset | principal globs that read everything |
| `GATEWAY_API_NOTIFIERS` | unset | principal globs that read the human-inbox feed only (Tower's poller) |
| `AUTOPILOT_DELEGATES` | unset | as for the gateway: may read for the person named in `X-Hangar-On-Behalf-Of` |
| `AUTOPILOT_GATEWAY_URL` | unset | where writes go, named in `/v1/contract` as `gateway` |
| `CLEARANCE_API_URL` | unset | where Clearance's reads are (clearance-api), named in `/v1/contract` as `clearance` |
| `GATEWAY_API_DEFINITIONS_INTERVAL` | `30` | how often the cluster-pinned definitions are re-read from the gateway's store (`gateway_definitions`); this process fetches nothing |

The pre-R-3c `CLEARANCE_API_*` names (`CLEARANCE_API_DSN` and so on) configure nothing since R-4; apron's Deployment
sets the `GATEWAY_API_*` names (`CLEARANCE_API_URL` is a different variable and stays). Auth
(`AUTOPILOT_AUDIENCE`, `AUTOPILOT_OIDC_*`, `TOWER_*`) and the catalog (`BACKSTAGE_URL`, `BACKSTAGE_TOKEN_FILE`) are the
gateway's variables. A person sees their own sessions and their teams' agents' sessions (`BackstageDirectory`), and an
app's events when they own it (`BackstageOwnership`: Components whose `spec.owner` is them or their team).

## The agent runtime

`hangar-agent` (`runtime/src/hangar_agent/`, its own package in `runtime/pyproject.toml`) is the generic program an
AgentRun pod runs. The session already exists: Clearance opened it and launched the run. The runtime never calls
`session_open`; it calls `tools_list` once and `call` for every action, and talks to the model only through the model
proxy. It holds no authority of its own.

The loop: it asks Clearance for `tools_list(session)` (clearance v0.7.0: only the tools this session may call and the
deployment backs; an older Clearance refuses the argument and the runtime falls back to the whole registry) and
offers those to the model (`glidepath.run.get`
becomes `glidepath__run__get`, since Anthropic tool names allow no dots, and is mapped back through a table), asks the
model for the next step, sends each `tool_use` to Clearance and hands the answer back as a `tool_result`. A refusal
goes back with `is_error` and Clearance's rule, message and hint; the system prompt tells the model to adapt, not
retry. The system prompt also names the run's task id, run id and session, so instructions can use them (a branch
named `agent/<task id>`). Each request carries prompt-cache breakpoints (after the tools,
the system prompt and the newest message), so a turn reads the conversation so far from the cache; Clearance charges
a cache read at a tenth of an input token (clearance `USAGE_WEIGHTS`). A tool result is cut at 16k characters (60k for
`repo.file.get`, since a fix PR carries whole files), and a cut result says it is incomplete. Each turn's log line ends
with `usage=<input>/<cache read>/<cache write>/<output>`. It stops on `end_turn` (done), after `HANGAR_MAX_TURNS` model calls (budget; the last turn's tool calls are
not run), when the session has less than 60 s left (expired), on a 429 from the proxy (budget), and on a 403 or any
failure a retry did not fix (error). stdout gets one line per turn with the tool names and decisions
(`turn 2: stop=tool_use tools=[catalog.read:ok, repo.pr.open:deny(R006)]`), never a token or an argument.

```shell
python -m hangar_agent             # the image's entrypoint; `hangar-agent` when installed from runtime/
```

The environment is airframe's function-agentrun's (`_pod_spec`):

| Variable | Used for |
|---|---|
| `HANGAR_SESSION_ID` | the session every `call` names; also sent to the proxy as `x-hangar-session` |
| `HANGAR_EXPIRES_AT` | RFC 3339; the loop stops 60 s before it |
| `AUTOPILOT_URL` | the gateway; the runtime POSTs JSON-RPC `tools/call` to `$AUTOPILOT_URL/mcp` (stateless, no initialize). `CLEARANCE_URL` (the old name) is not set or read since R-10e |
| `MODEL_PROXY_URL` | the proxy; `POST $MODEL_PROXY_URL/v1/messages`, the Anthropic Messages API, non-streaming. Without it (network mode `clearance` only) the runtime does not start |
| `HANGAR_TOKEN_DIR` | `autopilot-token` (audience `autopilot`; `Authorization: Bearer`, to the gateway) and `model-proxy-token` (`x-api-key`, to the proxy; `Authorization` is not sent), both read again on every request because the kubelet rotates them |
| `HANGAR_INPUT` | optional JSON: `prompt` (the user turn), `event` (appended to it as JSON), `instructions` (appended to the system prompt), `model`. With neither `prompt` nor `event` the run ends as an error without calling the model |
| `HANGAR_MODEL` | the model alias, over `HANGAR_INPUT.model`; default `claude-sonnet-5-5`. The proxy maps it upstream |
| `HANGAR_MAX_TURNS`, `HANGAR_MAX_TOKENS` | model calls per run (default 30) and `max_tokens` per call (default 8192) |
| `HANGAR_OUTPUT_DIR` | where `result.json` goes (`/run/output`) |
| `HANGAR_LIMITS` | read; if it ever carries `tools` (the session's grant), only those are offered |
| `HANGAR_RUN_ID`, `HANGAR_TASK_ID`, `HANGAR_AGENT` | the start line and the system prompt |

`result.json`, written atomically in every case the process can still write, a bad environment included:

```json
{"status": "done", "turns": 2, "final_text": "flight-api is owned by ...", "reason": "",
 "tool_calls": [{"tool": "catalog.read", "ok": true, "rule": null},
                {"tool": "repo.pr.open", "ok": false, "rule": "R006"}]}
```

`status` is `done`, `budget`, `expired` or `error`, and `reason` says why it is not `done`. The exit code is 0 for
`done`, 1 otherwise, 2 for an unusable environment.

The pod's `/run/output` goes with its namespace, so after writing `result.json` the runtime hands the same result to
Clearance (`run_finish`, clearance v0.25.0): Clearance keeps the answer 30 days for Tower's run detail
(`GET /v1/sessions/{id}/result`), puts the outcome on the session and closes it. A failure there is logged and changes
nothing else; a run that ends without handing one back is closed by Clearance's sweep from its AgentRun's
`status.outcome` (`AgentRunBackend.ended`, a GET of that one AgentRun), with the outcome `no-result`.

The image is `runtime/Dockerfile`: python:3.13-slim pinned by its multi-arch digest, the dependencies (the anthropic
SDK only) installed from the hashed `runtime/requirements.lock`, uid 65532, nothing written outside `/run/output` and
`/tmp`, so it runs with a read-only root filesystem under any uid (function-agentrun sets 10001). The
`runtime-image` workflow builds it for linux/amd64 and linux/arm64 on a `runtime-v*` tag and pushes
`ghcr.io/jfillman/autopilot-agent-runtime:<tag>`.

```shell
container build --arch arm64 -t autopilot-agent-runtime:dev runtime   # or --arch amd64
```

### The runtime image library

`runtime/catalog.yaml` lists the agent images Hangar offers (decided 2026-10-31). Every one speaks the contract
above, so any fits any definition. The gateway loads the catalog (`engine/runtimes.py`): an
**available `runtime`** image is what a definition's `runtime.image` may pin (with `RUNTIME_IMAGES_EXTRA` globs for
images Glidepath builds for a code agent's own repo); a **`base`** image is a `FROM` image for code agents, never run
as is; autopilot-api (the read API) lists all of it at `GET /v1/runtimes` for the New agent picker.

| Name | Kind | State |
|---|---|---|
| `generic` | runtime | available: this loop, `runtime-v0.1.7` (hands its result to Clearance) |
| `base-python` | base | available: `runtime-base-python-v0.1.4` (its Clearance client has `finish()`; call it after `result.json`), from `runtime/base-python/Dockerfile` |
| `claude-agent-sdk` | runtime | available: `runtime-claude-agent-sdk-v0.1.3`, from `runtime/claude-agent-sdk/` (needs clearance v0.26.0's streaming model proxy) |
| `langgraph` | runtime | available: `runtime-langgraph-v0.1.3`, from `runtime/langgraph/` |

**`langgraph`** (`hangar_langgraph`) is this loop as a LangGraph graph: a `model` node (the model proxy) and a `tools`
node (Clearance), looping until the model ends its turn or the turns or the session's time run out. The tests run
every scenario through both and require the same outcome. It is the image to `FROM` for a graph of your own
(`hangar_langgraph.graph.build`).

**`claude-agent-sdk`** (`hangar_claude`) runs the Claude Agent SDK's bundled Claude Code CLI as the loop, with **no
built-in tools** (`tools=[]`: no Bash, no file edits, no web), no settings files and no MCP config but its own: each
tool the session may call is an in-process MCP tool (`mcp__clearance__<name>`) that forwards to Clearance, so every
action is decided and recorded there. The CLI's API is the model proxy (`ANTHROPIC_BASE_URL`), with the run's
model-proxy token as its key and `x-hangar-session` as a custom header; every model alias is pinned to the run's model
and nonessential traffic is off. The CLI streams, and its requests carry betas their bodies depend on, which is why it
needs clearance v0.26.0 (streaming relay, `anthropic-beta` forwarded less OAuth). Checked against a logging fake API:
it calls only `POST /v1/messages`.

Both use `hangar_agent.main.run_pod`, so `result.json`, `run_finish` and the exit codes are the generic runtime's.

The `runtime-image` workflow builds each multi-arch from its tag. A code agent: `FROM` the base, add its code and an
entrypoint, `from hangar_agent import env, clearance, model` for the contract, and let its own Glidepath build publish
the image its definition pins.

## The Clearance GitHub App on Hangar

From R-3b the App runs in the Clearance core (`CLEARANCE_GITHUB_APP_*` on the core; the gateway refuses them), and
since R-4 the webhook route reaches the core (apron `55-clearance/clearance-config/github-app.yaml`, cluster.yaml
`clearance.githubApp`). The steps below are as they were set up with the in-process gateway.

Clearance's own check runs (`Clearance / agent-identity`, `Clearance / agent-scope`; clearance
`docs/provenance-app.md`) run on hangar-dev beside Glidepath's `agent-gates-` check until their verdicts agree.
Setting it up:

1. **Register the App** as `Hangar Clearance` (GitHub reserves `Clearance`) from clearance `contract/github-app-manifest.json`, with the webhook URL
   `https://clearance-webhook.hangarplatform.dev/v1/github/webhook`. It asks only for checks write and contents,
   pull requests and metadata read. Install it on the repos agents open PRs on.
2. **Store its id, private key (PEM) and webhook secret** in hangar-dev's Infisical project as
   `clearance-github-app-id`, `clearance-github-app-private-key` and `clearance-github-app-webhook-secret`.
3. **Route the hostname**: `cloudflared tunnel route dns pac-webhook clearance-webhook.hangarplatform.dev` (needs a
   `cloudflared tunnel login`), then `~/tech/pac-tunnel/install.sh pac-webhook.hangarplatform.dev
   clearance-webhook.hangarplatform.dev`. The tunnel forwards `POST /v1/github/webhook` only; every other path is a
   404 at Cloudflare.
4. **Turn it on**: `autopilot.githubApp: true` in gitops-hangar-dev `cluster.yaml`, then render (apron
   `55-autopilot/gateway/github-app.yaml`). The gateway logs `github-app=on (app <id>, comments off)` at start.

## Signing in as a person

On hangar-dev, people sign in through people-dex (apron `55-autopilot/people-dex`), a Dex whose only connector is GitHub. This is Hangar D19's interim answer until an IdP issues ID-JAG. Clearance accepts its ID tokens for audience `clearance`, as `user:<GitHub login>`, and only for the logins in cluster.yaml `autopilot.people`. ID tokens last an hour, and no refresh token is issued.

```shell
python3 tools/hangar_login.py login        # opens the sign-in page; the token goes to the macOS Keychain
claude mcp add-json autopilot '{"type":"http","url":"http://autopilot.hangar-dev.local/mcp",
  "headersHelper":"python3 '"$PWD"'/tools/hangar_login.py headers"}'
```

`headers` never signs in: Claude Code gives a headersHelper 10 seconds. When the hour is up, a call fails 401, and you run `login` again.

### If your MCP client says "Dynamic Client Registration rejected"

An MCP client that connects without a token and prints `Dynamic Client Registration rejected (HTTP 404)` is really telling you it has no bearer token. With no token the gateway answers 401. A client that cannot read the gateway's protected-resource metadata then falls back to treating the MCP host itself as the authorization server and POSTs `/register` to it, which 404s. People-dex (a Dex) has no `registration_endpoint` either, so interactive OAuth with dynamic client registration cannot work against this deployment even when the metadata is found.

The fix is the token helper above: run `tools/hangar_login.py login` and register the server with the `headersHelper`, so the client sends `Authorization: Bearer <token>` and never starts OAuth. The Go gateway now also serves the metadata at the RFC 9728 path (`/.well-known/oauth-protected-resource/mcp`, the URL its 401 names), at the root and at `/mcp/.well-known/oauth-protected-resource`, and its 401 body says a token is required. Your route must forward `/.well-known/oauth-protected-resource` to the gateway for a client to see it.

## airframe.apply and the parachute

`airframe.apply` (T1, `autopilot/airframe_apply.py`) is the one `airframe.*` write. The planner (`airframe.plan`) says
what an AppSpec means; apply does as much of it as an agent may, by opening the plan's steps as pull requests through the
agents' GitHub App (decision D4), and a person merges every one. The agent passes the AppSpec (and `baseCicd`); apply
**re-plans it itself**, so the agent never supplies a file, path or repository.

| Plan step | Repo | What apply does |
|---|---|---|
| `tenants` | the tenants repo | opens the PR: the app XR and each Flight environment's ApplicationEnvironment (human merge) |
| `repos-ready`, `tekton-resync` | | nothing: the platform creates the repos and resyncs `.tekton/` (`status: platform`, or `waiting` until the repo exists) |
| `app-repo` | `<owner>/<app>` | opens the PR: the Ground half of cicd.yaml, as glidepath-api resolves it under the agent rules (the check `glidepath.cicd.propose` uses; a refusal is its GP rule, nothing opened), and `glidepath/envs/<env>.yaml` per Ground environment. Never overwrites a value: a file Glidepath's onboarding scaffolded (`glidepath/envs/*.yaml`, gitops `*/values.yaml`) gets the plan's keys deep-merged in (its header comment and other keys kept); a key the plan sets with a different value is `APPLY-CONFLICT` naming the key paths; any other existing file with other content is `APPLY-EXISTS`. Waits (`waiting`) while the app repo or `gitops-<app>` has an open `onboarding-resync` PR |
| `cicd-flight`, `gitops` | the app repo, `gitops-<app>` | the Flight half, Glidepath's `propose` class: **opened only with `proposeFlight: true`** (R025 refuses the call for a definition without `profile.airframe.proposeFlight`), as PRs marked for a person to merge: `Hangar-Merge: person` in the commit, `merge: person` and `needsPerson` in the result and the receipt, step status `awaiting-merge`, `Clearance / agent-scope` neutral "needs a person" until one does and failed if a bot or an agent merges it ([A-11](#a-11-propose-flight-half)). cicd-flight is validated as an agent's change (a field that stays human is `humanSteps`, not opened); gitops waits until each environment's `values.yaml` exists, and merges into it like the other scaffolds. Without `proposeFlight`: returned as `humanSteps` with their paths and the reason, as before |
| `verify` | | nothing: `airframe.status`, `describe` and `verify` |

**One PR per call**, because one call is one Clearance decision and one receipt. The result carries `repo`, `pr`, `commit`,
`branch` and `paths` exactly as `repo.pr.open`'s does (`dispatch._effect`; the tool is in the Hangar bundle's `pr_tools`),
so the agent gates vouch for each PR like any agent PR. A call opens the next step whose predecessors are merged; while
one awaits its merge it returns that PR again (`resumed: true`) and later steps are `blocked`. `state` is
`awaiting-merge`, `waiting` (the platform has not made the repo; glidepath-api does not know the app yet; a person closed a
PR) or `agent-steps-merged`.

**Resume is derived from GitHub, never from state in the gateway.** Each step's branch is fixed by the plan
(`agent/airframe-<app>-<step>`). Kill the core at any point and call again with the same AppSpec: the PR the branch has is
returned, a branch left without its PR (the call died between the ref and the pull request) gets its PR once its files are
checked to be the plan's (`APPLY-BRANCH-DIVERGED` otherwise), a merged step is skipped, and a PR a person closed is
never reopened or replaced. The adapter sends only GETs and the POSTs that create a new tree, commit, ref and PR: no
merge, review, workflow dispatch, update, delete or push to an existing branch
(`tests/test_airframe_apply.py` reads every request of a whole run, and the module source, for that).

**Protected paths.** Every file a PR carries is checked against the calling agent's `denyPaths` (the baseline always included, and alone
where the definition is not known) before anything is written: `GH-PATH` "`'<path>' is a protected path`", for the path, a directory or file it
would take the place of, or a file it would be written under, without case, as Go's `EnsurePR` does. The one check
(`github_pr.check_deny_paths`, in `open_pr` and `ensure_pr`) covers `airframe.apply`, `airframe.configure`, `repo.pr.open`,
`glidepath.cicd.propose` and `xr.request` (`tests/test_denypaths_pr.py`).

The definition is `agents/parachute.yaml` (tierCeiling T1; `airframe.apps: [parachute]`, so R023 refuses a spec for any
other app; `repos.allow` is the two repos apply writes, which the agent-scope gate holds each PR to). `examples/parachute.appspec.yaml`
is the intent; `examples/parachute-bad.appspec.yaml` is the seeded bad run (a value the chart rejects: `AF-SPEC-001`, nothing opened).

`agents/app-provisioner.yaml` is the general counterpart, added beside parachute rather than replacing it: parachute stays the
narrow A-3 test agent (app `parachute` only), and app-provisioner stands up any app from an AppSpec (or a plain-language
request it first turns into one with `airframe.capabilities`, `explain` and `plan`, asking with `human.request` when
anything is ambiguous) with any option the planner supports, through the same `airframe.apply`. A person's answer starts its next
run (the `answer` trigger, `docs/admin/go-gateway.md`), with the AppSpec carried in the question. It has parachute's tools,
limits and runtime pin; its scope is wider (`airframe.apps: ["*"]`, `repos.allow: ["jfillman/*"]`), which is more
authority than parachute has and is why a person reviews it. What bounds it is unchanged: T1, PRs only, no merge or push
tool, a person merging every PR, and glidepath-api's check of the app's `cicd.yaml` change. Unlike parachute it sets
`profile.airframe.proposeFlight: true`, so it opens the Flight half too, as PRs only a person may merge. `examples/app-provisioner.appspec.yaml` is an example intent (a python app, `inventory-api`, with
ground and flight environments).

Tokens: the app repo's is asked for as `{owner, repo, app}`; the tenants repo's with **no `app`** (the broker refuses it
when one is named, glidepath#236), which `xr.request` now does too. Both need Glidepath's `agentToken` to allow the repo
and the App installed there.

Signed agent commits (the provenance `confirmed-agent` level): commits the adapter makes through the Git data API with the
App's installation token come back `verified: true, reason: valid`, committer GitHub (observed on gate-api PRs #32 and #38,
opened by `hangar-autopilot-agents[bot]`). Clearance's identity check does not read the signature: it needs the PR head to be
the receipt's commit and the trailers to match its record, which apply guarantees (the receipt's `commit` is the branch
head, also when a PR is resumed).

### `airframe.configure`: change an existing app's chart values (W-45)

`airframe.apply` provisions an app once: each step's branch is fixed and a merged step is skipped, so re-running it with an added
`slos:` entry opens nothing, and for an app onboarded some other way it re-proposes files that exist (`APPLY-EXISTS`,
`APPLY-CONFLICT`). `airframe.configure` (T1, `autopilot/airframe_apply.py` `configure`; Go: `gateway/internal/backends/airframe_configure.go`)
is the other half: **one validated change to the chart values of one environment that already exists**, as one pull request for a person to
review. Arguments: `app`, `env`, `values` (only what changes, e.g. `{slos: [{name: ..., service: ..., objective: ..., indicator: {...}}]}`),
and optionally `replace: true`. The result is apply's and `repo.pr.open`'s (`repo`, `pr`, `url`, `commit`, `branch`, `paths`, `state`,
`resumed`; the tool is in the bundle's `pr_tools`), so the agent gates vouch for it the same way.

| Rule | What it does |
|---|---|
| Where the values are | a Ground (lower) environment's, in the app repo `<owner>/<app>`: the `glidepath/envs/` file whose **`envName:` equals `env`**. The file name is only a path (usually `glidepath/envs/<env>.yaml`): every `.yaml`/`.yml` file of the directory is read, the conventional name first. No match is `CONFIGURE-NO-ENV`; two are `CONFIGURE-AMBIGUOUS` |
| Refused | **`pr-*`**: a preview reads `glidepath/pr-env.yaml` from its own pull request's head, so the change belongs on that pull request's branch, not in a new PR (`CONFIGURE-PR-ENV`; a file under `glidepath/envs/` would create a separate static environment). **`agent-*`**: no values file this tool can find (`CONFIGURE-AGENT-ENV`). **Flight environments** (`gitops-<app>/<cluster>/<env>/values.yaml`, a human-merge repository): refused, not proposed. `CONFIGURE-NO-ENV` names that path and says a person changes it. This is not `airframe.apply`'s `proposeFlight` rule (R025): that gates the Flight half of an AppSpec's plan, which has no meaning for a patch to an existing file |
| Validation | `values` against the AppSpec's `chartValues` schema (`CONFIGURE-VALUES`: only human-owned chart keys; `envName`, `release` and unknown keys are refused), then the merged file's chart keys as a whole (`CONFIGURE-MERGED`; keys that are not chart values, such as a release pipeline's, are left alone) |
| Merge | mappings merge key by key (the header comment and every other key are kept). A **list of named entries** (every item a mapping with a unique string `name`: `slos`, `components`, `env`, ...) appends the entries the file lacks, keeps an identical one, and a same-`name` entry with other content is a conflict (`CONFIGURE-CONFLICT`, naming `slos[<name>]`; entries are compared whole, never merged field by field). Any other list, and any scalar, is kept when equal and a conflict otherwise. `replace: true` makes the patch win for those conflicts (an entry is replaced in place) and the PR body lists what was replaced. A patch the file already holds is `state: noop`: nothing is opened |
| One PR, and a retry | the branch is derived from the change: `agent/airframe-<app>-configure-<env>-<hash of env, replace and the canonical patch>` (keys sorted, so the order they are written in does not change the branch or the file; the Go gateway adds a part of the session, as for every branch it makes). **The branch's PR is looked up first**, before the file is read or merged, so a retry is resumed, not re-judged against a base that has moved on: an open PR is returned (`resumed: true`, `path` when it carries one file; only GETs are sent) even if the env file has changed on the default branch since, or now conflicts with the patch; a PR a person closed is returned as `state: closed` and never reopened; a merged PR is judged against a fresh read of the default branch: `state: noop` when the file still holds the change, `CONFIGURE-SUPERSEDED` when it does not or the environment's file is gone. Only a change with no PR reads the file: at **one commit** of the default branch, and the new branch is built on exactly that commit, so a commit that lands on the default branch in between is never written over (the PR merges against the newer base like any PR). A call killed between the ref and the PR is finished by the retry |
| Limits | scope as apply: `profile.airframe.apps` (R023, from the top-level `app` argument), `repos.allow` (the Go gateway checks it itself, before any request), tier T1, GETs and the PR-creating POSTs only, no push to an existing branch, nothing merged. The file it writes is checked against the agent definition's `denyPaths` (and the baseline) after it is found and before anything is written (`GH-PATH`; the Go gateway also refuses it again inside `EnsurePR`, as for every file it writes). A PR that sets a critical-risk key (`extraManifests`) is marked `merge: person` like apply's |

The Clearance core derives the call's target tier from `env` (`dev`, `development`, `sandbox`, `scratch`, `pr-*` and `agent-*` are lower, any
other name upper); the tool is registered with `target: lower` like apply, and whether the core lets a T1 session act on an `env` such as
`test` is the core's policy, not this repo's. No agent definition names `airframe.configure` yet: granting it is a definition change.

## What is NOT built

Checked against this branch (A-7) and gateway-v0.4.1 (clearance v0.30.0's core), the image on hangar-dev, on 2026-11-03.

* `chat.recv` and `chat.send`: no backend (a Tower chat surface is A-8's); no definition names them, and
  `tests/test_definitions_backed.py` fails any that does. The gate copilot asks and is answered through the inbox.
* `airframe.validate` in the image: it needs airframe's `airframe-validate` (helm included), which the image does not
  carry, so the deployment drops it and no bundled definition names it. A-3 chose removal over restoring it: the tool
  stays in the registry and the bundle, `tests/test_airframe_apply.py` fails a definition that names it, and a later
  image with the validator (`AirframeTools(validator=...)`) turns it back on.
* The Flight half of `airframe.apply` is a proposal, not a T2 tool (A-11, below): `airframe.apply` stays T1 and opens the
  Flight PRs for a call with `proposeFlight`, marked for a person to merge. A T2 propose-only sibling for the gitops PR
  (`repo.pr.open_upper`'s shape, with a repo argument the core can classify) would classify them by tier instead of by mark;
  not built.
* `xr.request` and `airframe.apply` against the tenants repo live: built, and the adapter now asks the broker with no
  `app` as glidepath#236 requires; they need Glidepath's `agentToken` to allow `AIRFRAME_TENANTS_REPO` (`AGENT_PIN_TENANTS_REPO`)
  and the agents' App installed there (403, `XR-TENANTS-TOKEN`, until then). Not yet proven against real GitHub.
* `app.api.get` live: built (A-7); Hangar's gateway sets no `APP_API_SERVICES` yet (the Skyport definitions that use
  it are not loaded).
* `HANGAR_LIMITS.tools` in a run: the gateway writes the grant into the AgentRun's `spec.limits.tools`; airframe's
  AgentRun XRD declares the field (jfillman/airframe#140, vendored here), so the API server keeps it once that XRD is
  applied on the cluster.
* Backstage MCP federation.
* A durable event cursor: the event bridge holds glidepath-api's `/v1/events` stream, which is an in-memory buffer
  (glidepath known gap #44), and keeps no cursor of its own, so events sent while it is down are not replayed.
* More than one gateway replica: the Postgres store has one writer (advisory lock). clearance-api, the read side,
  runs two.
* Stable agent identity by ID-JAG: people sign in through people-dex (Hangar D19's interim) and runs authenticate by
  TokenReview until an issuer exists.
* Anything on hangar-prod: Clearance and Autopilot run on hangar-dev only; Tower on hangar-prod reads autopilot-api
  (`AUTOPILOT_API_URL`, the runtime's reads) and clearance-api (Clearance's) across clusters.
* The deployment gate's enforcement at admission (the pulled grant and its policy): Clearance's
  `docs/gate.md`. On Hangar the `clearance-gate-` check is advisory.
* Dropping the `clearance_*` runtime tables in clearance-pg: the R-4 copy moved them to the gateway's database
  (docs/admin/gateway-database.md) and nothing reads them now; dropping them is a separate step. The read
  API keeps api.py's behaviour on unknown query parameters (ignored, where the Go API answers 400) and runs on uvicorn
  without per-phase server timeouts; both come with A-9. The core changes R-3b needed (record kinds for `run.finish`,
  `session.end`, `trigger.release` and coverage-unavailable `tool.call`; `PUT /v1/definitions`; a `via` on a
  person's run; a handler refusal on an outcome; a clock-skew setting and a chain read for tests) are clearance
  v0.28.0, which R-3f adopts, deployed at R-4. The Go port of the gateway is A-9.

## License

Copyright 2026 James Fillman. Licensed under the [Apache License, Version 2.0](LICENSE).
See [NOTICE](NOTICE) for attribution and [CONTRIBUTING.md](CONTRIBUTING.md) for how to contribute.

### A-11: propose (Flight half)

Owner decision 2026-11-12: "when I ask the agent to configure the app, it should configure all the envs I specify", a person approving
anything that touches prod. Glidepath's contract version 2 adds the **`propose`** scope class (a Flight environment added or changed,
the release step into it, a new environment's `cluster` and `production`: an agent may make the change, only in a PR a person merges;
the design and its enforcement are in Glidepath's `docs/admin/contract.md`, "propose"). What this repo does about it:

| Where | What |
|---|---|
| `airframe.apply` | `proposeFlight: true` opens `cicd-flight` and `gitops` as PRs marked for a person to merge: the commit trailer `Hangar-Merge: person`, a "Needs a person to merge" PR body, `merge: person` and `needsPerson: [paths]` in the result (so in Clearance's receipt), step status `awaiting-merge`. The tool still has no merge call at all. |
| R025 | `proposeFlight` is refused (before anything is sent) unless the definition sets `profile.airframe.proposeFlight: true`. `app-provisioner` and `parachute` do (owner decision 2026-11-12, both). A non-boolean is R008. |
| R021 | A `propose` field on `repo.pr.open` (which cannot mark its PR) is refused: `GP-SCOPE-004`, the hint naming `glidepath.cicd.propose` and `airframe.apply`. Changing an existing environment's cluster is still `GP-SCOPE-001`. |
| `glidepath.cicd.propose` | A change glidepath-api reports as `needsPerson` is opened with the same mark. |
| Clearance | The receipt's `merge` and `needsPerson` make `Clearance / agent-scope` neutral ("needs a person: <paths>") until a person merges the PR, success then, and a failure (AS005) if a bot or an agents' login did. Glidepath's readers do not read that neutral as success. |

Stays human whatever the agent asks: secrets, signers, cloud deploy identity, the gates, `deploy.target`, `deploy.chart`, the cloud
blocks, `api`, `gitopsRepo`, `manifestPath`. A field like these in the Flight change makes that step a `humanStep`, not a PR.

### Writing the AppSpec: `airframe.capabilities {section: appspec}` (A-11)

An agent that guesses an AppSpec from the chart fields burns plan calls and can drop part of the request. The `appspec`
section (`airframe_tools.appspec_section`, derived from `schemas/appspec.schema.json` so it cannot drift, under 12,000
characters) lists every top-level field with its meaning, which are required, how `config` (chart values for every
environment) and `overrides` (per environment, deep-merged over config) map onto the chart's top-level values (`env`,
`rollout`, `autoscaling`, `httpRoute`, `components`, ...), and one worked example. The default `airframe.capabilities`
answer is larger than a tool result may be (the runtime clips at 16,000 characters), so its `more` comes first. The
runtime says when it clipped (`[CLIPPED at N of M characters ... narrow with section or kind]`). `parachute` reads the
section once, plans at most three times, stops and asks (`human.request`) rather than send less than was asked, waits for
each merge with `human.request` and continues in the same run, and ends every stop with a resume prompt holding the exact
AppSpec JSON. The run's result (`GET /v1/sessions/{id}/result`) carries `warnings` when it called `airframe.plan` more than
three times or an `airframe.apply` answered ok but never opened a PR.
