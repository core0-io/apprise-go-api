#!/usr/bin/env python3
"""Rewrite overflowLimitsBySchema in internal/notify/overflow.go from upstream.

Rows that differ from overflow_limits.py's dump are rewritten; rows are added
for schemes the port registers (registry_*.go) and upstream has limits for.
countThreshold, maxCountWidth and format are kept on an existing row; a new
row takes upstream's. Run from the repository root with the parity .venv.
(Upstream apprise-go edited the table by hand.)
"""
import json, re, subprocess, sys
from pathlib import Path

repo = Path(__file__).resolve().parents[3]
ref = (repo / ".." / "apprise").resolve()
dump = json.loads(subprocess.run(
    [sys.executable, str(repo / "internal/testutil/scripts/overflow_limits.py")],
    check=True, capture_output=True, text=True, env={"PYTHONPATH": str(ref), "PATH": "/usr/bin:/bin"}).stdout)

registered = set()
for f in (repo / "internal/notify").glob("registry_*.go"):
    registered |= set(re.findall(r'^\s+"([a-z0-9]+)":\s*\{\},', f.read_text(), re.M))
registered |= set(re.findall(r'^\s+"([a-z0-9]+)":\s*\{\},', (repo / "internal/notify/registry.go").read_text(), re.M))

path = repo / "internal/notify/overflow.go"
src = path.read_text()
start = src.index("var overflowLimitsBySchema = map[string]overflowLimits{")
end = src.index("\n}\n", start)
table = src[start:end]
row_re = re.compile(r'^\t"([a-z0-9]+)":\s*\{(.*)\},$', re.M)
rows = {m.group(1): m.group(2) for m in row_re.finditer(table)}

def field(body, name, default=None):
    m = re.search(name + r':\s*([^,]+?)(?:,|$)', body)
    return m.group(1).strip() if m else default

def render(schema, up, old):
    body = up["body_maxlen"] if up["body_maxlen"] is not None else -1
    title = up["title_maxlen"] if up["title_maxlen"] is not None else -1
    count = field(old, "countThreshold") if old else str(up["overflow_display_count_threshold"])
    width = field(old, "maxCountWidth") if old else str(up["overflow_max_display_count_width"])
    fmt = field(old, "format") if old else json.dumps(up["notify_format"] or "text")
    parts = [f"bodyMax: {body}", f"titleMax: {title}", f"lineMax: {up['body_max_line_count'] or 0}",
             f"amalgamateTitle: {'true' if up['overflow_amalgamate_title'] else 'false'}",
             f"buffer: {up['overflow_buffer'] or 0}", f"countThreshold: {count}", f"maxCountWidth: {width}"]
    once = up.get("overflow_display_title_once")
    if once is not None:
        parts.append(f"displayTitleOnce: overflowBool({'true' if once else 'false'})")
    elif old and "displayTitleOnce" in old:
        parts.append("displayTitleOnce: " + field(old, "displayTitleOnce"))
    parts.append(f"format: {fmt}")
    return ", ".join(parts)

def same(old, up):
    want = (up["body_maxlen"] if up["body_maxlen"] is not None else -1,
            up["title_maxlen"] if up["title_maxlen"] is not None else -1,
            up["body_max_line_count"] or 0, up["overflow_buffer"] or 0, bool(up["overflow_amalgamate_title"]))
    got = (int(field(old, "bodyMax")), int(field(old, "titleMax")), int(field(old, "lineMax", "0")),
           int(field(old, "buffer", "0")), field(old, "amalgamateTitle") == "true")
    return want == got

changed, added = [], []
for schema, up in sorted(dump.items()):
    if up["body_maxlen"] is None and up["title_maxlen"] is None:
        continue
    if schema in rows:
        if not same(rows[schema], up):
            rows[schema] = render(schema, up, rows[schema]); changed.append(schema)
    elif schema in registered:
        rows[schema] = render(schema, up, None); added.append(schema)

head = table.split("\n", 1)[0]
new_table = head + "\n" + "\n".join(f'\t"{s}": {{{rows[s]}}},' for s in sorted(rows))
path.write_text(src[:start] + new_table + src[end:])
subprocess.run(["gofmt", "-w", str(path)], check=True)
print(f"overflow.go: rewrote {changed}; added {added}")
