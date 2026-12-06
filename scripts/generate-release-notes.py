#!/usr/bin/env python3
"""Generate release-notes.md from docs/templates/release-notes.md and Git history."""

from __future__ import annotations

import argparse
import datetime as dt
import pathlib
import re
import subprocess
import sys

CONVENTIONAL_RE = re.compile(r"^(?P<type>[a-zA-Z]+)(?:\((?P<scope>[^)]+)\))?(?P<breaking>!)?:\s*(?P<desc>.+)$")
PR_NUM_RE = re.compile(r"\(#(\d+)\)")

FEAT_TYPES = {"feat"}
FIX_TYPES = {"fix"}
UI_TYPES = {"style", "ux", "web"}
MAINT_TYPES = {"refactor", "ci", "chore", "docs", "test", "build", "perf", "nerv"}


def git(*args: str) -> str:
    res = subprocess.run(["git", *args], capture_output=True, text=True)
    if res.returncode != 0:
        raise RuntimeError(f"git {' '.join(args)} failed: {res.stderr.strip()}")
    return res.stdout.strip()


def resolve_target_sha(raw_sha: str) -> str:
    ref = raw_sha.strip() or "HEAD"
    return git("rev-parse", ref)


def resolve_previous_tag(raw_prev: str, target_sha: str) -> tuple[str, str]:
    prev = raw_prev.strip()
    if prev:
        git("rev-parse", "--verify", prev)
        return prev, f"{prev}..{target_sha}"

    # Try nearest annotated/lightweight v* tag reachable before target_sha
    probe = subprocess.run(
        ["git", "describe", "--tags", "--abbrev=0", "--match", "v*", f"{target_sha}~1"],
        capture_output=True,
        text=True,
    )
    if probe.returncode == 0 and probe.stdout.strip():
        tag = probe.stdout.strip()
        return tag, f"{tag}..{target_sha}"

    # Fallback: up to last 30 commits when no v* tags exist yet
    fallback = subprocess.run(
        ["git", "rev-list", "--max-count=30", target_sha],
        capture_output=True,
        text=True,
    )
    shas = [line.strip() for line in fallback.stdout.splitlines() if line.strip()]
    if len(shas) > 1:
        oldest = shas[-1]
        short_oldest = oldest[:8]
        return short_oldest, f"{oldest}~1..{target_sha}" if has_parent(oldest) else target_sha
    return "initial", target_sha


def has_parent(sha: str) -> bool:
    res = subprocess.run(["git", "rev-parse", "--verify", f"{sha}~1"], capture_output=True, text=True)
    return res.returncode == 0


def collect_commits(rev_range: str) -> list[tuple[str, str]]:
    raw = git("log", "--no-merges", "--format=%H%x1f%s", rev_range)
    commits: list[tuple[str, str]] = []
    for line in raw.splitlines():
        if "\x1f" not in line:
            continue
        sha, subject = line.split("\x1f", 1)
        commits.append((sha.strip(), subject.strip()))
    return commits


def format_bullet(sha: str, subject: str, repo: str) -> str:
    short = sha[:7]
    text = subject
    m = CONVENTIONAL_RE.match(subject)
    if m:
        scope = m.group("scope")
        desc = m.group("desc").strip()
        breaking = " **[BREAKING]**" if m.group("breaking") else ""
        prefix = f"**{scope}**: " if scope else ""
        text = f"{prefix}{desc}{breaking}"

    if repo:
        text = PR_NUM_RE.sub(rf"([#\1](https://github.com/{repo}/pull/\1))", text)
        commit_ref = f"[`{short}`](https://github.com/{repo}/commit/{sha})"
    else:
        commit_ref = f"`{short}`"
    return f"- {text} ({commit_ref})"


def categorize(commits: list[tuple[str, str]], repo: str) -> dict[str, list[str]]:
    buckets: dict[str, list[str]] = {"feat": [], "fix": [], "ui": [], "maint": []}
    for sha, subject in commits:
        m = CONVENTIONAL_RE.match(subject)
        ctype = m.group("type").lower() if m else ""
        bullet = format_bullet(sha, subject, repo)
        if ctype in FEAT_TYPES:
            buckets["feat"].append(bullet)
        elif ctype in FIX_TYPES:
            buckets["fix"].append(bullet)
        elif ctype in UI_TYPES:
            buckets["ui"].append(bullet)
        else:
            buckets["maint"].append(bullet)
    return buckets


def render_section(items: list[str]) -> str:
    return "\n".join(items) if items else "- 해당 사항 없음"


def main() -> int:
    parser = argparse.ArgumentParser(description="Generate NERV release notes from template and Git log.")
    parser.add_argument("--template", default="docs/templates/release-notes.md")
    parser.add_argument("--output", default="release-notes.md")
    parser.add_argument("--version", default="")
    parser.add_argument("--stage", default="nerv-post-prod")
    parser.add_argument("--sha", default="")
    parser.add_argument("--previous-tag", default="")
    parser.add_argument("--repo", default="")
    parser.add_argument("--date", default="")
    args = parser.parse_args()

    target_sha = resolve_target_sha(args.sha)
    short_sha = target_sha[:8]
    prev_label, rev_range = resolve_previous_tag(args.previous_tag, target_sha)
    version = args.version.strip() or short_sha
    stage = args.stage.strip() or "nerv-post-prod"
    date_str = args.date.strip() or dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%d")
    rollback_ref = prev_label if prev_label != "initial" else short_sha

    commits = collect_commits(rev_range)
    buckets = categorize(commits, args.repo.strip())

    template_path = pathlib.Path(args.template)
    template = template_path.read_text(encoding="utf-8")

    replacements = {
        "{{VERSION}}": version,
        "{{DATE}}": date_str,
        "{{STAGE}}": stage,
        "{{SHA}}": short_sha,
        "{{FULL_SHA}}": target_sha,
        "{{PREV_TAG}}": prev_label,
        "{{ROLLBACK_REF}}": rollback_ref,
        "{{FEAT_SECTION}}": render_section(buckets["feat"]),
        "{{FIX_SECTION}}": render_section(buckets["fix"]),
        "{{UI_SECTION}}": render_section(buckets["ui"]),
        "{{MAINT_SECTION}}": render_section(buckets["maint"]),
    }

    rendered = template
    for key, val in replacements.items():
        rendered = rendered.replace(key, val)

    out_path = pathlib.Path(args.output)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(rendered, encoding="utf-8")
    print(f"Generated {out_path} ({len(commits)} commits, range={prev_label}...{short_sha})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
