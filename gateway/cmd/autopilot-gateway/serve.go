package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/auth"
	"github.com/jfillman/autopilot/gateway/internal/backends"
	"github.com/jfillman/autopilot/gateway/internal/core"
	"github.com/jfillman/autopilot/gateway/internal/dbindex"
	"github.com/jfillman/autopilot/gateway/internal/definitions"
	"github.com/jfillman/autopilot/gateway/internal/dispatch"
	"github.com/jfillman/autopilot/gateway/internal/mcpserver"
	"github.com/jfillman/autopilot/gateway/internal/metrics"
	"github.com/jfillman/autopilot/gateway/internal/modelproxy"
	"github.com/jfillman/autopilot/gateway/internal/pgstate"
	"github.com/jfillman/autopilot/gateway/internal/readapi"
	"github.com/jfillman/autopilot/gateway/internal/runs"
	"github.com/jfillman/autopilot/gateway/internal/session"
	"github.com/jfillman/autopilot/gateway/internal/tools"
	"github.com/jfillman/autopilot/gateway/internal/triggers"
	"github.com/jfillman/clearance/client"
)

const anthropicAPI = "https://api.anthropic.com"

// config is the environment of a Go gateway: the Python gateway's variable names, for the part this slice carries.
type config struct {
	port, modelPort        int
	coreURL, coreTokenFile string
	// clearanceAPIURL is clearance-api (CLEARANCE_API_URL, optional): where a Preflight score reads the paths a run's writes touched.
	clearanceAPIURL         string
	clearanceAPIAllowHTTP   bool   // CLEARANCE_API_ALLOW_HTTP (Go only, default off): the URL may be plain http
	clearanceCAFile         string // CLEARANCE_CA_FILE (optional): extra CA certificates (PEM) the calls to the core and clearance-api trust
	dsn                     string
	agentsDir               string
	audience, modelAudience string
	runAudiences            []string
	coreTimeout             time.Duration
	resourceURL, issuerURL  string
	allowReads              bool
	expireEvery             time.Duration
	callTimeout             time.Duration
	prometheusURL, lokiURL  string
	modelRoutes             map[string]string
	modelKeyFile            string
	modelTimeout            time.Duration
	pgConns                 int32
	preflightKeep           int // PREFLIGHT_KEEP_PER_AGENT: Preflight ledger rows kept per agent (default 50, at least 1)
	metricsPort             int // METRICS_PORT: the Prometheus endpoint (0: off)
	auth                    authConfig
	reads                   readSettings
	// The people's side (A-9 S3): who may act for a person (delegates) and who may manage every agent (admins), as globs; the
	// triggers (the event bridge on glidepath-api, the interval scheduler, the reconciliation sweep).
	delegates, admins    []string
	eventsEnabled        bool
	glidepathURL         string
	glidepathAllowHTTP   bool // GLIDEPATH_API_ALLOW_HTTP (Go only, default off): the URL may be plain http
	glidepathTokenFile   string
	schedulesEnabled     bool
	reconcileEvery       time.Duration // 0: the sweep is off
	reconcileWindowHours int
	runtimeImages        []string
	preflightCasesDir    string
	hangar               hangarSettings
	defs                 defsSettings // the definition set: the Agent XR loader (A-9 S4)
}

type configError string

func (e configError) Error() string { return string(e) }

func getenv(env func(string) string, k, d string) string {
	if v := env(k); v != "" {
		return v
	}
	return d
}

func boolEnv(env func(string) string, k string, d bool) bool {
	v := strings.ToLower(strings.TrimSpace(env(k)))
	switch v {
	case "":
		return d
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return d
}

func number(env func(string) string, k string, d float64) (float64, error) {
	v := env(k)
	if v == "" {
		return d, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, configError(k + " is a number")
	}
	return f, nil
}

// unported are variables of the Python gateway whose features this slice does not carry. Starting with one set would
// mean running without something the operator asked for, so the gateway refuses (docs/admin/go-gateway.md).
//
// A-9 S3 carries EVENTS_ENABLED (the event bridge) and with it GLIDEPATH_API_URL, which the bridge reads and nothing else of the Go
// gateway does yet: it is accepted only together with EVENTS_ENABLED (see configFromEnv). EVENTS_RABBITMQ_ENABLED is refused, as the
// Python gateway refuses it: the RabbitMQ source is designed and not built.
var unported = []string{"EVENTS_RABBITMQ_ENABLED", "AUTOPILOT_EPHEMERAL", "CLEARANCE_EPHEMERAL"}

// strictFlag is Python's _flag: 1/true/yes/on, 0/false/no/off, nothing is the default, anything else is an error.
func strictFlag(env func(string) string, k string, d bool) (bool, error) {
	switch v := strings.ToLower(strings.TrimSpace(env(k))); v {
	case "":
		return d, nil
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, configError(fmt.Sprintf("%s must be 0 or 1, not %q", k, env(k)))
	}
}

// list is Python's _list: comma separated, trimmed, empties dropped.
func list(v string) []string {
	var out []string
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func configFromEnv(env func(string) string) (*config, error) {
	var stale []string
	for _, k := range unported {
		if env(k) != "" {
			stale = append(stale, k)
		}
	}
	events, err := strictFlag(env, "EVENTS_ENABLED", false)
	if err != nil {
		return nil, err
	}
	if len(stale) > 0 {
		return nil, configError(strings.Join(stale, ", ") + ": not carried by the Go gateway yet (docs/admin/go-gateway.md); unset them, or keep running the Python gateway")
	}
	if m := coreOnlySettings(env); m != "" {
		return nil, configError(m)
	}
	if m := retiredSettings(env); m != "" {
		return nil, configError(m)
	}
	c := &config{}
	c.eventsEnabled = events
	if c.schedulesEnabled, err = strictFlag(env, "SCHEDULES_ENABLED", false); err != nil {
		return nil, err
	}
	// The reconciliation sweep: 0 turns it off, else at least 30 s; its window reaches back at most as far as glidepath-api's
	// sinceHours (744).
	rec := 300.0
	if strings.TrimSpace(env("RECONCILE_SECONDS")) == "0" {
		rec = 0
	} else if rec, err = number(env, "RECONCILE_SECONDS", 300); err != nil {
		return nil, err
	} else if rec <= 0 {
		return nil, configError("RECONCILE_SECONDS must be positive")
	}
	if rec != 0 && rec < 30 {
		return nil, configError("RECONCILE_SECONDS is at least 30 (or 0 to turn the sweep off)")
	}
	c.reconcileEvery = time.Duration(rec * float64(time.Second))
	win, err := number(env, "RECONCILE_WINDOW_HOURS", 24)
	if err != nil {
		return nil, err
	}
	if win <= 0 || win != float64(int(win)) {
		return nil, configError("RECONCILE_WINDOW_HOURS must be a positive whole number")
	}
	if win > float64(triggers.MaxWindowHours) {
		return nil, configError(fmt.Sprintf("RECONCILE_WINDOW_HOURS is at most %d: the trigger ledger keeps its rows %d hours, and a window that reached past them would launch a run whose row was pruned again (the Python gateway allows 744)",
			triggers.MaxWindowHours, int(triggers.Retention.Hours())))
	}
	c.reconcileWindowHours = int(win)
	c.delegates, c.admins = list(env("AUTOPILOT_DELEGATES")), list(env("AUTOPILOT_ADMINS"))
	for _, d := range c.delegates {
		// A delegate may name any person, so it is named by where it runs: a literal namespace (and cluster), and a name that may be a
		// pattern. `*`, a leading wildcard and a wildcard namespace are refused (the Python gateway takes any glob).
		if err := dispatch.ValidateDelegateGlob(d); err != nil {
			return nil, configError("AUTOPILOT_DELEGATES " + err.Error())
		}
	}
	c.runtimeImages = list(env("RUNTIME_IMAGES_EXTRA"))
	c.preflightCasesDir = env("PREFLIGHT_CASES_DIR")
	c.dsn = env("GATEWAY_DSN")
	if c.dsn == "" {
		return nil, configError("GATEWAY_DSN is required")
	}
	c.coreURL = env("CLEARANCE_CORE_URL")
	if c.coreURL == "" {
		return nil, configError("CLEARANCE_CORE_URL is required: the Clearance core decides every call")
	}
	if !strings.HasPrefix(c.coreURL, "http://") && !strings.HasPrefix(c.coreURL, "https://") {
		return nil, configError("CLEARANCE_CORE_URL is an http(s) URL")
	}
	c.coreTokenFile = getenv(env, "CLEARANCE_CORE_TOKEN_FILE", "/var/run/secrets/tokens/clearance")
	// The gateway's own Clearance token (CLEARANCE_CORE_TOKEN_FILE) goes to clearance-api on every Preflight score: https, unless the operator says plain http in a setting of
	// its own (as BACKSTAGE_URL and GLIDEPATH_API_URL; nothing here treats a host name as special). Only `serve` sends a token to it: `api`
	// reads the same URL to name it in /v1/contract and sends nothing, so it has no such rule.
	if c.clearanceAPIURL = env("CLEARANCE_API_URL"); c.clearanceAPIURL != "" {
		if c.clearanceAPIAllowHTTP, err = strictFlag(env, "CLEARANCE_API_ALLOW_HTTP", false); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(c.clearanceAPIURL, "https://") && !(c.clearanceAPIAllowHTTP && strings.HasPrefix(c.clearanceAPIURL, "http://")) {
			return nil, configError("CLEARANCE_API_URL must be an https URL: the gateway's Clearance token is sent to it (a plain http URL needs CLEARANCE_API_ALLOW_HTTP=1)")
		}
	}
	c.clearanceCAFile = env("CLEARANCE_CA_FILE")
	if err = checkClearanceCA(c.clearanceCAFile); err != nil {
		return nil, err
	}
	port, err := number(env, "PORT", 8080)
	if err != nil {
		return nil, err
	}
	mport, err := number(env, "MODEL_PORT", 8081)
	if err != nil {
		return nil, err
	}
	c.port, c.modelPort = int(port), int(mport)
	if c.preflightKeep, err = preflightKeepFromEnv(env); err != nil {
		return nil, err
	}
	if c.metricsPort, err = metricsPortFromEnv(env); err != nil {
		return nil, err
	}
	c.agentsDir = getenv(env, "AUTOPILOT_AGENTS_DIR", "/app/agents")
	// audience (AUTOPILOT_AUDIENCE) is the audience of Tower's foreign-cluster tokens and the core's, a wire contract
	// the foreign verifier of a later slice uses; the workload tokens this slice accepts are the run pods', which carry
	// runAudiences only (Python: build_auth). R-10b added `autopilot`; R-10e dropped the old `clearance` from the default.
	c.audience = getenv(env, "AUTOPILOT_AUDIENCE", "clearance")
	for _, a := range strings.Split(getenv(env, "AUTOPILOT_RUN_AUDIENCES", "autopilot"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			c.runAudiences = append(c.runAudiences, a)
		}
	}
	if len(c.runAudiences) == 0 {
		return nil, configError("AUTOPILOT_RUN_AUDIENCES names at least one audience")
	}
	ctmo, err := number(env, "CLEARANCE_CORE_TIMEOUT", core.DecisionTimeout.Seconds())
	if err != nil {
		return nil, err
	}
	if !(ctmo >= 0.05 && ctmo <= 30) {
		return nil, configError("CLEARANCE_CORE_TIMEOUT is seconds per attempt, between 0.05 and 30")
	}
	c.coreTimeout = time.Duration(ctmo * float64(time.Second))
	c.modelAudience = getenv(env, "MODEL_TOKEN_AUDIENCE", "model-proxy")
	c.resourceURL = getenv(env, "AUTOPILOT_RESOURCE_URL", fmt.Sprintf("http://localhost:%d/mcp", c.port))
	c.issuerURL = env("AUTOPILOT_ISSUER_URL")
	if c.auth, err = authConfigFromEnv(env); err != nil {
		return nil, err
	}
	if c.issuerURL == "" { // the authorization server the metadata names: the OIDC issuer, else this server (as Python)
		c.issuerURL = c.resourceURL
		if c.auth.oidcIssuer != "" {
			c.issuerURL = c.auth.oidcIssuer
		}
	}
	c.allowReads = boolEnv(env, "GATEWAY_OUTAGE_ALLOW_READS", false)
	exp := 60.0
	if v := env("AUTOPILOT_EXPIRE_SECONDS"); v != "" {
		var err error
		if exp, err = number(func(string) string { return v }, "AUTOPILOT_EXPIRE_SECONDS", 60); err != nil {
			return nil, err
		}
	}
	c.expireEvery = time.Duration(exp * float64(time.Second))
	ct, err := number(env, "GATEWAY_CALL_TIMEOUT_SECONDS", 60)
	if err != nil {
		return nil, err
	}
	c.callTimeout = time.Duration(ct * float64(time.Second))
	c.prometheusURL, c.lokiURL = env("PROMETHEUS_URL"), env("LOKI_URL")
	if c.reads, err = readBackends(env); err != nil {
		return nil, err
	}
	if c.hangar, err = hangarFromEnv(env, len(c.reads.argoNamespaces) > 0); err != nil {
		return nil, err
	}
	if c.defs, err = defsFromEnv(env, c.hangar.githubPRs); err != nil {
		return nil, err
	}
	if c.eventsEnabled {
		// The event bridge reads glidepath-api's stream with the same URL, token file and plain-http switch the glidepath.* tools use
		// (S5b parsed and checked them: an https URL unless GLIDEPATH_API_ALLOW_HTTP=1).
		if c.hangar.glidepathURL == "" {
			return nil, configError("EVENTS_ENABLED needs GLIDEPATH_API_URL (the events come from glidepath-api)")
		}
		c.glidepathURL, c.glidepathAllowHTTP, c.glidepathTokenFile = c.hangar.glidepathURL, c.hangar.glidepathAllowHTTP, c.hangar.glidepathTokenFile
	}
	c.modelRoutes = map[string]string{}
	for _, pair := range strings.Split(env("MODEL_ROUTES"), ",") {
		if pair = strings.TrimSpace(pair); pair != "" {
			alias, up, ok := strings.Cut(pair, "=")
			if !ok || strings.TrimSpace(alias) == "" || strings.TrimSpace(up) == "" {
				return nil, configError("MODEL_ROUTES entries are alias=upstream-model, not " + strconv.Quote(pair))
			}
			c.modelRoutes[strings.TrimSpace(alias)] = strings.TrimSpace(up)
		}
	}
	c.modelKeyFile = env("MODEL_KEY_FILE")
	if c.metricsPort != 0 && (c.metricsPort == c.port || (c.modelKeyFile != "" && c.metricsPort == c.modelPort)) {
		return nil, configError("METRICS_PORT must differ from PORT and MODEL_PORT")
	}
	if c.modelKeyFile != "" && len(c.modelRoutes) == 0 {
		return nil, configError("MODEL_KEY_FILE is set but MODEL_ROUTES names no model")
	}
	if c.modelKeyFile != "" && c.modelPort == c.port {
		return nil, configError("MODEL_PORT must differ from PORT")
	}
	mt, err := number(env, "MODEL_TIMEOUT_SECONDS", 300)
	if err != nil {
		return nil, err
	}
	c.modelTimeout = time.Duration(mt * float64(time.Second))
	pc, err := number(env, "GATEWAY_PG_CONNS", 16)
	if err != nil {
		return nil, err
	}
	c.pgConns = int32(pc)
	return c, nil
}

// preflightKeepFromEnv is PREFLIGHT_KEEP_PER_AGENT: how many Preflight ledger rows (scored fingerprints) are kept per agent, the latest by
// scored time. A whole number of at least 1 (default 50); keeping every row is not offered, so 0 and negative numbers are refused.
func preflightKeepFromEnv(env func(string) string) (int, error) {
	v := strings.TrimSpace(env("PREFLIGHT_KEEP_PER_AGENT"))
	if v == "" {
		return pgstate.DefaultPreflightKeep, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, configError(fmt.Sprintf("PREFLIGHT_KEEP_PER_AGENT must be a number, not %s", pyQuote(env("PREFLIGHT_KEEP_PER_AGENT"))))
	}
	if n < 1 {
		return 0, configError("PREFLIGHT_KEEP_PER_AGENT must be at least 1")
	}
	return n, nil
}

// metricsPortFromEnv is Python's: 0 turns the endpoint off, else a positive whole number up to 65535 (default 9090).
func metricsPortFromEnv(env func(string) string) (int, error) {
	v := strings.TrimSpace(env("METRICS_PORT"))
	if v == "0" {
		return 0, nil
	}
	if v == "" {
		return 9090, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, configError(fmt.Sprintf("METRICS_PORT must be a number, not %s", pyQuote(env("METRICS_PORT"))))
	}
	if n <= 0 {
		return 0, configError("METRICS_PORT must be positive")
	}
	if n > 65535 {
		return 0, configError("METRICS_PORT must be at most 65535")
	}
	return n, nil
}

func pyQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "\\'") + "'" }

func serve(_ []string) int {
	log, closeLogs := newLoggerWith("autopilot-gateway", os.Getenv, dsnSecrets(os.Getenv("GATEWAY_DSN")), getenv(os.Getenv, "CLEARANCE_CORE_TOKEN_FILE", "/var/run/secrets/tokens/clearance"), getenv(os.Getenv, "BACKSTAGE_TOKEN_FILE", backends.BackstageTokenFileDefault), os.Getenv("GLIDEPATH_TOKEN_FILE"), os.Getenv("AGENT_TOKEN_FILE"), os.Getenv("MODEL_KEY_FILE"))
	defer closeLogs()
	slog.SetDefault(log)
	cfg, err := configFromEnv(os.Getenv)
	if err != nil {
		log.Error("configuration: " + err.Error())
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	reg := tools.Default()
	st, err := pgstate.Open(ctx, cfg.dsn, cfg.pgConns)
	if err != nil {
		log.Error("gateway database: " + err.Error())
		return 1
	}
	defer st.Close(context.Background())
	// The read API's indexes are `autopilot-gateway migrate`'s (a plain CREATE INDEX here would hold this table's writes for the build). A
	// database without them is refused by default: a silently slow read path in production is what migrate exists to prevent. The cutover
	// runs migrate BEFORE the switch, so the first start finds them; GATEWAY_ALLOW_MISSING_INDEXES=1 starts anyway (and says so).
	// A check that cannot be made is not a pass: it is refused the same way (fail closed).
	allowMissing := boolEnv(os.Getenv, "GATEWAY_ALLOW_MISSING_INDEXES", false)
	states, cerr := st.CheckIndexes(ctx)
	if cerr != nil {
		if !allowMissing {
			log.Error("the read API's indexes could not be checked: " + cerr.Error() + " (GATEWAY_ALLOW_MISSING_INDEXES=1 starts without the check)")
			return 1
		}
		log.Error("starting without the index check (GATEWAY_ALLOW_MISSING_INDEXES=1): " + cerr.Error())
	} else if m := dbindex.Problems(states); m != "" {
		if !allowMissing {
			log.Error("the gateway database lacks indexes the read API needs: " + m + " (GATEWAY_ALLOW_MISSING_INDEXES=1 starts without them)")
			return 1
		}
		log.Error("starting without indexes the read API needs (GATEWAY_ALLOW_MISSING_INDEXES=1): " + m)
	}
	store, err := session.NewStore(ctx, pgstate.NewSessions(ctx, st))
	if err != nil {
		log.Error("sessions: " + err.Error())
		return 1
	}
	cl, err := client.New(coreOptions(cfg, false))
	if err != nil {
		log.Error("clearance client: " + err.Error())
		return 2
	}
	c := core.New(cl, pgstate.NewOutbox(st), cfg.allowReads)
	if err := c.UseLostStore(ctx, pgstate.NewLostMarker(st)); err != nil {
		log.Error(err.Error())
		return 1
	}

	bundled, err := definitions.LoadDir(cfg.agentsDir, reg)
	if err != nil {
		log.Error("agent definitions: " + err.Error())
		return 2
	}
	set := definitions.NewSet(bundled)
	var stored []definitions.Row
	if rows, err := st.Definitions(ctx); err != nil {
		log.Warn("the stored pinned definitions could not be read: the loader starts from nothing", "err", err.Error())
	} else {
		stored = rowsOf(rows)
	}
	pinPolicy, err := cfg.defs.policy(reg, cfg.hangar.githubOwners, cfg.runtimeImages, bundled)
	if err != nil {
		log.Error("configuration: " + err.Error())
		return 2
	}
	logNameOverrides(pinPolicy, log)
	switch {
	case cfg.defs.enabled:
		loadStored(ctx, set, st, stored, reg, pinPolicy, log)
	case len(stored) > 0:
		// Stored pins nothing keeps up to date are not run: the bundled definitions only (as the Python gateway with the loader off).
		log.Warn("the gateway database holds pinned definitions and the Agent XR loader is off (AGENT_XRS_ENABLED): they are not loaded", "rows", len(stored))
	}
	defs := set.Snapshot()
	artifacts := pgstate.NewArtifacts(st)
	// The Glidepath, repository and Argo CD sync tools decide a call's scope from the agent's definition; the gateway is built
	// after the handlers, so the lookup is made late.
	var gw *dispatch.Gateway
	if cfg.hangar.airframeNote != "" {
		log.Warn(cfg.hangar.airframeNote)
	}
	hangar, err := hangarConfig(cfg.hangar, cfg.reads.argoNamespaces, reg, func(agent string) *definitions.Definition { return gw.Def(agent) })
	if err != nil {
		log.Error("configuration: " + err.Error())
		return 2
	}
	handlers, err := backends.NewHandlers(backends.Config{PrometheusURL: cfg.prometheusURL, LokiURL: cfg.lokiURL,
		BackstageURL: cfg.reads.backstageURL, BackstageTokenFile: cfg.reads.backstageTokenFile, AppAPIServices: cfg.reads.appAPIServices,
		ArgoNamespaces: cfg.reads.argoNamespaces, Artifacts: artifacts, Hangar: hangar})
	if err != nil {
		log.Error("configuration: " + err.Error())
		return 2
	}
	authn, prefetch, err := cfg.auth.build(cfg.audience, auth.NewWorkload(cfg.runAudiences[0], cfg.runAudiences[1:]...))
	if err != nil {
		log.Error("configuration: " + err.Error())
		return 2
	}
	prefetch()
	g, err := dispatch.New(defs, store, c, authn, reg, handlers)
	if err != nil {
		log.Error(err.Error())
		return 2
	}
	gw = g
	dcl, err := client.New(coreOptions(cfg, true))
	if err != nil {
		log.Error("clearance client: " + err.Error())
		return 2
	}
	c.SetDefinitionsClient(dcl, clip64(gatewayVersion()))
	mgr := definitions.NewManager(set, st, c, g.SetDefs, log)
	mgr.Namespaces = len(cfg.defs.namespaces)
	// A candidate definition (Preflight's `document`) is read like any definition: the schema, strictly. It is not held to the pin
	// policy: it is a pull request's version of a live agent, which may be a bundled one, and it is clamped before it runs.
	g.CandidateParse = candidateParser(reg)
	g.CallTimeout = cfg.callTimeout
	g.KeepAnswer = map[string]bool{}
	for _, t := range backends.RemoteWrites {
		g.KeepAnswer[t] = true
	}
	// Runs are AgentRun XRs in the run namespace, as the gateway's own in-cluster identity (Python: KubeAgentRuns(), always);
	// a finished run's answer is kept in the gateway database; the pinned model version a run's records carry is the
	// alias's upstream model.
	g.SetRuns(&runs.Backend{Store: runs.NewKube()})
	g.Results = pgstate.NewResults(st)
	g.ModelVersions = cfg.modelRoutes
	// The people's side: the human inbox, the holds, the event history and Preflight. A person's groups come from Tower's catalog when
	// BACKSTAGE_URL is set (readapi.Backstage: cached a minute, and an answer it cannot get is no group: only a session's owner and
	// the platform admins act then); without a catalog it is the owner and the admins alone, as it was before S6.
	var directory dispatch.Directory
	if cfg.reads.backstageURL != "" {
		directory = readapi.DispatchDirectory{B: readapi.NewBackstage(cfg.reads.backstageURL, cfg.reads.backstageTokenFile)}
	}
	inbox := pgstate.NewInbox(st)
	g.SetInbox(inbox, directory, cfg.delegates)
	g.Admins = cfg.admins
	g.Holds = pgstate.NewHolds(st)
	// The holds are read before anything is served or triggered. Until they have been, every open and launch fails closed (a hold that
	// cannot be known is not "no hold"), and each retries the read.
	if err := g.ReloadHolds(ctx); err != nil {
		log.Warn("the holds could not be read at start: triggers and people's runs wait until they can be", "err", err.Error())
	}
	g.Events = pgstate.NewEvents(st)
	g.RuntimeImages = cfg.runtimeImages
	g.Fingerprint = dispatch.Fingerprint
	// The Preflight ledger is kept in the gateway's database (I-127), so a definition's result survives a restart.
	g.PreflightLedger = &dispatch.PreflightLedger{Store: pgstate.NewPreflightResults(st).WithKeep(cfg.preflightKeep), Log: log}
	if cfg.clearanceAPIURL != "" {
		if cfg.clearanceAPIAllowHTTP && strings.HasPrefix(cfg.clearanceAPIURL, "http://") {
			log.Warn("Preflight reads Clearance over plain http (CLEARANCE_API_ALLOW_HTTP): the gateway's own Clearance token crosses the network unencrypted")
		}
		if g.Effects, err = outcomeReader(cfg); err != nil {
			log.Error("clearance api client: " + err.Error())
			return 2
		}
	} else {
		log.Warn("CLEARANCE_API_URL is not set: Preflight scores are refused, because the paths a run touched cannot be read from Clearance")
	}
	g.Preflight = g.PreflightLedger.Of
	casesDir := cfg.preflightCasesDir
	if casesDir == "" {
		casesDir = filepath.Join(filepath.Dir(filepath.Clean(cfg.agentsDir)), "preflight", "cases")
	}
	if fi, err := os.Stat(casesDir); err == nil && fi.IsDir() {
		if g.PreflightCases, err = dispatch.LoadCases(casesDir); err != nil {
			log.Error("preflight cases: " + err.Error())
			return 2
		}
	}
	// Crash-only: after a failed save the in-memory sessions are ahead of the database, and only a restart, which
	// reloads them, puts the two back in step.
	g.OnPersistError = func(err error) {
		log.Error("sessions not saved: exiting so a restart reloads them", "err", err.Error())
		stop()
		os.Exit(1)
	}

	servers := []*http.Server{{Addr: fmt.Sprintf(":%d", cfg.port), ReadHeaderTimeout: 10 * time.Second,
		Handler: mcpserver.Handler(g, "/mcp", cfg.resourceURL, cfg.issuerURL)}}
	if cfg.modelKeyFile != "" {
		routes := map[string]*modelproxy.Route{}
		for alias, up := range cfg.modelRoutes {
			routes[alias] = &modelproxy.Route{Alias: alias, Backend: "anthropic", Upstream: anthropicAPI, UpstreamModel: up}
		}
		m := &modelproxy.Models{Routes: routes, G: g, Auth: &auth.Cache{Inner: auth.NewWorkload(cfg.modelAudience), TTL: time.Minute}}
		servers = append(servers, &http.Server{Addr: fmt.Sprintf(":%d", cfg.modelPort), ReadHeaderTimeout: 10 * time.Second,
			Handler: modelproxy.NewProxy(m, cfg.modelKeyFile, cfg.modelTimeout).Handler()})
	}
	log.Info("autopilot-gateway (Go) starting", "version", gatewayVersion(), "tools", reg.Len(), "agents", len(defs), "port", cfg.port,
		"model_proxy", cfg.modelKeyFile != "")

	go sweep(ctx, g, cfg.expireEvery, artifacts.Purge)
	defsWG := &sync.WaitGroup{}
	var reader definitions.XRLister
	var files definitions.FileReader
	if cfg.defs.enabled {
		kr := backends.NewKubeReader()
		if err := kr.Validate(); err != nil {
			log.Error("configuration: " + err.Error())
			return 2
		}
		reader, files = kr, githubFiles{hangar.GitHub}
	}
	runDefinitions(ctx, defsWG, cfg.defs, pinPolicy, mgr, set, reader, files, reg, stored, log)
	// The Prometheus endpoint (METRICS_PORT; 0: off) is a listener of its own: nothing on it but GET /metrics. The trigger counters are
	// counted behind triggers.Metrics whether it is on or not.
	var trigM triggers.Metrics = triggers.Nop{}
	if cfg.metricsPort != 0 {
		tm := metrics.NewTrigger()
		trigM = tm
		ms := metrics.Server(fmt.Sprintf(":%d", cfg.metricsPort), tm.Registry)
		servers = append(servers, ms)
		log.Info("metrics", "port", cfg.metricsPort)
	}
	loops, err := startTriggers(ctx, cfg, g, pgstate.NewTriggers(st), trigM, log)
	if err != nil {
		log.Error("triggers: " + err.Error())
		return 2
	}
	// A person's answer starts the agent's next run when the agent's definition says so (its `answer` trigger). Always on: the trigger is the
	// switch. The sweep runs as often as the expiry sweep.
	starter := triggers.NewAnswerStarter(ctx, g, inbox, trigM, log, cfg.expireEvery)
	g.Answers, g.OnAnswered = inbox, starter.Answered
	loops.Add(1)
	go func() { defer loops.Done(); starter.Run() }()
	errc := make(chan error, len(servers))
	for _, s := range servers {
		go func() { errc <- s.ListenAndServe() }()
	}
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("server: " + err.Error())
		}
	}
	stop() // the triggers end with the context; they are waited for below, bounded
	sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(sctx)
	}
	waitFor(loops, 20*time.Second)
	waitFor(defsWG, 20*time.Second)
	return 0
}

// sweep closes sessions past their deadline, deletes their runs, and posts what the outbox holds once the core answers
// again (dispatch.Gateway.Expire). A panic in one sweep is logged, not fatal: the next one retries.
func sweep(ctx context.Context, g *dispatch.Gateway, every time.Duration, purge func(context.Context, time.Time, int, int) (int64, error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			func() {
				defer func() {
					if r := recover(); r != nil {
						slog.Error("the expiry sweep panicked", "panic", fmt.Sprint(r))
					}
				}()
				sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				if done := g.Expire(sctx); len(done) > 0 {
					slog.Info("expired sessions and deleted their runs", "n", len(done))
				}
				// Expired artifacts of every task, 500 rows at a time and at most 20 batches a sweep (a put cleans only its own task's).
				if n, err := purge(sctx, time.Now().UTC(), 500, 20); err != nil {
					slog.Warn("the artifact purge failed", "err", err.Error())
				} else if n > 0 {
					slog.Info("deleted expired artifacts", "n", n)
				}
			}()
		}
	}
}

// startTriggers starts what the environment turns on: the interval scheduler (SCHEDULES_ENABLED), the event bridge (EVENTS_ENABLED) and
// the reconciliation sweep beside it. Each runs on goroutines of its own and ends with ctx. Their counters are m's (metrics.Trigger when
// METRICS_PORT serves them).
func startTriggers(ctx context.Context, cfg *config, g *dispatch.Gateway, ledger triggers.Ledger, m triggers.Metrics, log *slog.Logger) (*sync.WaitGroup, error) {
	wg := &sync.WaitGroup{}
	if cfg.schedulesEnabled {
		sc := triggers.NewScheduler(g, ledger, nil, m, log)
		wg.Add(1)
		go func() { defer wg.Done(); sc.Run(ctx) }()
	}
	if cfg.eventsEnabled {
		b, err := triggers.NewBridge(g, ledger, triggers.BridgeConfig{BaseURL: cfg.glidepathURL, TokenFile: cfg.glidepathTokenFile, AllowHTTP: cfg.glidepathAllowHTTP}, m, log)
		if err != nil {
			return wg, err
		}
		if plain, host := b.Plain(); plain {
			log.Warn("the event bridge talks plain http to glidepath-api (GLIDEPATH_API_ALLOW_HTTP): the gateway's bearer token crosses the network unencrypted", "host", host)
		}
		wg.Add(1)
		go func() { defer wg.Done(); b.Run(ctx) }()
		if cfg.reconcileEvery > 0 {
			rc := triggers.NewReconciler(b, cfg.reconcileEvery, cfg.reconcileWindowHours)
			wg.Add(1)
			go func() { defer wg.Done(); rc.Run(ctx) }()
		}
	}
	return wg, nil
}

// waitFor waits for the goroutines to end, for at most d.
func waitFor(wg *sync.WaitGroup, d time.Duration) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		slog.Warn("a trigger loop did not end in time")
	}
}

func levelFromEnv() slog.Level {
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case "debug":
		return slog.LevelDebug
	case "warning", "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

func clip64(s string) string {
	if len(s) > 64 {
		return s[:64]
	}
	return s
}
