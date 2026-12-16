# Autopilot: admin guide

For people **running** Autopilot. On Hangar it is installed by apron's `templates/55-autopilot/` (rendered into the
cluster repo, synced by Argo CD): the gateway, its read API autopilot-api, the gateway's CNPG database `autopilot-pg`,
people-dex, the AgentRun grants, agent-sandbox and the run reaper, all on hangar-dev. The `cluster.yaml` `autopilot:`
keys turn each feature on. The gateway is the Go one, `ghcr.io/jfillman/autopilot-gateway-go`, pinned by tag and digest
(`gateway-go-v*`, Apron's `autopilot.gateway.go.tag` and `.digest`), since the A-9 cutover on 2026-11-15; from the R-4 cutover
(2026-11-03) until then it was the Python image (`gateway-v*`, no longer built). It calls the Clearance core of apron `55-clearance`.

## The Go gateway (A-9, deployed)
`gateway/` is the gateway in Go, and the one hangar-dev runs since the hard cutover of 2026-11-15 (`gateway-go-v*` images;
Apron's `autopilot.gateway.implementation: go`). The Python gateway's image is no longer built; its code stays as the reference
the Go fixtures are generated from, and the sections below that describe `src/autopilot/serve.py` describe that reference. What the
Go gateway carries, how it was proven equal, and what remains: [go-gateway.md](go-gateway.md); release and rollback: [go-gateway-release.md](go-gateway-release.md).

## The gateway image
The Python `autopilot-gateway` (`src/autopilot/serve.py`; its image is no longer built) was the deployable gateway for Hangar until the Go cutover. Its code
is this repo's `src/autopilot/engine/` (moved from clearance v0.26.1 in R-3a). From R-3b it asks the Clearance core
(`CLEARANCE_CORE_URL`) for every decision and writes every record through it; it holds no evidence. It serves the
streamable-HTTP MCP app on `PORT` (8080) at `/mcp`, `GET /healthz` unauthenticated for probes. Every variable, and the
RBAC each backend needs, is in the README's [Running the gateway](../../README.md#running-the-gateway). In short:
- **One replica of the gateway.** The read API (`autopilot-gateway api`, [The read API](#the-read-api); the Deployment
  is still named clearance-api on hangar-dev) is a separate Deployment with two replicas on a read-only role. The gateway's own Postgres (`GATEWAY_DSN`, not
  clearance-pg: [gateway-database.md](gateway-database.md)) takes an advisory lock; a second writer on the same
  database exits at start. The gateway holds one connection and does not reconnect: a database error from any
  operation ends the process (exit 70) and the kubelet restarts it, which reloads the sessions. The expiry
  sweep pings the database first, so a lost connection is found within `AUTOPILOT_EXPIRE_SECONDS` with no traffic.
- **The Clearance core.** `CLEARANCE_CORE_URL` (required), and a projected service-account token at
  `CLEARANCE_CORE_TOKEN_FILE` (default `/var/run/secrets/tokens/clearance-core`) whose audience is the core's
  `AUTOPILOT_AUDIENCE` (default `clearance`). The core registers the gateway's identity as provider
  `autopilot-gateway` in `CLEARANCE_PROVIDERS`, with `"definitions": true` (clearance v0.28.0): the gateway publishes
  its cluster-pinned definitions to the core (`PUT /v1/definitions`), which records each change, and a provider
  without it is refused. The same publish carries the image's own agents (`agents/`: `parachute`, `app-provisioner`, ...)
  as `bundled`, each with this gateway's version (`AUTOPILOT_GATEWAY_VERSION`): the core must know every agent the gateway
  can run, or `Clearance / agent-scope` fails AS004 ("not in this deployment") on its pull requests. The core needs no
  `CLEARANCE_AGENTS_DIR` for this, and one that mounts the same files is fine (identical documents are ignored). It needs
  clearance with `bundled` (the release after v0.41.4); an older core refuses the field, the gateway logs a warning and
  publishes the pins without it, and the bundled agents' PRs keep failing AS004 until the core is upgraded. With
  `AGENT_XRS_ENABLED` off the gateway publishes the bundled set at start and retries until the core takes it. For example
  `[{"name": "autopilot-gateway", "version": "<gateway tag>", "principals": ["autopilot-system/autopilot-gateway"],
  "definitions": true}]`. A NetworkPolicy must let the gateway reach the core, and nothing but
  the core and clearance-api reach clearance-pg.
- **The provider contract.** The gateway is a Clearance runtime provider ([provider.md](provider.md)): it asks
  first, acts only on yes, applies the spend, reports one outcome per allowed decision (model calls too, with
  `receipt.stream`), and fails closed. The core stamps its records with the `version` of its `CLEARANCE_PROVIDERS`
  entry: keep it equal to the image tag, which the start line prints as `provider=autopilot-gateway/<tag>`
  (`AUTOPILOT_GATEWAY_VERSION`, set by the image build). Never set `GATEWAY_CONFORMANCE_CONTROL` in a deployment:
  it turns on the test-only conformance control interface (`autopilot-gateway conformance-control`).
- **Outage policy.** When the core is unreachable the gateway denies every T1-and-above call, session open, spawn
  and model call (rule `CORE-UNAVAILABLE`); T0 reads too, unless `GATEWAY_OUTAGE_ALLOW_READS=true`, which lets
  unscoped reads run and records them later as coverage-unavailable. 1 s per attempt (`CLEARANCE_CORE_TIMEOUT`), one retry (timeout, connection failure or 503; never a 4xx), a breaker after 5
  consecutive failed calls (a call counts once its retry failed too). The README's [outage policy](../../README.md#the-outage-policy) has every branch. `GET /healthz` shows the
  breaker.
- **Not the gateway's any more.** The evidence DSN, the deployment gate, provenance, definition review and the GitHub
  App are the core's: `CLEARANCE_DSN`, `CLEARANCE_VERIFIERS`, `AGENT_LOGINS`, `CLEARANCE_GITHUB_APP_*` and
  `CLEARANCE_GITHUB_OIDC_*` set on the gateway stop it at start.
- **Read-only root, uid 65532.** Nothing is written at runtime; no volume is needed.
- **Identity.** One ServiceAccount (`autopilot-system/autopilot-gateway`): `system:auth-delegator` (TokenReview, for every
  caller), Role `clearance-agentruns` in `autopilot-runs` (AgentRuns), ClusterRole `clearance-airframe-reader`
  (Airframe reads, and Argo CD Applications for `argo.app.get`), and glidepath-api's ClusterRoles when
  `GLIDEPATH_API_URL` is set.
- **Only real backends.** Each is on when configured: glidepath-api (`GLIDEPATH_API_URL`), Airframe and Argo CD reads,
  Argo CD syncs of lower Applications (`ARGO_SYNC_ENABLED`), PRs as the agents' App through Glidepath's broker
  (`GITHUB_PR_ENABLED`), `catalog.read` (`BACKSTAGE_URL`), `metrics.query` and `logs.query`, the model proxy
  (`MODEL_KEY_FILE`), event and schedule triggers, `Agent` XR pins, and artifacts on the durable store.
  `xr.request` (with GitHub PRs; `XR_REQUEST_ENABLED=0` turns it off) and `app.api.get` (`APP_API_SERVICES`) too.
  `chat.*` and `airframe.validate` have no handler in the image, so their calls are refused as "no backend", and no
  bundled definition names them (`tests/test_definitions_backed.py`); nothing is faked.
  `airframe.apply` (A-3) needs `GITHUB_PR_ENABLED=1` and `AIRFRAME_ENABLED=1`: it opens PRs through the same broker and
  token file as `repo.pr.open`, asking the broker for the tenants repo (`AIRFRAME_TENANTS_REPO`) with no `app`, so Glidepath's
  `agentToken` must allow that repo (`AGENT_PIN_TENANTS_REPO`) and the agents' App be installed there, and it asks glidepath-api
  to check the cicd.yaml change (`GLIDEPATH_API_URL`). It keeps no state: a restarted core resumes from GitHub. It writes to
  GitHub only by creating new branches and PRs, and every merge is a person's. The Flight half is opened only for a call that sets `proposeFlight`,
  which the core allows only a definition with `profile.airframe.proposeFlight` (R025; app-provisioner has it), as PRs marked for a person to merge
  ([propose](../../README.md#a-11-propose-flight-half)).
  `airframe.configure` (W-45) needs the same two flags and the same token file and broker, and no tenants repo or glidepath-api: it opens one PR on
  the app's own repo that changes the chart values of one existing static lower environment (the `glidepath/envs/` file whose `envName` is the
  environment), for a person to review ([README](../../README.md#airframeconfigure-change-an-existing-apps-chart-values-w-45)). It refuses `pr-*`
  previews, `agent-*` and Flight environments. No bundled definition names it yet.
- **Logs to Loki.** `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` sends a copy of every INFO-and-above log line (DEBUG stays on stderr) to the cluster's OpenTelemetry
  collector over OTLP/HTTP JSON (`otlp_logs.py`, standard library only; a bounded queue, batches with a 5 s deadline,
  and a collector outage drops lines, never blocks a call). The read API (`autopilot-gateway api`) does the same as `autopilot-api`. On Hangar apron sets it with `OTEL_SERVICE_NAME` and the
  pod's namespace and name, so `{service_name="autopilot-gateway"}` and `{k8s_namespace_name="autopilot-system"}`
  find them in Loki.
- **Triggers.** Event triggers (`EVENTS_ENABLED`) and interval triggers (`SCHEDULES_ENABLED`) launch once per
  (agent, trigger key) across restarts: the key is claimed in the gateway's database first. The event bridge saves
  its glidepath-api cursor there and resumes from it; a reconciliation sweep reads glidepath-api's run records so a
  `pipelinerun.finished` whose event was lost still launches; a slot the gateway was down for is recorded `missed`.
  Prometheus metrics on `METRICS_PORT` (9090) and the alerts for the gap: [trigger-durability.md](trigger-durability.md)
  (Built, A-5; the PodMonitor, NetworkPolicy and PrometheusRule are a manifest for apron).
- **Expiry.** Every `AUTOPILOT_EXPIRE_SECONDS` (60) the gateway closes sessions past their deadline and deletes their
  AgentRuns, each deletion a record; a failed deletion is recorded and retried next sweep. The same sweep posts what
  waits in the outbox once the core answers.
- **Local run:** `AUTOPILOT_EPHEMERAL=1` (in-memory store, nothing kept) and a core, e.g.
  `clearance core --memory --insecure-dev-auth` with `CLEARANCE_PACKS=hangar` and `CLEARANCE_PROVIDERS` naming the
  gateway (with `"definitions": true`); tool calls that need the cluster fail as backend errors.

## The read API
Status: **live on hangar-dev** since the R-4 cutover (2026-11-03): the `autopilot-api` Deployment, two replicas;
Tower reads it through `AUTOPILOT_API_URL`. `autopilot-gateway api` (`src/autopilot/read_api.py`, `api_serve.py`) is the
gateway's own read API: agents and their trigger holds, sessions, run results, the run tree, the human inbox, trigger
history and the runtime catalog, with the same paths, answers and roles clearance's `api.py` had (contract:
`contract/autopilot-api.json`, generated by `tools/gen_api_contract.py`). The README's
[Running the read API](../../README.md#running-the-read-api) lists every route and variable.
- **Read only.** Its own DSN (`GATEWAY_API_DSN`), every connection forced read-only with a 5 s statement timeout, a
  pool of `GATEWAY_API_POOL` (5). No writer lock, no migration: it runs as many replicas as reads need.
- **Which tables.** Only the gateway's own database's (`gateway_*`, R-3b). `GATEWAY_API_TABLES=clearance` (clearance
  v0.26.1's `clearance_*` tables on clearance-pg) is retired at R-4 and refused at start; `GATEWAY_API_TABLES=gateway`,
  which apron's Deployment still sets, is accepted and ignored for one release. `/readyz` reads `gateway_sessions`, so
  a DSN without the gateway's tables is not ready rather than serving empty lists.
- **Not Clearance's reads.** Evidence, receipts, provenance, the deployment gate's changes and policy, the decision
  policy and its explainer are clearance-api's (the Go `clearance api`); here they are 404, and `/v1/contract` names
  clearance-api (`CLEARANCE_API_URL`) as `clearance`. A caller (Tower's Clearance backend) routes each operation by the
  two contracts.
- **Who sees what.** An auditor (`GATEWAY_API_AUDITORS`) everything; a person their own sessions and their teams'
  agents' (the Backstage directory), an app's events when they own it; a delegate (`AUTOPILOT_DELEGATES`, Tower) what
  the person named in `X-Hangar-On-Behalf-Of` may; a notifier (`GATEWAY_API_NOTIFIERS`) the inbox feed only.
- **Cutover (done, R-4, 2026-11-03).** autopilot-api serves the runtime's reads and the Go `clearance api` serves
  Clearance's. The pre-R-3c `CLEARANCE_API_*` names (`CLEARANCE_API_DSN` and the rest) no longer configure it.

## What an install needs
- **Clearance**, a standalone deployment (https://github.com/jfillman/clearance: `clearance core`, its image and
  chart). It needs no Airframe and no Glidepath; on Hangar it runs with the Hangar pack (`CLEARANCE_PACKS=hangar`),
  and the gateway (`autopilot.gateway.hangar_gateway`, deployed as `autopilot-gateway`, above) calls it.
  `tools_list` shows exactly the tools the deployment was built with. Its write permission is one namespaced Role on `agentruns` in
  `autopilot-runs` (used by `src/autopilot/kube_runs.py`: create and delete, nothing else). For the `airframe.*` tools it reads, cluster-wide and read-only, `catalog.hangar.io/*` and
  `argoproj.io` applications and rollouts (ClusterRole `clearance-airframe-reader`, gitops-hangar-dev#40), and
  nothing else: no Secrets, ConfigMaps or pods. The adapter (`src/autopilot/airframe_api.py`) enforces the same
  allowlist itself, GET only, so an RBAC mistake alone still reads nothing more. It needs the API server URL, the
  CA file and a projected ServiceAccount token file (re-read every call). `airframe.validate` needs airframe's
  `airframe-validate`: the script from an airframe checkout with python3, pyyaml, jsonschema and helm, or the
  `tools/validate.Containerfile` image run with the content directory mounted read-only. The image has neither, so no
  definition names it (A-3 removed it from the definitions instead of adding the validator to the image).
- **Live check**: `tools/airframe_smoke.py` drives the tools through MCP against a cluster with a 10-minute token
  (`kubectl create token clearance -n autopilot-system --duration=10m`) and compares them with `kubectl get`.
- **provider-kubernetes RBAC** for the objects an `AgentRun` renders (Namespace, ResourceQuota, ServiceAccount,
  two NetworkPolicies, the agent-sandbox Sandbox): the cluster repo's `55-autopilot/agentrun-grants/` (apron
  template), shipped only with the ValidatingAdmissionPolicy that confines it to run namespaces (decision D15).
- **Expiry** cannot come from Crossplane re-invocation: on Crossplane 2.3 a function's response TTL is only honoured
  with the beta realtime-compositions flag, and the poll floor is one minute. Use the Sandbox `shutdownTime`
  (Kubernetes SIG Agent Sandbox v1.0.x, measured to expire within a second) or the Job's `activeDeadlineSeconds`.
- **A separate GitHub App** for agents, so their API budget cannot starve CI.

## Reading
The measured answers to the open questions (U1 to U12), the decision log and the M0 to M5 plan are in Hangar's
[`docs/autopilot/roadmap.md`](https://github.com/jfillman/hangar/blob/main/docs/autopilot/roadmap.md) and
[`decisions.md`](https://github.com/jfillman/hangar/blob/main/docs/autopilot/decisions.md).
