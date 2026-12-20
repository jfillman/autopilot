package main

import (
	"net/http"

	"github.com/jfillman/autopilot/gateway/internal/core"
	"github.com/jfillman/clearance/client"
)

// CLEARANCE_CA_FILE (serve, api; optional): a PEM file of CA certificates, added to the system roots, that every client of the
// gateway's calls to CLEARANCE_CORE_URL and CLEARANCE_API_URL trusts (a Clearance served over https with a certificate from a
// private CA). Unset, nothing changes: the system roots only. The check is made where the settings are read, so a file that is
// missing, unreadable or without a certificate stops the process at start instead of failing the first call.

// checkClearanceCA is the start-up check of CLEARANCE_CA_FILE; "" passes. It uses the Clearance client's own reading of the file,
// so the check and the clients agree on what a usable file is.
func checkClearanceCA(path string) error {
	if path == "" {
		return nil
	}
	if _, err := client.NewHTTPClient(path, 0); err != nil {
		return configError("CLEARANCE_CA_FILE: " + err.Error())
	}
	return nil
}

// coreOptions are the options of the decisions' client (timeout 0: the default) or, when definitions is set, of the definition
// set's publish, both trusting the CA file.
func coreOptions(cfg *config, definitions bool) client.Options {
	var o client.Options
	if definitions {
		o = core.DefinitionsClientOptions(cfg.coreURL, client.FileToken(cfg.coreTokenFile))
	} else {
		o = core.ClientOptions(cfg.coreURL, client.FileToken(cfg.coreTokenFile), cfg.coreTimeout)
	}
	o.CAFile = cfg.clearanceCAFile
	return o
}

// outcomeReader reads a run's outcome records from clearance-api, trusting the CA file, as the gateway itself: with the token it
// sends the core (CLEARANCE_CORE_TOKEN_FILE, re-read on every request), never a caller's. An unset file is no identity: a score
// is then refused (CORE-NO-IDENTITY) and nothing is sent.
func outcomeReader(cfg *config) (*core.OutcomeReader, error) {
	r := &core.OutcomeReader{BaseURL: cfg.clearanceAPIURL}
	if cfg.coreTokenFile != "" {
		r.Token = client.FileToken(cfg.coreTokenFile)
	}
	if cfg.clearanceCAFile != "" {
		hc, err := client.NewHTTPClient(cfg.clearanceCAFile, core.OutcomeTimeout)
		if err != nil {
			return nil, err
		}
		r.HTTP = hc
	}
	return r, nil
}

var _ = http.StatusOK
