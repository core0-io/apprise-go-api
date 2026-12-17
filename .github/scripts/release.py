#!/usr/bin/env python3
"""Changelog and release tags from conventional commit messages.

    release.py next-tag              the next release tag
    release.py changelog             CHANGELOG.md, every release plus Unreleased
    release.py changelog FROM TO     the notes for one release (FROM..TO)

Release tags are plain semver (1.2.3, never v1.2.3), so they are never
confused with upstream apprise-go's v-prefixed tags, which this fork also
carries. The next tag bumps major for a breaking change (type!:), minor for
feat, and patch otherwise; the first release is 1.0.0.

The changelog starts at BASE, the upstream release this fork was taken from:
what came before is upstream's history, in upstream's own changelog. A commit
whose subject ends in "[no docs]" is left out.
"""

import datetime
import os
import re
import subprocess
import sys

BASE = "v0.4.1"
UPSTREAM_CHANGELOG = f"https://github.com/unraid/apprise-go/blob/{BASE}/CHANGELOG.md"

SECTIONS = [
    ("breaking", "⚠ BREAKING CHANGES"),
    ("feat", "Features"),
    ("fix", "Bug Fixes"),
    ("perf", "Performance Improvements"),
    ("refactor", "Other Changes"),
    ("revert", "Reverts"),
    ("docs", "Documentation"),
]

TYPES = "feat|feature|fix|perf|revert|docs|changelog|style|chore|refactor|test|build|ci"
COMMIT = re.compile(rf"^(?P<type>{TYPES})(?P<scope>\([A-Za-z0-9-]+\))?(?P<breaking>!)?: (?P<message>[ -~]+)")
SKIP = re.compile(r"^(Merge|RELEASE|[Ii]nitial commit)")
RELEASE_TAG = re.compile(r"^\d+\.\d+\.\d+(-[-0-9A-Za-z]+)?$")

# precedence: 0 bumps major, 1 minor, 2 patch
PRECEDENCE = {"feat": 1, "feature": 1}


def git(*args):
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True).stdout.strip()


def repo_url():
    return "https://github.com/" + os.environ.get("GITHUB_REPOSITORY", "core0-io/apprise-go-api")


def commits(frm, to):
    """(hash, type, scope, breaking, message) for each conventional commit in frm..to."""
    out = git("log", "--pretty=format:%H %s", f"{frm}..{to}" if frm else to)
    for line in filter(None, out.split("\n")):
        sha, _, subject = line.partition(" ")
        if SKIP.match(subject):
            continue
        m = COMMIT.match(subject)
        if m:
            yield sha, m["type"], (m["scope"] or "")[1:-1], m["breaking"] == "!", m["message"]


def release_tags():
    """Release tags merged into HEAD, newest first, with their dates."""
    out = git("tag", "--merged", "HEAD", "--sort=-v:refname", "--format=%(refname:short) %(creatordate:short)")
    tags = []
    for line in filter(None, out.split("\n")):
        tag, _, date = line.partition(" ")
        if RELEASE_TAG.match(tag):
            tags.append((tag, date))
    return tags


def next_tag():
    tags = release_tags()
    if not tags:
        return "1.0.0"
    current = tags[0][0]
    precedence = 2
    for _, typ, _, breaking, _ in commits(current, "HEAD"):
        precedence = min(precedence, 0 if breaking else PRECEDENCE.get(typ, 2))
    major, minor, patch = current.split(".", 2)
    parts = [int(major), int(minor), int(re.match(r"\d+", patch)[0])]
    parts = [p + 1 if i == precedence else (0 if i > precedence else p) for i, p in enumerate(parts)]
    return ".".join(map(str, parts))


def section(frm, to, date=None):
    url = repo_url()
    head = to == "HEAD"
    title = "Unreleased" if head else to
    if frm:
        end = git("rev-parse", "HEAD") if head else to
        title = f"[{title}]({url}/compare/{frm}...{end})"
    lines = [f"## {title}" + (f" - {date}" if date else "")]
    groups = {}
    for sha, typ, scope, breaking, message in commits(frm, to):
        if message.endswith("[no docs]"):
            continue
        entry = "* " + (f"**{scope}:** " if scope else "") + f"{message} ([{sha[:7]}]({url}/commit/{sha}))"
        groups.setdefault(typ, []).append(entry)
        if breaking:
            groups.setdefault("breaking", []).append(entry)
    for key, heading in SECTIONS:
        if groups.get(key):
            lines += ["", f"### {heading}", *groups[key]]
    return "\n".join(lines) + "\n"


def changelog():
    out = ["# Changelog", ""]
    tags = release_tags()
    to, to_date = "HEAD", datetime.date.today().isoformat() if not tags else None
    for frm, frm_date in tags + [(BASE, None)]:
        out.append(section(frm, to, to_date))
        to, to_date = frm, frm_date
    out.append(f"Earlier history is upstream's: [unraid/apprise-go's changelog to {BASE}]({UPSTREAM_CHANGELOG}).\n")
    return "\n".join(out)


def main(argv):
    if argv[:1] == ["next-tag"]:
        print(next_tag())
    elif argv[:1] == ["changelog"] and len(argv) == 3:
        print(section(argv[1], argv[2]), end="")
    elif argv[:1] == ["changelog"]:
        print(changelog(), end="")
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
