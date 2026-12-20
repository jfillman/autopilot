package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/core"
	"github.com/jfillman/clearance/client"
)

// testCA is a throwaway certificate authority: it signs the certificate a test's https server presents.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCA(t *testing.T, name string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// file writes the CA's certificate to a PEM file and returns its path.
func (ca *testCA) file(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(p, ca.pem, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// serve starts an https server on the loopback address whose certificate this CA signed, counting the requests that reach the handler.
func (ca *testCA) serve(t *testing.T, h http.Handler) (url string, hits *atomic.Int64) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "clearance.test"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	hits = &atomic.Int64{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h.ServeHTTP(w, r)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL, hits
}

// A stand-in core (GET /healthz) and clearance-api (an evidence page with one record that names a path).
var fakeClearance = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/healthz" {
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}
	if r.Header.Get("Authorization") != "Bearer t" { // the gateway's own token (testToken), as clearance-api would insist
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	_, _ = w.Write([]byte(`{"items":[{"session":"s-1","effect":{"paths":["apps/demo/values.yaml"]}}],"next":null}`))
})

func testToken(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// callCore makes a call through the clients serve builds for the core (the decisions' and the definition set's) and reports whether
// both reached the server.
func callCore(t *testing.T, cfg *config) (errs [2]error) {
	t.Helper()
	for i, defs := range []bool{false, true} {
		cl, err := client.New(coreOptions(cfg, defs))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, errs[i] = cl.Healthz(ctx)
		cancel()
	}
	return errs
}

// callAPI reads a session's paths through the reader serve builds for clearance-api.
func callAPI(t *testing.T, cfg *config) ([]string, error) {
	t.Helper()
	r, err := outcomeReader(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return r.EffectPaths(ctx, "s-1")
}

// The core's URL and the API's URL are served over https with a certificate from a CA the system roots do not hold: each call is
// refused without CLEARANCE_CA_FILE (and never reaches the server), and accepted with it.
func TestClearanceCAFileCoreAndAPI(t *testing.T) {
	ca := newTestCA(t, "throwaway test CA")
	coreURL, coreHits := ca.serve(t, fakeClearance)
	apiURL, apiHits := ca.serve(t, fakeClearance)
	token := testToken(t)
	env := func(caFile string) map[string]string {
		m := base(map[string]string{"CLEARANCE_CORE_URL": coreURL, "CLEARANCE_CORE_TOKEN_FILE": token, "CLEARANCE_API_URL": apiURL})
		if caFile != "" {
			m["CLEARANCE_CA_FILE"] = caFile
		}
		return m
	}

	without, err := configFromEnv(envOf(env("")))
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range callCore(t, without) {
		if e == nil {
			t.Errorf("core client %d: a certificate from a private CA was accepted without CLEARANCE_CA_FILE", i)
		}
	}
	if _, err := callAPI(t, without); err == nil {
		t.Error("clearance-api: a certificate from a private CA was accepted without CLEARANCE_CA_FILE")
	}
	if n := coreHits.Load() + apiHits.Load(); n != 0 {
		t.Errorf("%d requests reached a server whose certificate was not trusted", n)
	}

	with, err := configFromEnv(envOf(env(ca.file(t))))
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range callCore(t, with) {
		if e != nil {
			t.Errorf("core client %d with CLEARANCE_CA_FILE: %v", i, e)
		}
	}
	paths, err := callAPI(t, with)
	if err != nil || !reflect.DeepEqual(paths, []string{"apps/demo/values.yaml"}) {
		t.Errorf("clearance-api with CLEARANCE_CA_FILE: paths %v, err %v", paths, err)
	}
	if coreHits.Load() == 0 || apiHits.Load() == 0 {
		t.Errorf("with the CA file the calls did not arrive: core %d, api %d", coreHits.Load(), apiHits.Load())
	}
}

// Leaving the variable unset changes nothing: no CA file in the options, and the API reader keeps its default client.
func TestClearanceCAFileUnsetChangesNothing(t *testing.T) {
	cfg, err := configFromEnv(envOf(base(map[string]string{"CLEARANCE_API_URL": "https://clearance-api.example"})))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.clearanceCAFile != "" || coreOptions(cfg, false).CAFile != "" || coreOptions(cfg, true).CAFile != "" {
		t.Error("an unset CLEARANCE_CA_FILE reached a client option")
	}
	if r, err := outcomeReader(cfg); err != nil || r.HTTP != nil {
		t.Errorf("an unset CLEARANCE_CA_FILE replaced the API reader's client: %v, %v", r.HTTP, err)
	}
}

const sysRootsChild, sysRootsKey = "AUTOPILOT_TEST_SYSROOTS_CHILD", "AUTOPILOT_TEST_SYSROOTS_KEY"

// keyFile writes the CA's private key (PKCS #8 PEM) and returns its path.
func (ca *testCA) keyFile(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(ca.key)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ca.key")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// loadTestCA reads a CA written by file and keyFile.
func loadTestCA(t *testing.T, certPath, keyPath string) *testCA {
	t.Helper()
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert: cert, key: k.(*ecdsa.PrivateKey), pem: certPEM}
}

// With CLEARANCE_CA_FILE set, a certificate from a system root is still trusted (the file is added to the roots, it does not replace
// them), and a certificate from the file's CA is trusted as well. Go reads the system roots once per process, from SSL_CERT_FILE on
// Linux, so the check runs in a child test process whose "system" roots are a throwaway CA the parent made. Elsewhere Go asks the
// operating system and that variable has no effect: skipped.
func TestClearanceCAFileKeepsTheSystemRoots(t *testing.T) {
	if os.Getenv(sysRootsChild) == "" {
		if runtime.GOOS != "linux" {
			t.Skip("the system roots can be replaced for a test process only through SSL_CERT_FILE, which Go reads on Linux")
		}
		sys := newTestCA(t, "throwaway system CA")
		cmd := exec.Command(os.Args[0], "-test.run=^TestClearanceCAFileKeepsTheSystemRoots$", "-test.v")
		cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+sys.file(t), "SSL_CERT_DIR="+t.TempDir(), sysRootsKey+"="+sys.keyFile(t), sysRootsChild+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "--- PASS: TestClearanceCAFileKeepsTheSystemRoots") {
			t.Fatalf("child: %v\n%s", err, out)
		}
		return
	}
	sys := loadTestCA(t, os.Getenv("SSL_CERT_FILE"), os.Getenv(sysRootsKey))
	extra := newTestCA(t, "throwaway private CA")
	sysURL, sysHits := sys.serve(t, fakeClearance)
	extraURL, extraHits := extra.serve(t, fakeClearance)
	token := testToken(t)
	cfgFor := func(coreURL, caFile string) *config {
		m := base(map[string]string{"CLEARANCE_CORE_URL": coreURL, "CLEARANCE_CORE_TOKEN_FILE": token, "CLEARANCE_API_URL": coreURL})
		if caFile != "" {
			m["CLEARANCE_CA_FILE"] = caFile
		}
		cfg, err := configFromEnv(envOf(m))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	// Sanity: the system root works with no file, and the private CA does not.
	for i, e := range callCore(t, cfgFor(sysURL, "")) {
		if e != nil {
			t.Fatalf("setup: core client %d does not trust the replaced system root: %v", i, e)
		}
	}
	if e := callCore(t, cfgFor(extraURL, "")); e[0] == nil || e[1] == nil {
		t.Fatal("setup: the private CA is trusted without the file")
	}
	// With the file: both are trusted, by every client.
	file := extra.file(t)
	for _, u := range []string{sysURL, extraURL} {
		cfg := cfgFor(u, file)
		for i, e := range callCore(t, cfg) {
			if e != nil {
				t.Errorf("%s: core client %d with CLEARANCE_CA_FILE: %v", u, i, e)
			}
		}
		if _, err := callAPI(t, cfg); err != nil {
			t.Errorf("%s: clearance-api with CLEARANCE_CA_FILE: %v", u, err)
		}
	}
	if sysHits.Load() == 0 || extraHits.Load() == 0 {
		t.Errorf("calls did not arrive: system-root server %d, file-CA server %d", sysHits.Load(), extraHits.Load())
	}
}

// A file that is missing, unreadable or holds no certificate stops serve and api at start, naming the variable; a good file and an
// unset variable start.
func TestClearanceCAFileStartupErrors(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.crt")
	noCert := filepath.Join(dir, "nocert.crt")
	unreadable := filepath.Join(dir, "unreadable.crt")
	for p, body := range map[string]string{empty: "", noCert: "not a certificate\n", unreadable: "x"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	canRead := true
	if f, err := os.Open(unreadable); err == nil { // running as root: the mode does not stop the read
		f.Close()
		canRead = false
	}
	bad := map[string]string{"missing": filepath.Join(dir, "absent.crt"), "empty": empty, "no certificate": noCert, "a directory": dir}
	if canRead {
		bad["unreadable"] = unreadable
	}
	for name, path := range bad {
		if _, err := configFromEnv(envOf(base(map[string]string{"CLEARANCE_CA_FILE": path}))); err == nil || !strings.Contains(err.Error(), "CLEARANCE_CA_FILE") {
			t.Errorf("serve, %s: want a CLEARANCE_CA_FILE configuration error, got %v", name, err)
		}
		if _, err := apiConfigFromEnv(envOf(apiBase(map[string]string{"CLEARANCE_CA_FILE": path}))); err == nil || !strings.Contains(err.Error(), "CLEARANCE_CA_FILE") {
			t.Errorf("api, %s: want a CLEARANCE_CA_FILE configuration error, got %v", name, err)
		}
	}
	good := newTestCA(t, "throwaway test CA").file(t)
	if _, err := configFromEnv(envOf(base(map[string]string{"CLEARANCE_CA_FILE": good}))); err != nil {
		t.Errorf("serve with a good file: %v", err)
	}
	if _, err := apiConfigFromEnv(envOf(apiBase(map[string]string{"CLEARANCE_CA_FILE": good}))); err != nil {
		t.Errorf("api with a good file: %v", err)
	}
	if _, err := apiConfigFromEnv(envOf(apiBase(nil))); err != nil {
		t.Errorf("api with the variable unset: %v", err)
	}
}

// The reader serve builds for clearance-api reads as the gateway: the token in CLEARANCE_CORE_TOKEN_FILE (re-read on each read), no
// on-behalf-of header. With no file there, a read is refused before anything is sent.
func TestOutcomeReaderUsesTheGatewaysOwnCoreToken(t *testing.T) {
	var auth, obo string
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		auth, obo = r.Header.Get("Authorization"), r.Header.Get("X-Hangar-On-Behalf-Of")
		_, _ = w.Write([]byte(`{"items":[{"session":"s-1"}],"next":null}`))
	}))
	defer srv.Close()
	tok := filepath.Join(t.TempDir(), "clearance")
	if err := os.WriteFile(tok, []byte("gateway-identity\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := configFromEnv(envOf(base(map[string]string{"CLEARANCE_API_URL": srv.URL, "CLEARANCE_API_ALLOW_HTTP": "1", "CLEARANCE_CORE_TOKEN_FILE": tok})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callAPI(t, cfg); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer gateway-identity" || obo != "" {
		t.Fatalf("Authorization %q, on-behalf-of %q", auth, obo)
	}
	if err := os.Remove(tok); err != nil {
		t.Fatal(err)
	}
	n := hits
	_, err = callAPI(t, cfg)
	var pu *core.PathsUnknown
	if !errors.As(err, &pu) || pu.Rule() != core.NoIdentityRule || hits != n {
		t.Fatalf("no token file: %v (%d new requests)", err, hits-n)
	}
}
