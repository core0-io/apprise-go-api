#!/usr/bin/env python3
"""Regenerate internal/notify/data/{choice_args,int_args,host_requirements,
token_formats}.json from their probes, as the *_TableCurrent tests read them.

Run from the repository root with the parity .venv (upstream apprise-go
kept these by hand). arg_rules.json has its own regen_arg_rules.py.
"""
import json, subprocess, sys, tempfile
from pathlib import Path

repo = Path(__file__).resolve().parents[3]
ref = str((repo / ".." / "apprise").resolve())
scripts = repo / "internal/testutil/scripts"
data = repo / "internal/notify/data"
env = {"PYTHONPATH": ref, "PATH": "/usr/bin:/bin:/usr/local/go/bin:/opt/homebrew/bin"}

schema = subprocess.run(["go", "run", "./cmd/apprise", "--schema"], cwd=repo, check=True,
                        capture_output=True, text=True).stdout
with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False) as f:
    f.write(schema)
    schema_path = f.name

def probe(name, *extra):
    out = subprocess.run([sys.executable, str(scripts / f"{name}.py"), "--apprise-root", ref,
                          "--cases-root", str(repo / "internal/parity/providers"), *extra],
                         check=True, capture_output=True, text=True, env=env).stdout
    return json.loads(out)

def write(name, table, indent):
    path = data / f"{name}.json"
    old = json.loads(path.read_text())
    path.write_text(json.dumps(table, indent=indent, sort_keys=True) + "\n")
    flat = lambda t: {f"{s}.{k}" for s in t for k in (t[s] if isinstance(t[s], dict) else [])}
    print(f"{name}.json: added {sorted(flat(table) - flat(old))}; removed {sorted(flat(old) - flat(table))}")

def indent_of(name):
    text = (data / f"{name}.json").read_text()
    line = text.split("\n")[1]
    return len(line) - len(line.lstrip(" "))

choice = {}
for p in probe("choice_probe", "--schema-json", schema_path):
    if p.get("rejects_invalid"):
        choice.setdefault(p["schema"], {})[p["arg"]] = {"aliases": p.get("aliases") or [], "values": p["values"]}
write("choice_args", choice, indent_of("choice_args"))

ints = {}
for p in probe("int_probe", "--schema-json", schema_path):
    if not (p.get("rejects_nonnumeric") or p.get("rejects_below") or p.get("rejects_above")):
        continue
    rule = {"rejects_nonnumeric": bool(p.get("rejects_nonnumeric"))}
    if p.get("rejects_below") and p.get("min") is not None:
        rule["min"] = p["min"]
    if p.get("rejects_above") and p.get("max") is not None:
        rule["max"] = p["max"]
    ints.setdefault(p["schema"], {})[p["arg"]] = rule
write("int_args", ints, indent_of("int_args"))

write("host_requirements", probe("host_probe"), indent_of("host_requirements"))

tokens = {}
for p in probe("token_regex"):
    if p.get("verified") is False:
        continue
    tokens.setdefault(p["schema"], {})[p["field"]] = {k: p[k] for k in ("ignorecase", "override_args", "pattern", "token") if k in p}
write("token_formats", tokens, indent_of("token_formats"))
