# autopilot

Autopilot runs AI agent workloads with bounded authority and every action on the record. This repo holds the AI
gateway (the MCP surface agents call: sessions, budgets, tool dispatch, model proxy), the code that plugs Hangar into
it and into Clearance, the agent definitions, the Preflight evaluation cases and the AppSpec planner. The Go gateway
(`gateway/`) is the deployed one; the Python gateway (`src/autopilot/`) is no longer built and stays as the reference the Go fixtures are generated from.

Hangar is an internal developer platform: a Crossplane control plane, Argo CD/GitOps delivery, a Backstage portal
(the Tower plugin plus the backstage app), the Glidepath CI/CD engine, Apron (installs it onto clusters), Airframe
(XRDs, compositions and the app chart) and Autopilot (bounded AI agent workloads).

## Layout

- `gateway/` the Go gateway, the deployed one (own `go.mod`, `Dockerfile`, `cmd/`, `internal/`).
- `src/autopilot/` the Python reference gateway (`engine/`), planner, Hangar tools, Preflight, CLI (`autopilot`); no image is built from it.
- `agents/` agent definitions (YAML); `preflight/cases/` Preflight evaluation cases; `schemas/` JSON schemas.
- `policy/hangar/` the Hangar policy bundle and the names passed to the Clearance core (`core-env.json`).
- `runtime/` the generic agent runtime image and its variants (`catalog.yaml`); `contract/` the generated API contract.
- `tools/gen_*.py` generators with `--check` modes; `tests/` pytest suite; `docs/` user and admin docs.

## Build, test, lint

There is no Makefile and no linter. `.github/workflows/test.yaml` (every push and pull request) runs:

- `pip install -e ".[test]"`, then `autopilot preflight run --all`, then `pytest -q`.
- The suite needs the Clearance core binary copied from the released image at the pinned `CLEARANCE_REF` (`CLEARANCE_CORE_BIN`), the release's
  published `golden-corpus.jsonl` (`CLEARANCE_CORPUS_DIR`; CI downloads it and checks it against `SHA256SUMS`; Clearance's source is never checked out), sibling
  checkouts of airframe and glidepath (`HANGAR_TECH`), and Postgres (`AUTOPILOT_TEST_PG`); see the workflow's `env` and steps.
- Go gateway, from `gateway/`: `go vet ./...` and `go test -race -count=1 ./...` (`gateway-go-image.yaml` runs these on
  pull requests that touch `gateway/`, `agents/`, `schemas/`, `runtime/catalog.yaml` or `preflight/cases/`, with the
  `tools/gen_gateway_*.py --check` generators).

## Releases and versioning

Images are released by git tag, cut by the manager (`CHANGELOG.md`): `gateway-go-vX.Y.Z` builds `ghcr.io/jfillman/autopilot-gateway-go`,
the deployed gateway (`docs/admin/go-gateway-release.md`); the Python image (`gateway-v*`) is no longer built; `runtime-v*` and `runtime-<name>-v*` build the agent runtime images. Pin by tag and digest.
`CHANGELOG.md` says what each gateway tag adds; new entries go under `Unreleased`.

## Rules

- Work from an approved spec (its status line says `approved` and gives the date). If your task does not trace to
  one, or the spec does not answer a question you need answered, stop and ask: open an issue in this repository
  labelled `needs-architect` with the question, what you checked and what you would do if you had to choose.
  Decisions that belong to the owner are labelled `needs-james`.
- One task, one pull request. Branch from `main`, never push to `main`, do not merge your own pull request. Follow
  CONTRIBUTING.md, including the sign-off where it asks for it (`git commit -s`).
- No hardcoded cluster names or GitHub owners in code or config: they are configuration.
- Clearance is a separate product. Use it only through its published images, charts, APIs and clients, at a pinned
  version. Never vendor its code or rely on an unpublished detail. Needing a change there goes to the architect.
- Say what is true: done means demonstrated by the acceptance criteria. Name checks you skipped or that fail, and
  separate what you verified from what you assume.
- This repository is public: no account ids, bucket names, real identifiers or business reasoning in files, commit
  messages, pull request text or issues.

## Gotchas

- The Clearance version is pinned in three places that move together: `CLEARANCE_REF` in `test.yaml`, the client pin in
  `pyproject.toml` (the release's published wheel URL with its sha256 from the release's `SHA256SUMS`; `uv.lock` follows) and the `github.com/jfillman/clearance` requirement in `gateway/go.mod`.
- `contract/` and the `tools/gen_gateway_*.py` outputs are generated; CI checks them with `--check`.
- The AppSpec schema is vendored from airframe's `contract/appspec.schema.json`; `tests/test_airframe_plan.py` fails when it
  drifts (when an airframe checkout is present, as in CI).
- A tag or package that is new on ghcr.io starts private; it has to be made public once.
