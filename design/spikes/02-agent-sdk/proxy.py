#!/usr/bin/env python3
"""Spike 2 stand-in for orchyd's model proxy (throwaway).

Listens on the VM network's host address, replaces whatever credential the
client sends with the real key read from the macOS Keychain, forwards to
api.anthropic.com, streams the response back, and logs the shape of each
request (method, path, header names, beta flags, body keys, model, stream)
and its token usage, never the key or message contents.
"""
import http.client
import http.server
import json
import subprocess
import sys
import time

BIND, PORT = sys.argv[1], int(sys.argv[2])
LOG = sys.argv[3]
KEY = subprocess.run(
    ["security", "find-generic-password", "-s", "orchy-anthropic", "-a", "orchy", "-w"],
    capture_output=True, text=True, check=True,
).stdout.strip()
DROP = {"host", "x-api-key", "authorization", "content-length", "connection", "accept-encoding"}


def log(entry):
    with open(LOG, "a") as f:
        f.write(json.dumps(entry) + "\n")


class Proxy(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self):
        self.forward(b"")

    def do_POST(self):
        self.forward(self.rfile.read(int(self.headers.get("content-length", 0))))

    def forward(self, body):
        started = time.time()
        headers = {k: v for k, v in self.headers.items() if k.lower() not in DROP}
        headers["x-api-key"] = KEY
        entry = {
            "method": self.command,
            "path": self.path,
            "client_credential_header": [k for k in self.headers if k.lower() in ("x-api-key", "authorization")],
            "header_names": sorted(k for k in self.headers if k.lower() not in DROP),
            "anthropic_beta": self.headers.get("anthropic-beta"),
            "anthropic_version": self.headers.get("anthropic-version"),
        }
        try:
            req = json.loads(body) if body else {}
            entry.update({
                "body_keys": sorted(req),
                "model": req.get("model"),
                "stream": req.get("stream"),
                "tool_names": [t.get("name") for t in req.get("tools", [])][:40],
                "message_count": len(req.get("messages", [])),
            })
        except ValueError:
            entry["body"] = "not json"
        upstream = http.client.HTTPSConnection("api.anthropic.com", timeout=600)
        upstream.request(self.command, self.path, body=body or None, headers=headers)
        resp = upstream.getresponse()
        self.send_response(resp.status)
        for k, v in resp.getheaders():
            if k.lower() not in ("transfer-encoding", "connection", "content-length"):
                self.send_header(k, v)
        self.send_header("Transfer-Encoding", "chunked")
        self.end_headers()
        usage_tail = b""
        while True:
            chunk = resp.read1(65536)
            if not chunk:
                break
            usage_tail = (usage_tail + chunk)[-4096:]
            self.wfile.write(b"%x\r\n%s\r\n" % (len(chunk), chunk))
            self.wfile.flush()
        self.wfile.write(b"0\r\n\r\n")
        entry["status"] = resp.status
        entry["seconds"] = round(time.time() - started, 2)
        entry["saw_usage"] = b'"usage"' in usage_tail
        log(entry)

    def log_message(self, *args):
        pass


http.server.ThreadingHTTPServer((BIND, PORT), Proxy).serve_forever()
