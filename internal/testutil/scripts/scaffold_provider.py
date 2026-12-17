#!/usr/bin/env python3
"""Wire a newly written provider into the port (for porting releases).

  .venv/bin/python internal/testutil/scripts/scaffold_provider.py \\
      <provider> <GoType> <registry> <order> [cases.json]

internal/notify/<provider>.go must already hold New<GoType>Target. This
appends the schema entry schema_gen generates from upstream, registers every
scheme upstream gives the plugin in registry_<registry>.go, targetBuilders and
the parity builders, and writes the provider's parity manifest (and cases,
from the JSON file given). Idempotent: anything already present is kept.
"""
import json, re, subprocess, sys
from pathlib import Path

repo = Path(__file__).resolve().parents[3]
provider, gotype, registry, order = sys.argv[1:5]
cases_file = sys.argv[5] if len(sys.argv) > 5 else None
ref = (repo / ".." / "apprise").resolve()
py = repo / ".venv/bin/python"

probe = f"""
import json
from apprise.plugins import N_MGR
N_MGR.load_modules()
for p in N_MGR.plugins():
    names = []
    for a in ("protocol", "secure_protocol"):
        v = getattr(p, a, None)
        names += [v] if isinstance(v, str) else list(v or [])
    if {provider!r} in names:
        print(json.dumps(names)); break
"""
schemes = json.loads(subprocess.run([str(py), "-c", probe], check=True, capture_output=True, text=True,
                                    env={"PYTHONPATH": str(ref), "PATH": "/usr/bin:/bin"}).stdout)

def insert_into_map(path, header_re, entries):
    src = path.read_text()
    m = re.search(header_re, src)
    assert m, (path, header_re)
    end = src.index("\n}\n", m.end())
    body = src[m.end():end]
    add = "".join(e for key, e in entries if f'\n\t"{key}":' not in "\n" + body)
    if add:
        src = src[:end] + "\n" + add.rstrip("\n") + src[end:]
        path.write_text(src)

notify = repo / "internal/notify"
gofile = notify / f"{provider}.go"
assert gofile.exists(), f"write {gofile} first"
if "RegisterSchemaEntryOrdered(" not in gofile.read_text():
    entry = subprocess.run([str(py), str(repo / "internal/tools/schema_gen/main.py"), provider, order],
                           check=True, capture_output=True, text=True, cwd=repo,
                           env={"PYTHONPATH": str(ref), "PATH": "/usr/bin:/bin"}).stdout
    gofile.write_text(gofile.read_text().rstrip("\n") + "\n\n" + entry)

insert_into_map(notify / f"registry_{registry}.go", r"var \w+Schemas = map\[string\]struct\{\}\{",
                [(s, f'\t"{s}": {{}},\n') for s in schemes])
insert_into_map(notify / "target.go", r"var targetBuilders = map\[string\]buildTargetFunc\{",
                [(s, f'\t"{s}": func(p *ParsedURL) (Sender, error) {{ return New{gotype}Target(p) }},\n') for s in schemes])
insert_into_map(repo / "internal/parity/provider_registry_test.go", r"var providerBuilders = map\[string\]buildTargetFunc\{",
                [(provider, f'\t"{provider}": func(parsed *notify.ParsedURL) (requestSender, error) {{\n\t\treturn notify.New{gotype}Target(parsed)\n\t}},\n')])

pdir = repo / "internal/parity/providers" / provider
pdir.mkdir(parents=True, exist_ok=True)
manifest = pdir / "manifest.json"
if not manifest.exists():
    manifest.write_text(json.dumps({"name": provider, "schemas": schemes}, indent=2) + "\n")
if cases_file:
    (pdir / "cases.json").write_text(json.dumps(json.loads(Path(cases_file).read_text()), indent=2) + "\n")
for f in [gofile, notify / f"registry_{registry}.go", notify / "target.go", repo / "internal/parity/provider_registry_test.go"]:
    subprocess.run(["gofmt", "-w", str(f)], check=True)
print(f"{provider}: schemes {schemes} registered ({registry})")
