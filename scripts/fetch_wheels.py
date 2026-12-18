#!/usr/bin/env python3
"""下载 docengine 离线 wheels（Linux x86_64 / CPython 3.12），仅标准库。

数据源：清华 PyPI 镜像 simple 索引（快速）+ wheel 内置 METADATA 解析依赖。
用法: python scripts/fetch_wheels.py docengine/requirements.txt docengine/wheels
"""
import os
import re
import sys
import urllib.parse
import urllib.request
import zipfile

MIRROR = os.environ.get("PYPI_MIRROR", "https://pypi.tuna.tsinghua.edu.cn/simple")
ALLOWED_PLATS = ("manylinux2014_x86_64", "manylinux_2_17_x86_64", "manylinux_2_28_x86_64", "manylinux1_x86_64", "linux_x86_64", "any")
REQ_RE = re.compile(r"^\s*([A-Za-z0-9_.\-]+)(\[([^\]]+)\])?\s*(.*)$")
HREF_RE = re.compile(r'href="([^"#]+)')


def norm(name):
    return re.sub(r"[-_.]+", "-", name).lower()


def parse_version(v):
    out = []
    for p in re.split(r"[.\-+]", v):
        m = re.match(r"^(\d+)", p)
        out.append(int(m.group(1)) if m else 0)
    return tuple(out)


def sat(ver, spec):
    if not spec:
        return True
    vt = parse_version(ver)
    for clause in spec.split(","):
        clause = clause.strip()
        if not clause:
            continue
        m = re.match(r"^(>=|<=|==|!=|~=|>|<)(.+)$", clause)
        if not m:
            continue
        op, target = m.group(1), m.group(2).strip()
        if target.endswith(".*"):
            prefix = parse_version(target[:-2])
            ok = vt[:len(prefix)] == prefix
            if (op == "==" and not ok) or (op == "!=" and ok):
                return False
            continue
        tt = parse_version(target)
        n = max(len(vt), len(tt))
        a = vt + (0,) * (n - len(vt))
        b = tt + (0,) * (n - len(tt))
        if op == ">=" and not a >= b: return False
        if op == "<=" and not a <= b: return False
        if op == "==" and not a == b: return False
        if op == "!=" and not a != b: return False
        if op == ">" and not a > b: return False
        if op == "<" and not a < b: return False
        if op == "~=":
            prefix = tt[:-1]
            if not (a >= b and a[:len(prefix)] == prefix):
                return False
    return True


def http_get(url, timeout=120):
    req = urllib.request.Request(url, headers={"User-Agent": "superwork-wheel-fetcher/1.0"})
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return r.read()


def wheel_ok(fn):
    if not fn.endswith(".whl"):
        return False
    stem = fn[:-4]
    parts = stem.split("-")
    if len(parts) < 5:
        return False
    py_tag, abi_tag, plat_tag = parts[-3], parts[-2], parts[-1]
    if "win" in fn or "macosx" in fn or "arm64" in fn or "aarch64" in fn or "musllinux" in fn or "i686" in fn:
        return False
    if not any(t in py_tag.split(".") for t in ("py3", "cp312", "py2.py3")):
        return False
    if abi_tag not in ("none", "abi3", "cp312"):
        return False
    if not any(plat_tag == p or plat_tag.startswith(p + "_") or plat_tag.startswith(p + ".") for p in ALLOWED_PLATS):
        return False
    return True


def list_wheels(name):
    """Return [(version, filename, url)] from the simple index."""
    url = f"{MIRROR}/{urllib.parse.quote(name)}/"
    html = http_get(url).decode("utf-8", errors="ignore")
    out = []
    for href in HREF_RE.findall(html):
        fn = urllib.parse.unquote(href.split("/")[-1].split("#")[0])
        if not wheel_ok(fn):
            continue
        parts = fn[:-4].split("-")
        version = parts[1]
        full = urllib.parse.urljoin(url, href)
        out.append((version, fn, full))
    return out


def download(name, spec, out_dir):
    wheels = list_wheels(name)
    cands = [(v, fn, u) for (v, fn, u) in wheels if not re.search(r"(a|b|rc|dev)\d*$", v) and sat(v, spec)]
    if not cands:
        print(f"[warn] no matching wheel: {name}{spec or ''} (available {len(wheels)})", flush=True)
        return None
    cands.sort(key=lambda x: (parse_version(x[0]), 0 if "cp312" in x[1] else 1))
    ver, fn, url = cands[-1]
    dest = os.path.join(out_dir, fn)
    if not os.path.exists(dest) or os.path.getsize(dest) == 0:
        tmp = dest + ".part"
        with open(tmp, "wb") as f:
            f.write(http_get(url))
        os.replace(tmp, dest)
        print(f"[get] {name}{spec or ''} -> {fn} ({os.path.getsize(dest)//1024}KB)", flush=True)
    return dest


def read_requires(path):
    reqs = []
    with zipfile.ZipFile(path) as z:
        meta = [n for n in z.namelist() if n.endswith(".dist-info/METADATA")]
        if not meta:
            return reqs
        text = z.read(meta[0]).decode("utf-8", errors="ignore")
    for line in text.splitlines():
        if line.lower().startswith("requires-dist:"):
            reqs.append(line.split(":", 1)[1].strip())
    return reqs


def eval_marker(marker, parent_extras):
    if not marker:
        return True
    if "extra ==" in marker or "extra==" in marker:
        if not any((f'"{ex}"' in marker or f"'{ex}'" in marker) for ex in parent_extras):
            return False
    if 'sys_platform == "win32"' in marker or "sys_platform == 'win32'" in marker:
        return False
    if 'sys_platform == "darwin"' in marker or "sys_platform == 'darwin'" in marker:
        return False
    for m in re.finditer(r'python_version\s*(>=|<=|==|>|<)\s*["\'](\d+\.\d+)["\']', marker):
        op, ver = m.group(1), tuple(int(x) for x in m.group(2).split("."))
        cur = (3, 12)
        ok = {"<": cur < ver, "<=": cur <= ver, ">": cur > ver, ">=": cur >= ver, "==": cur == ver}[op]
        if not ok:
            return False
    return True


def main():
    req_file, out_dir = sys.argv[1], sys.argv[2]
    os.makedirs(out_dir, exist_ok=True)
    top = []
    for line in open(req_file, encoding="utf-8"):
        line = line.split("#")[0].strip()
        if not line:
            continue
        m = REQ_RE.match(line)
        if not m:
            continue
        name, extras, spec = m.group(1), (m.group(3) or "").split(",") if m.group(3) else [], m.group(4).strip()
        top.append((name, spec, [e.strip() for e in extras if e.strip()]))
    top_names = {norm(n) for n, _, _ in top}
    seen = {}

    def resolve(name, spec, extras, depth=0):
        key = norm(name)
        if key in seen:
            return
        seen[key] = True
        path = download(name, spec, out_dir)
        if not path:
            return
        for rd in read_requires(path):
            dep, marker = (rd.split(";", 1) + [""])[:2]
            m = REQ_RE.match(dep.strip())
            if not m:
                continue
            dname, dextras, dspec = m.group(1), (m.group(3) or "").split(",") if m.group(3) else [], m.group(4).strip()
            if norm(dname) in top_names:
                continue  # top-level requirement handles this dependency with its explicit pin
            if not eval_marker(marker.strip(), extras):
                continue
            resolve(dname, dspec, [e.strip() for e in dextras if e.strip()], depth + 1)

    for name, spec, extras in top:
        resolve(name, spec, extras)
    wheels = [f for f in os.listdir(out_dir) if f.endswith(".whl")]
    print(f"done. wheels: {len(wheels)}")
    for f in sorted(wheels):
        print("  ", f)


if __name__ == "__main__":
    main()
