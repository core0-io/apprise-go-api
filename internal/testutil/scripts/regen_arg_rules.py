#!/usr/bin/env python3
"""Regenerate internal/notify/data/arg_rules.json from arg_probe.py.

Run from the repository root with the parity .venv:
  .venv/bin/python internal/testutil/scripts/regen_arg_rules.py
(Not in upstream apprise-go, which edited the table by hand.)
"""
import json, subprocess, sys
from pathlib import Path

repo = Path(__file__).resolve().parents[3]
apprise_root = (repo / ".." / "apprise").resolve()
out = subprocess.run(
    [sys.executable, str(repo / "internal/testutil/scripts/arg_probe.py"),
     "--apprise-root", str(apprise_root),
     "--cases-root", str(repo / "internal/parity/providers")],
    check=True, capture_output=True, text=True, env={"PYTHONPATH": str(apprise_root), "PATH": "/usr/bin:/bin"},
).stdout
table = {}
for p in json.loads(out):
    rule = {k: v for k, v in p.items() if k not in ("schema", "arg") and v is not None}
    table.setdefault(p["schema"], {})[p["arg"]] = rule
path = repo / "internal/notify/data/arg_rules.json"
old = json.loads(path.read_text())
# keep the file's existing layout: sorted keys, one-space indent
path.write_text(json.dumps(table, indent=1, sort_keys=True) + "\n")
added = sorted(f"{s}.{a}" for s in table for a in table[s] if a not in old.get(s, {}))
removed = sorted(f"{s}.{a}" for s in old for a in old[s] if a not in table.get(s, {}))
print(f"arg_rules.json: {sum(len(v) for v in table.values())} rules; added {added}; removed {removed}")
