"""CLEARANCE_CA_FILE (the Python gateway's `serve`): PEM certificates of a private CA, added to the system roots, that the client of
CLEARANCE_CORE_URL trusts. The Python gateway calls no other Clearance URL (the read API only names CLEARANCE_API_URL)."""
import http.server
import shutil
import ssl
import subprocess
import threading

import pytest
from coreenv import core_env

from autopilot import serve
from autopilot.engine.core import client_from_env, ssl_context_with

EPH = {"AUTOPILOT_EPHEMERAL": "1", **core_env()}
needs_openssl = pytest.mark.skipif(shutil.which("openssl") is None, reason="needs the openssl command to make a throwaway CA")


def _openssl(*args, cwd):
    subprocess.run(["openssl", *args], cwd=cwd, check=True, capture_output=True)


@pytest.fixture
def throwaway_ca(tmp_path):
    """A throwaway CA and a certificate it signed for 127.0.0.1: (ca.crt, server.crt, server.key)."""
    _openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-keyout", "ca.key", "-out", "ca.crt",
             "-subj", "/CN=throwaway test CA", "-days", "1",
             "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign", "-addext", "subjectKeyIdentifier=hash", cwd=tmp_path)
    _openssl("req", "-newkey", "rsa:2048", "-nodes", "-keyout", "server.key", "-out", "server.csr",
             "-subj", "/CN=clearance.test", cwd=tmp_path)
    (tmp_path / "ext.cnf").write_text("subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\nauthorityKeyIdentifier=keyid\n")
    _openssl("x509", "-req", "-in", "server.csr", "-CA", "ca.crt", "-CAkey", "ca.key", "-CAcreateserial", "-out", "server.crt",
             "-days", "1", "-sha256", "-extfile", "ext.cnf", cwd=tmp_path)
    return tmp_path / "ca.crt", tmp_path / "server.crt", tmp_path / "server.key"


@pytest.fixture
def https_core(throwaway_ca):
    _, crt, key = throwaway_ca
    hits = []

    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            hits.append(self.path)
            body = b'{"ok":true}'
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *a):
            pass

    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(str(crt), str(key))
    srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    yield f"https://127.0.0.1:{srv.server_address[1]}", hits
    srv.shutdown()
    srv.server_close()


@needs_openssl
def test_the_core_client_refuses_a_private_ca_without_the_file_and_accepts_it_with(throwaway_ca, https_core):
    url, hits = https_core
    with pytest.raises(Exception):
        client_from_env(url, None).healthz()
    assert hits == []
    assert client_from_env(url, None, ca_file=str(throwaway_ca[0])).healthz().ok is True
    assert hits == ["/healthz"]


@needs_openssl
def test_the_file_is_added_to_the_system_roots_not_a_replacement(throwaway_ca):
    system = ssl.create_default_context().cert_store_stats()["x509_ca"]
    assert ssl_context_with(str(throwaway_ca[0])).cert_store_stats()["x509_ca"] == system + 1


def test_the_variable_unset_changes_nothing():
    assert serve.config_from_env(EPH).core_ca_file == ""


@pytest.mark.parametrize("content", [None, "", "not a certificate\n"], ids=["missing", "empty", "no certificate"])
def test_a_missing_or_empty_file_is_a_configuration_error(tmp_path, content):
    p = tmp_path / "ca.crt"
    if content is not None:
        p.write_text(content)
    with pytest.raises(serve.ConfigError, match="CLEARANCE_CA_FILE"):
        serve.config_from_env({**EPH, "CLEARANCE_CA_FILE": str(p)})


@needs_openssl
def test_a_good_file_is_read(throwaway_ca):
    assert serve.config_from_env({**EPH, "CLEARANCE_CA_FILE": str(throwaway_ca[0])}).core_ca_file == str(throwaway_ca[0])
