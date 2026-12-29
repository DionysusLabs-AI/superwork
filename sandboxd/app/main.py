"""SuperWork code-sandboxd — isolated execution sidecar (Apache-2.0).

Runs inside a dedicated container: no external network (internal compose network),
read-only rootfs, tmpfs /tmp, persistent workspace volume /workspace, non-root.
Endpoints (X-Sandbox-Token required):
  GET  /healthz
  POST /v1/execute  {scope, code, stdin, timeout_ms, persist, files?, collect?}
  POST /v1/bash     {scope, command, timeout_ms}
  POST /v1/fs       {scope, op: read|write|edit|glob|grep, args}
"""
from __future__ import annotations

import base64
import json
import mimetypes
import os
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path
from typing import Any, Dict, List, Optional

from fastapi import Depends, FastAPI, Header, HTTPException
from pydantic import BaseModel, Field

TOKEN = os.environ.get("SANDBOX_TOKEN", "superwork-sandbox-token")
WORKSPACE = Path(os.environ.get("SANDBOX_WORKSPACE", "/workspace")).resolve()
MAX_TIMEOUT_MS = int(os.environ.get("SANDBOX_MAX_TIMEOUT_MS", "120000"))
DEFAULT_TIMEOUT_MS = int(os.environ.get("SANDBOX_DEFAULT_TIMEOUT_MS", "30000"))
MAX_OUTPUT = int(os.environ.get("SANDBOX_MAX_OUTPUT_BYTES", "262144"))
MAX_CODE = 64 * 1024
MAX_FILE = 20 * 1024 * 1024
MAX_TOTAL_ARTIFACTS = int(os.environ.get("SANDBOX_MAX_TOTAL_ARTIFACTS", str(100 * 1024 * 1024)))
MAX_ARTIFACTS = int(os.environ.get("SANDBOX_MAX_ARTIFACTS", "50"))

# Headless plotting defaults (matplotlib is optional in the image).
os.environ.setdefault("MPLBACKEND", "Agg")
os.environ.setdefault("MPLCONFIGDIR", "/tmp/mpl")

app = FastAPI(title="SuperWork code-sandboxd", version="1.0.0", docs_url=None, redoc_url=None, openapi_url=None)


def auth(x_sandbox_token: Optional[str] = Header(default=None)) -> None:
    if x_sandbox_token != TOKEN:
        raise HTTPException(status_code=401, detail="invalid sandbox token")


@app.get("/healthz")
def healthz() -> Dict[str, Any]:
    return {"status": "ok", "service": "code-sandboxd", "workspace": str(WORKSPACE), "max_timeout_ms": MAX_TIMEOUT_MS,
            "limits": {"mem_mb": 512, "pids": 64, "output_bytes": MAX_OUTPUT, "artifact_bytes": MAX_TOTAL_ARTIFACTS}}


def safe_scope(scope: str) -> str:
    scope = (scope or "").strip().strip("/")
    if not scope or len(scope) > 160 or scope.startswith(".") or "/../" in scope or scope.endswith("/..") or "//" in scope:
        raise HTTPException(status_code=400, detail="invalid scope")
    if not re.fullmatch(r"[A-Za-z0-9_\-./]{1,160}", scope):
        raise HTTPException(status_code=400, detail="invalid scope")
    return scope


def scope_dir(scope: str, persist: bool) -> Path:
    scope = safe_scope(scope)
    if not persist:
        d = Path(tempfile.mkdtemp(prefix="sw-exec-", dir="/tmp"))
        return d
    d = (WORKSPACE / scope).resolve()
    ws = WORKSPACE.resolve()
    if d != ws and ws not in d.parents:
        raise HTTPException(status_code=400, detail="scope escapes workspace")
    d.mkdir(parents=True, exist_ok=True)
    return d


def safe_rel(root: Path, rel: str) -> Path:
    rel = (rel or "").strip()
    if not rel or rel.startswith("/") or "\x00" in rel:
        raise HTTPException(status_code=400, detail="invalid path")
    root = root.resolve()
    target = (root / rel).resolve()
    if target != root and root not in target.parents:
        raise HTTPException(status_code=400, detail="path escapes workspace")
    return target


def read_limited(path: Path, limit: int) -> str:
    data = path.read_bytes()
    return data[:limit].decode("utf-8", errors="replace")


def run_proc(cmd: List[str], cwd: Path, stdin_data: bytes, timeout_s: float) -> Dict[str, Any]:
    out_f = tempfile.TemporaryFile(dir="/tmp")
    err_f = tempfile.TemporaryFile(dir="/tmp")
    env = {
        "PATH": "/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin",
        "HOME": str(cwd),
        "TMPDIR": "/tmp",
        "LANG": "C.UTF-8",
        "PYTHONDONTWRITEBYTECODE": "1",
    }
    p = subprocess.Popen(cmd, cwd=str(cwd), env=env, stdin=subprocess.PIPE, stdout=out_f, stderr=err_f, start_new_session=True)
    timed_out = False
    try:
        p.communicate(input=stdin_data, timeout=timeout_s)
    except subprocess.TimeoutExpired:
        timed_out = True
        try:
            os.killpg(p.pid, signal.SIGKILL)
        except Exception:
            p.kill()
        try:
            p.communicate(timeout=2)
        except Exception:
            pass
    out_f.seek(0)
    err_f.seek(0)
    stdout = out_f.read(MAX_OUTPUT).decode("utf-8", errors="replace")
    stderr = err_f.read(MAX_OUTPUT).decode("utf-8", errors="replace")
    out_f.close()
    err_f.close()
    code = 124 if timed_out else (p.returncode if p.returncode is not None else -1)
    return {"stdout": stdout, "stderr": stderr, "exit_code": code, "timed_out": timed_out}


def collect_artifacts(workdir: Path) -> List[Dict[str, Any]]:
    out_dir = workdir / "out"
    if not out_dir.is_dir():
        return []
    results: List[Dict[str, Any]] = []
    total = 0
    for base, _dirs, files in os.walk(out_dir):
        for fn in sorted(files):
            if len(results) >= MAX_ARTIFACTS:
                break
            fp = Path(base) / fn
            try:
                real = fp.resolve()
                if out_dir.resolve() not in real.parents:
                    continue
                size = fp.stat().st_size
                if size > MAX_FILE or total + size > MAX_TOTAL_ARTIFACTS:
                    continue
                data = fp.read_bytes()
                total += size
                rel = str(fp.relative_to(out_dir)).replace("\\", "/")
                mime = mimetypes.guess_type(rel)[0] or "application/octet-stream"
                results.append({"name": rel, "mime": mime, "size": size, "data_base64": base64.b64encode(data).decode("ascii")})
            except Exception:
                continue
    shutil.rmtree(out_dir, ignore_errors=True)
    return results


class FileIn(BaseModel):
    name: str
    data_base64: str = ""


class ExecuteReq(BaseModel):
    scope: str
    code: str
    stdin: str = ""
    timeout_ms: int = DEFAULT_TIMEOUT_MS
    persist: bool = False
    files: List[FileIn] = Field(default_factory=list)
    collect: bool = True


class BashReq(BaseModel):
    scope: str
    command: str
    timeout_ms: int = DEFAULT_TIMEOUT_MS


class FSReq(BaseModel):
    scope: str
    op: str
    args: Dict[str, Any] = Field(default_factory=dict)


def clamp_timeout(ms: int) -> float:
    if ms <= 0:
        ms = DEFAULT_TIMEOUT_MS
    ms = min(ms, MAX_TIMEOUT_MS)
    return ms / 1000.0


@app.post("/v1/execute", dependencies=[Depends(auth)])
def execute(req: ExecuteReq) -> Dict[str, Any]:
    if len(req.code.encode("utf-8")) > MAX_CODE:
        raise HTTPException(status_code=400, detail="code too large (max 64KB)")
    workdir = scope_dir(req.scope, req.persist)
    t0 = time.time()
    try:
        for f in req.files[:20]:
            if len(f.data_base64) > int(MAX_FILE * 1.4):
                raise HTTPException(status_code=400, detail="input file too large")
            target = safe_rel(workdir, f.name)
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(base64.b64decode(f.data_base64))
        script = Path(tempfile.mktemp(prefix="sw-code-", suffix=".py", dir="/tmp"))
        script.write_text(req.code, encoding="utf-8")
        try:
            res = run_proc([sys.executable, "-I", str(script)], workdir, req.stdin.encode("utf-8"), clamp_timeout(req.timeout_ms))
        finally:
            try:
                script.unlink()
            except Exception:
                pass
        artifacts = collect_artifacts(workdir) if req.collect else []
        res.update({"duration_ms": int((time.time() - t0) * 1000), "artifacts": artifacts})
        return res
    finally:
        if not req.persist:
            shutil.rmtree(workdir, ignore_errors=True)


@app.post("/v1/bash", dependencies=[Depends(auth)])
def bash(req: BashReq) -> Dict[str, Any]:
    if not req.command.strip():
        raise HTTPException(status_code=400, detail="empty command")
    if len(req.command.encode("utf-8")) > MAX_CODE:
        raise HTTPException(status_code=400, detail="command too large")
    workdir = scope_dir(req.scope, True)
    t0 = time.time()
    res = run_proc(["/bin/sh", "-c", req.command], workdir, b"", clamp_timeout(req.timeout_ms))
    res.update({"duration_ms": int((time.time() - t0) * 1000)})
    return res


@app.post("/v1/fs", dependencies=[Depends(auth)])
def fs(req: FSReq) -> Dict[str, Any]:
    workdir = scope_dir(req.scope, True)
    op = req.op
    a = req.args or {}
    if op == "read":
        p = safe_rel(workdir, str(a.get("path") or a.get("file_path") or ""))
        if not p.is_file():
            raise HTTPException(status_code=404, detail="file not found")
        data = p.read_bytes()
        return {"data": {"content": data[:MAX_OUTPUT].decode("utf-8", errors="replace"), "bytes": len(data), "truncated": len(data) > MAX_OUTPUT}}
    if op == "write":
        rel = str(a.get("path") or a.get("file_path") or "")
        p = safe_rel(workdir, rel)
        content = str(a.get("content")) if a.get("content") is not None else str(a.get("text") or "")
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(content, encoding="utf-8")
        return {"data": {"path": rel, "bytes": len(content.encode("utf-8")), "written": True}}
    if op == "edit":
        rel = str(a.get("path") or a.get("file_path") or "")
        p = safe_rel(workdir, rel)
        old = str(a.get("old_string") or a.get("old") or "")
        new = str(a.get("new_string") or a.get("new") or "")
        if not old or not p.is_file():
            raise HTTPException(status_code=400, detail="old_string not found")
        text = p.read_text(encoding="utf-8")
        if old not in text:
            raise HTTPException(status_code=400, detail="old_string not found")
        if a.get("replace_all"):
            count = text.count(old)
            text = text.replace(old, new)
        else:
            count = 1
            text = text.replace(old, new, 1)
        p.write_text(text, encoding="utf-8")
        return {"data": {"path": rel, "replacements": count}}
    if op == "glob":
        pattern = str(a.get("pattern") or "**/*").lstrip("./")
        rx = re.escape(pattern)
        rx = rx.replace(r"\*\*/", r"(?:.*/)?").replace(r"\*\*", r".*").replace(r"\*", r"[^/]*").replace(r"\?", r"[^/]")
        matcher = re.compile("^" + rx + "$")
        matches: List[str] = []
        for base, _dirs, files in os.walk(workdir):
            for fn in files:
                rel = str((Path(base) / fn).relative_to(workdir)).replace("\\", "/")
                if matcher.match(rel) or matcher.match(fn):
                    matches.append(rel)
                    if len(matches) >= 200:
                        break
            if len(matches) >= 200:
                break
        matches.sort()
        return {"data": {"matches": matches, "count": len(matches)}}
    if op == "grep":
        pattern = str(a.get("pattern") or a.get("query") or "")
        if not pattern:
            raise HTTPException(status_code=400, detail="pattern required")
        try:
            rx = re.compile(pattern)
        except re.error as exc:
            raise HTTPException(status_code=400, detail=f"invalid regex: {exc}")
        base = workdir
        if str(a.get("path") or "").strip():
            base = safe_rel(workdir, str(a.get("path")))
        hits: List[Dict[str, Any]] = []
        for root, _dirs, files in os.walk(base):
            for fn in files:
                fp = Path(root) / fn
                try:
                    if fp.stat().st_size > 1024 * 1024:
                        continue
                    data = fp.read_bytes()
                    if b"\x00" in data:
                        continue
                    rel = str(fp.relative_to(workdir)).replace("\\", "/")
                    for i, line in enumerate(data.decode("utf-8", errors="replace").split("\n")):
                        if rx.search(line):
                            hits.append({"file": rel, "line": i + 1, "text": line[:300]})
                            if len(hits) >= 100:
                                return {"data": {"matches": hits, "count": len(hits)}}
                except Exception:
                    continue
        return {"data": {"matches": hits, "count": len(hits)}}
    raise HTTPException(status_code=400, detail="unknown op")
