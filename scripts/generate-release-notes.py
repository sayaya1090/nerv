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
CASE_PREFIX_RE = re.compile(r"^(?:nerv\([^)]+\)\s*:\s*|\[(?:CASE|REL)-[A-Za-z0-9_-]+\]\s*:?\s*)+", re.IGNORECASE)
BRACKET_TAG_RE = re.compile(r"^\[(?P<tag>[^\]\s]+)\]\s*")
PR_NUM_RE = re.compile(r"\(#(\d+)\)")

FEAT_TYPES = {"feat", "feature"}
FIX_TYPES = {"fix", "bug", "bugfix", "hotfix"}
UI_TYPES = {"style", "ux", "ui", "web"}
MAINT_TYPES = {"refactor", "ci", "chore", "docs", "test", "build", "perf", "nerv"}


def git(*args: str) -> str:
    res = subprocess.run(["git", *args], capture_output=True, text=True)
    if res.returncode != 0:
        raise RuntimeError(f"git {' '.join(args)} failed: {res.stderr.strip()}")
    return res.stdout.strip()


def resolve_target_sha(raw_sha: str) -> str:
    ref = raw_sha.strip() or "HEAD"
    return git("rev-parse", "--verify", "--end-of-options", f"{ref}^{{commit}}")


def has_parent(sha: str) -> bool:
    res = subprocess.run(["git", "rev-parse", "--verify", f"{sha}~1"], capture_output=True, text=True)
    return res.returncode == 0


def resolve_previous_tag(raw_prev: str, target_sha: str) -> tuple[str, str]:
    prev = raw_prev.strip()
    if prev:
        git("rev-parse", "--verify", prev)
        return prev, f"{prev}..{target_sha}"

    probe = subprocess.run(
        ["git", "describe", "--tags", "--abbrev=0", "--match", "v*", f"{target_sha}~1"],
        capture_output=True,
        text=True,
    )
    if probe.returncode == 0 and probe.stdout.strip():
        tag = probe.stdout.strip()
        return tag, f"{tag}..{target_sha}"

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


def normalize_subject_for_classification(subject: str) -> str:
    """Strip leading NERV case wrappers like `nerv(CASE-NERV-490):` or `[CASE-NERV-482]`."""
    return CASE_PREFIX_RE.sub("", subject.strip()).strip()


def classify_commit(subject: str) -> str:
    """Classify a commit subject into one of: 'feat', 'fix', 'ui', 'maint'."""
    norm = normalize_subject_for_classification(subject)

    # 1. Inspect leading bracket tag(s), e.g. `[feat/cases-releases]`, `[UX/motion]`, `[question/bug]`
    probe = norm
    while True:
        bm = BRACKET_TAG_RE.match(probe)
        if not bm:
            break
        raw_tag = bm.group("tag").strip().lower()
        parts = [p for p in raw_tag.split("/") if p]
        primary = parts[0] if parts else ""
        if primary in FEAT_TYPES:
            return "feat"
        if primary in FIX_TYPES:
            return "fix"
        if primary in UI_TYPES:
            return "ui"
        if primary in MAINT_TYPES:
            return "maint"
        # Check secondary subtag (e.g. `[question/bug]`)
        for sub in parts[1:]:
            if sub in FEAT_TYPES:
                return "feat"
            if sub in FIX_TYPES:
                return "fix"
            if sub in UI_TYPES:
                return "ui"
        probe = probe[bm.end():].strip()

    # 2. Conventional commit prefix on normalized subject (or original subject when not `nerv(...)`)
    for candidate in (norm, subject.strip()):
        cm = CONVENTIONAL_RE.match(candidate)
        if not cm:
            continue
        ctype = cm.group("type").lower()
        if ctype in FEAT_TYPES:
            return "feat"
        if ctype in FIX_TYPES:
            return "fix"
        if ctype in UI_TYPES:
            return "ui"
        if ctype != "nerv":
            return "maint"

    # 3. Release-failure / bug-fix Korean subject fallback (e.g. `[릴리즈 v0.10.73] ... 실패 수정`)
    if "실패 수정" in norm or "버그 수정" in norm:
        return "fix"

    return "maint"


def categorize(commits: list[tuple[str, str]], repo: str) -> dict[str, list[str]]:
    buckets: dict[str, list[str]] = {"feat": [], "fix": [], "ui": [], "maint": []}
    for sha, subject in commits:
        bucket = classify_commit(subject)
        bullet = format_bullet(sha, subject, repo)
        buckets[bucket].append(bullet)
    return buckets


def render_section(items: list[str]) -> str:
    return "\n".join(items) if items else "- 해당 사항 없음"


def range_marker(base: str, head: str) -> str:
    if not re.fullmatch(r"[A-Za-z0-9_+./-]+", base) or ".." in base:
        raise ValueError("invalid release comparison base")
    if not re.fullmatch(r"[0-9a-fA-F]{40}|[0-9a-fA-F]{64}", head):
        raise ValueError("expected full candidate commit")
    return f"<!-- release-range:v1 base={base} head={head} -->"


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

    if "<!-- release-range:" in rendered:
        raise ValueError("duplicate release range marker")
    # For a history window the comparison starts at the parent of the oldest
    # included commit. Use the actual git range, not the shortened display label.
    base = rev_range.split("..", 1)[0] if ".." in rev_range else "initial"
    if base.endswith("~1"):
        base = resolve_target_sha(base)
    rendered = range_marker(base, target_sha) + "\n\n" + rendered

    out_path = pathlib.Path(args.output)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(rendered, encoding="utf-8")
    print(f"Generated {out_path} ({len(commits)} commits, range={prev_label}...{short_sha})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
