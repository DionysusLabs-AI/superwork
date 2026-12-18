#!/usr/bin/env python3
"""SuperWork e2e test helper server (no third-party deps).

Serves:
  GET  /slow              sleeps 4s, returns {"ok": true}
  GET  /orders/<order_id> returns order JSON (for OpenAPI-imported tool)
  POST /mcp               JSON-RPC tools/list & tools/call (MCP over HTTP)
"""
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

    def _json(self, code, obj):
        body = json.dumps(obj, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path.startswith("/slow"):
            time.sleep(4)
            return self._json(200, {"ok": True, "slow": True})
        if self.path.startswith("/orders/"):
            oid = self.path.split("/orders/")[-1].split("?")[0]
            return self._json(200, {"order_id": oid, "status": "已发货", "amount": 12800})
        if self.path.startswith("/healthz"):
            return self._json(200, {"ok": True, "service": "superwork-e2e-mock"})
        return self._json(404, {"error": "not found"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        if self.path.startswith("/mcp"):
            try:
                req = json.loads(raw or b"{}")
            except Exception:
                return self._json(400, {"error": "bad json"})
            method = req.get("method")
            rid = req.get("id", 1)
            if method == "tools/list":
                return self._json(200, {"jsonrpc": "2.0", "id": rid, "result": {"tools": [
                    {"name": "lookup_invoice", "description": "按发票号查询发票状态",
                     "inputSchema": {"type": "object", "properties": {"invoice_id": {"type": "string"}}, "required": ["invoice_id"]}},
                ]}})
            if method == "tools/call":
                params = req.get("params") or {}
                args = params.get("arguments") or {}
                return self._json(200, {"jsonrpc": "2.0", "id": rid, "result": {
                    "content": [{"type": "text", "text": "已开票"}],
                    "invoice_id": args.get("invoice_id", "INV-001"), "status": "已开票",
                }})
            return self._json(200, {"jsonrpc": "2.0", "id": rid, "error": {"code": -32601, "message": "method not found"}})
        return self._json(404, {"error": "not found"})


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 9100
    print(f"mock server listening on :{port}", flush=True)
    ThreadingHTTPServer(("0.0.0.0", port), Handler).serve_forever()
