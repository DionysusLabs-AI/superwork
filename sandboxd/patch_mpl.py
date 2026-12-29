"""Patch matplotlib default matplotlibrc for CJK fonts (run at image build time)."""
import pathlib
import re

import matplotlib

p = pathlib.Path(matplotlib.__file__).parent / "mpl-data" / "matplotlibrc"
lines = p.read_text().splitlines()


def setkey(key, val):
    pat = re.compile(r"^\s*#?\s*" + re.escape(key) + r"\s*:")
    out, done = [], False
    for ln in lines:
        if pat.match(ln):
            if not done:
                out.append(f"{key}: {val}")
                done = True
            continue
        out.append(ln)
    if not done:
        out.append(f"{key}: {val}")
    return out


lines = setkey("font.family", "sans-serif")
lines = setkey("font.sans-serif", "WenQuanYi Zen Hei, DejaVu Sans")
lines = setkey("axes.unicode_minus", "False")
p.write_text("\n".join(lines) + "\n")
print("patched", p)
