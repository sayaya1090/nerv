"""Reuse only a published release's own successful staging attempt on back-merge."""
import datetime as dt
import hashlib
import json
import os
import platform
import re
import subprocess
import urllib.parse
from pathlib import Path

from ci_checks import discover

REQUIRED = {"console-smoke", "go-test-core", "go-test-app", "go-test",
            "plugin-residue", "check-gate"} | {"check-" + n for n in discover()}
COVERED = ("cmd", "internal/core", "internal/port", "internal/arch",
           "internal/adapter", "internal/app")


def run(*args):
    return subprocess.check_output(args, stderr=subprocess.STDOUT, text=True, timeout=45).strip()


def fingerprint():
    versions = [platform.system(), platform.machine(), platform.release(),
                run("go", "version"), run("go", "env", "GOFLAGS", "CGO_ENABLED"),
                run("java", "-version"), run("node", "--version"), run("npm", "--version"),
                run("python3", "--version")]
    return hashlib.sha256(json.dumps(versions).encode()).hexdigest()


def proof(pr, repo, api, git, now, env):
    head, base = pr["head"], pr["base"]
    ref, sha = head["ref"], head["sha"]
    if (head["repo"]["full_name"] != repo or base["repo"]["full_name"] != repo
            or base["ref"] != "main" or not re.fullmatch(r"release/v\d+\.\d+\.\d+", ref)):
        return
    if git("rev-parse", "HEAD^1", "HEAD^2") != base["sha"] + "\n" + sha:
        return
    if git("rev-parse", "HEAD^{tree}") != git("rev-parse", sha + "^{tree}"):
        return
    version = ref.split("/")[1]
    release = api("releases/tags/" + version)
    if (release["draft"] or release["prerelease"] or not release["published_at"]
            or release["tag_name"] != version or api("commits/" + version)["sha"] != sha):
        return
    query = urllib.parse.urlencode(dict(branch=ref, head_sha=sha, event="workflow_dispatch", per_page=1))
    latest = api("actions/workflows/ci.yml/runs?" + query)["workflow_runs"][0]
    age = now - dt.datetime.fromisoformat(latest["created_at"].replace("Z", "+00:00"))
    if (latest["head_sha"] != sha or latest["event"] != "workflow_dispatch"
            or latest["head_branch"] != ref or latest["path"] != ".github/workflows/ci.yml"
            or latest["head_repository"]["full_name"] != repo or latest["status"] != "completed"
            or latest["conclusion"] != "success" or latest["run_attempt"] != 1
            or not dt.timedelta() <= age <= dt.timedelta(hours=24)):
        return
    rid = int(latest["id"])
    jobs = api(f"actions/runs/{rid}/attempts/1/jobs?per_page=100")["jobs"]
    page = 1
    while len(jobs) == page * 100:
        page += 1
        jobs.extend(api(f"actions/runs/{rid}/attempts/1/jobs?per_page=100&page={page}")["jobs"])
    for name in REQUIRED | {"staging-" + env()}:
        matching = [j for j in jobs if j["name"] == name]
        if len(matching) != 1:
            return
        job = matching[0]
        if (job["run_id"] != rid or job["head_sha"] != sha or job["conclusion"] != "success"
                or not {"self-hosted", "nerv-local"}.issubset(job["labels"])):
            return
    return rid


def uncovered(packages):
    if packages == "./...":
        paths = run("go", "list", "-f", "{{.Dir}}", "./...").splitlines()
        if not paths:
            raise ValueError("empty go list")
        packages = " ".join("./" + str(Path(p).relative_to(Path.cwd())) for p in paths)
    keep = []
    for p in packages.split():
        if not re.fullmatch(r"\./[A-Za-z0-9_./-]+", p):
            raise ValueError("invalid package")
        if not any(p == "./" + root or p.startswith("./" + root + "/") for root in COVERED):
            keep.append(p)
    return " ".join(keep)


def reuse(scope):
    repo = os.environ["GITHUB_REPOSITORY"]
    pr = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())["pull_request"]

    def api(path):
        return json.loads(run("gh", "api", "repos/" + repo + "/" + path))

    rid = proof(pr, repo, api, lambda *args: run("git", *args), dt.datetime.now(dt.timezone.utc), fingerprint)
    if not rid:
        return scope
    # This check is unique to PRs and must run before skipping the UI job.
    if scope["ui"]:
        subprocess.run(["node", "shell-ui/assemble-assets.mjs", "--check"], cwd="clients/web/ui", check=True)
    packages = uncovered(scope["go_packages"])
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
        print(f"Reused [staging](https://github.com/{repo}/actions/runs/{rid}) for {pr['head']['sha']}. "
              f"Additional Go packages: {packages or 'none'}.", file=out)
    return dict(scope, go=bool(packages), go_packages=packages, ui=False, residue="none",
                staging_run=rid, selected=set())


if __name__ == "__main__":
    print("fingerprint=" + fingerprint())
