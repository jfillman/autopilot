# Autopilot: user guide

For people who **define and run agents**. Autopilot runs on hangar-dev (the Go gateway, `gateway-go-v*` images, since
2026-11-15); Hangar's portal on hangar-prod shows it (the Autopilot and Clearance pages,
and Tower's Agent tab per app). Hangar's `docs/autopilot/roadmap.md` has the
plan.

## Today
- **Write an agent definition** in `agents/` (schema: `schemas/`). It names the agent's tier, the repos and paths it
  may touch, and its budgets. Baseline deny paths (`.tekton/**`, `CODEOWNERS`, `.github/**`, appproject files,
  release files) apply to every agent and cannot be removed.
- **cicd.yaml is scoped by field, not denied whole.** An agent may change a `cicd.yaml` in a pull request, but only
  within Glidepath's contract: fields marked `open` freely, `tighten` fields (sast, imageScan, policyCheck, sbom,
  githubMerge, a step's `required`) only the strict way, and never a `human` field (secrets, allowedCommitSigners,
  deploy target, clusters, gitops repos), a Flight environment, a check-ride step or a required test step. Clearance
  reads the scope rules from Glidepath's contract (glidepath-api's `GET /v1/contract`), evaluates them itself on the file's
  `before` and new content, and denies with the Glidepath rule id (`GP-SCOPE-001` human field, `GP-SCOPE-002` gate loosened,
  `GP-SCOPE-003` Flight environment or tier) and its hint; every problem is listed under `problems`. The generated
  `.tekton/` stays denied whole.
- **Work from the current file.** Each entry in the `files` of `repo.pr.open` and `repo.pr.open_upper` is
  `{path, content, before}`. `content` is the complete new file; there is no `op`, and an entry with one is refused
  (`GH-FILES`). `before` is the file's current content, exactly as `repo.file.get` returned it from the default branch: always
  send it for YAML and JSON files, with an empty text for a new file (a new cicd.yaml is a human's change). For other files
  it is optional. The gateway compares it with the file before it writes anything, and refuses the pull request
  (`GH-BEFORE`) when they differ: read the file again and redo the change. A file that is not text or is over 1 MiB cannot be compared.
- **Score it with Preflight.** Cases in `preflight/cases/` run deterministically against a definition; a case must
  be able to fail, and the harness checks that it can: `autopilot preflight run --case <id>` scores a
  scripted good run, `--seeded-bad` the run the case exists to catch (docs/admin/preflight.md).
- **Plan an application from one statement.** The AppSpec planner (`src/autopilot/airframe_plan.py`, example in
  `examples/parachute.appspec.yaml`) produces the ordered change set that creates an app, its environments and
  their configuration, without touching a repo.

- **Ask Airframe through Clearance.** An agent with the `airframe.*` tools (`agents/airframe-operator.yaml`) can
  read what Airframe offers (`airframe.capabilities`), check env-file or values content before proposing it
  (`airframe.validate`, airframe's own validator: AF-* rule ids, JSON pointers, hints; not in Hangar's gateway image,
  so no bundled agent holds it), look up a rule or a
  condition reason (`airframe.explain`), plan an AppSpec (`airframe.plan`: without `baseCicd` it
  reads the app's cicd.yaml from its repository), and read an app's XR conditions, an environment's Argo CD Application and Rollout, and an XR's verify
  checks (`airframe.status`, `airframe.describe`, `airframe.verify`). Those three read the cluster and are limited
  to the apps under `profile.airframe.apps` (none listed means none). `verify` never reads a Secret or opens a
  port-forward: those checks come back `skipped` with the reason. A Flight environment's Application and Rollout
  run on its own cluster; `describe` says so.

- **Stand an app up from one statement.** `agents/parachute.yaml` runs `airframe.apply` on an AppSpec
  (`examples/parachute.appspec.yaml`): it opens the plan's first pull request (the tenants repo: the app and its Flight
  environments), and you merge it. Run it again with the same AppSpec and it opens the next (the app's repo: its Ground
  environments and cicd.yaml) once the platform has created the repo; each call opens one, or tells you which is waiting
  on you. It never merges. Both `agents/parachute.yaml` and `agents/app-provisioner.yaml` also open the Flight half (the Flight fields of cicd.yaml,
  `gitops-<app>`) as pull requests that only a person may merge (they say `Needs a person to merge`, and
  `Clearance / agent-scope` is neutral until one does and red if a bot does); a field that stays human comes back as
  `humanSteps`. While a run waits for a merge it asks you with the PR link, what merging it does and what comes next, and tells you when it sees the merge. If a run is interrupted, run it again: it picks up from GitHub and opens no duplicate.
  A spec the chart rejects (`examples/parachute-bad.appspec.yaml`) opens nothing and says which field.
  `agents/parachute.yaml` is the narrow test agent and only takes `parachute`; `agents/app-provisioner.yaml` does the same
  for any app (`examples/app-provisioner.appspec.yaml`) and can start from a plain-language request, asking you when
  something is ambiguous. Both stop at every PR for you to merge. With `app-provisioner`, merge the PR and then answer its question
  (any words will do): the answer starts its next run, which checks on GitHub that the PR is merged and opens the next one. The JSON at
  the end of a question is the AppSpec it carries to that run; leave it alone. You have 7 days to answer, and answers start at most 15
  runs. After that, or if the AppSpec is too long for a question, start the agent yourself with the RESUME PROMPT from its last report.
  Answer a "waiting" question (the platform has not finished something yet) only once the wait is over: an answer sent too early
  counts as a repeat of the same question. After two repeats the agent stops asking, so the answer starts nothing more. To start it
  again, open the portal's Autopilot pages, choose Run on `app-provisioner` and paste the RESUME PROMPT from its last report as the input.
  `parachute` is always started again that way.

- **Propose a release through Glidepath.** An agent with `glidepath.promote` or `glidepath.rollback`
  (`agents/release-proposer.yaml`) proposes a promotion to the next Flight environment, or a rollback to one of the
  environment's rollback-plan targets: glidepath-api starts the app's release run, which opens the gitops PR, and a
  person merges it. Read the plan first (`glidepath.environments.list`, `glidepath.environments.rollbackPlan`), pass
  `dryRun: true` to check everything without starting anything, and follow the release with
  `glidepath.releases.get`. Retrying the same call starts no second run. A refusal (out of order, a Ground target,
  a target not in the plan) comes back as a denial with Glidepath's rule (`GP-API-422`) and hint. The definition
  lists no tool that reaches GitHub, so the merge is always a person's. `tools/glidepath_release_smoke.py` runs it
  against a live glidepath-api (dry run unless `--propose`).

- **Change an app's `cicd.yaml` through Glidepath.** `glidepath.cicd.validate` (T0) takes a JSON merge patch and asks
  glidepath-api what it would mean: valid or not, each finding with its `GP-*` rule and fix, every field the change
  touches with its scope (`open`, `tighten`, `human`), and the resulting file. `glidepath.cicd.propose` (T1,
  `agents/coding-agent.yaml`) asks the same and, when the change is clean, opens the pull request: one commit of
  `cicd.yaml` on the app's own repo (`repo: owner/<app>`), as the agents' App, with the verdict and the changed fields
  in the PR body; a person merges it. A change an agent may not make (a `human` field, a gate turned off, a Flight
  environment) is refused with the same `GP-SCOPE` rule the PR's `cicd-validate` check would post, before anything
  exists on GitHub. The PR counts against `openPrs` and carries the agent gates' receipt like `repo.pr.open`. A
  `repo.pr.open` whose files include the app's root `cicd.yaml` (a code change with its pipeline step, say) gets the
  same verdict first, so no `cicd.yaml` reaches GitHub through Clearance without it; R021 still runs on every
  `cicd.yaml`, at any depth.

- **Run an agent.** From the portal's Autopilot pages, a person's Run starts an in-cluster agent as an `AgentRun` with
  your input as its prompt and the definition's `runtime.instructions` beside it; its session has the definition's
  budgets, and a child run's budget comes out of its parent's. A run hands back its answer as it ends
  (`run_finish`), kept 30 days on the run's page. Agents can also start on a schedule (`triggers` interval) or on a
  Glidepath event.
- **Keep a definition in your app's repo.** An `Agent` XR (airframe `xrds/agent.yaml`) pins one commit of a definition
  file in the app's own repository; the gateway loads it beside the bundled `agents/` (Autopilot M4). Its release is
  reviewed through the deployment gate (Clearance `review.py`).
- **Answer an agent.** `human.request` questions arrive in the portal; the session's owner or the definition's `owner`
  group answers. For an agent with an `answer` trigger the answer also starts its next run, as the person who answered and with
  the original input and the replies; the form says which round it is, or why no run starts. Freeze or end a session, and hold or release an agent's triggers, from the same pages.
- **Use your own MCP client.** Sign in through people-dex (`tools/hangar_login.py`, the README's "Signing in as a
  person") and call Clearance's tools as yourself; Clearance enforces the definition's envelope, but your client is
  the agent. When you are done, `session_close` ends your session at once (it is recorded, and any runs it spawned
  are deleted) instead of leaving it open until its TTL; only you can close your own session this way.
  If your client says "Dynamic Client Registration rejected (HTTP 404)", it has no token: use the `headersHelper`
  from that README section (OAuth with dynamic registration is not supported here).

## Not yet
Tools without a backend on Hangar (`chat.*`, `airframe.validate`; no definition names them), `xr.request` and `airframe.apply` waiting on
Glidepath's broker to allow the tenants repo (`airframe.apply` leaves the Flight half to people), `app.api.get` with no services configured, and the Skyport agents that
need them; the README's "What is NOT built" has the full list.

Run the tests: `./.venv/bin/python -m pytest -q` (no cluster needed).
