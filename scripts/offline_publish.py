"""Observe the candidate's Git transport inside an isolated local runner only."""
import hashlib
import io
import json
import os
import re
import subprocess as sp
import tarfile
import tempfile
from concurrent.futures import ThreadPoolExecutor, wait
from datetime import datetime, timezone
from pathlib import Path

WORKFLOW = ".github/workflows/console-demo-pages.yml"
DEST = "git@github.com:sayaya1090/nerv-demo.git"
COMMAND = "git-receive-pack 'sayaya1090/nerv-demo.git'"
ROOT = Path(__file__).resolve().parents[1]


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def canonical(data):
    return json.dumps(data, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode()


def stamp():
    return datetime.now(timezone.utc).isoformat()


def parsed(value):
    # Go time.Time uses RFC3339Nano, including variable-length fractions.
    value = re.sub(r"\.(\d{1,9})(?=Z|[+-])", lambda m: "." + m[1].ljust(6, "0")[:6], value)
    result = datetime.fromisoformat(value.replace("Z", "+00:00"))
    require(result.tzinfo == timezone.utc, "expected UTC")
    return result


def candidate(sha):
    require(re.fullmatch("[0-9a-f]{40}", sha), "full candidate required")
    workflow = sp.check_output(["git", "--no-replace-objects", "show", sha + ":" + WORKFLOW],
                               cwd=ROOT, env=dict(os.environ, GIT_NO_LAZY_FETCH="1"))
    # A safe YAML loader preserves block indentation and trailing LF semantics.
    extract = r'''
      require "yaml"
      job = YAML.safe_load(STDIN.read).fetch("jobs").fetch("build")
      abort unless job.fetch("env").fetch("DEMO_REPO") == "sayaya1090/nerv-demo"
      steps = job.fetch("steps").select { |s| s["name"] == 'Publish to ${{ env.DEMO_REPO }} (gh-pages)' }
      abort unless steps.size == 1
      STDOUT.write(steps.first.fetch("run"))
    '''
    step = sp.check_output(["ruby", "-e", extract], input=workflow)
    require(step.splitlines().count(b'git push -q --force "git@github.com:${DEMO_REPO}.git" gh-pages') == 1,
            "review changed publish target")
    return dict(kind="offline_call", candidate_sha=sha, workflow_sha256=digest(workflow),
                publish_run_sha256=digest(step)), step


def approve(scope, expected):
    require(all(scope.get(k) == v for k, v in expected.items()), "approval scope or candidate mismatch")
    require(all(str(scope.get(k) or "").strip() for k in ("approved_by", "approved_at", "reason"))
            and parsed(scope["approved_at"]) <= datetime.now(timezone.utc), "missing manager approval")


BOOT = r"""
set -eu
test "$$" = 1
test "$(ls /sys/class/net)" = lo
for cap in CapEff CapPrm CapBnd CapAmb CapInh; do
  grep -Eq "^${cap}:[[:space:]]+0+$" /proc/1/status
done
grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/1/status
test ! -e /run/secrets || test -z "$(ls -A /run/secrets)"
echo isolation-verified
cd /tmp
tar xf -
exec env -i HOME=/tmp PATH=/tmp/tools:/usr/bin:/bin GIT_CONFIG_NOSYSTEM=1 GIT_SSH_VARIANT=ssh \
  DEPLOY_KEY=offline-placeholder DEMO_REPO=sayaya1090/nerv-demo GITHUB_REPOSITORY=sayaya1090/nerv \
  GITHUB_SHA="$(cat candidate)" /bin/bash -eu runner
"""
TOOLS = {
    "tools/ssh-keyscan": """#!/bin/bash
[[ "$*" == "-t ed25519 github.com" ]]
""",
    "tools/git": """#!/bin/bash
set -eu
if [[ $1 == push ]]; then
  [[ "$*" == 'push -q --force git@github.com:sayaya1090/nerv-demo.git gh-pages' ]]
  printf 'push %s %s %s\\n' "$(date -u +%FT%T.%6NZ)" "$4" "$5" >> /tmp/events
fi
exec /usr/bin/git "$@"
""",
    "tools/ssh": """#!/bin/bash
set -eu
[[ "${@: -2:1}" == git@github.com ]]
[[ "${@: -1}" == "git-receive-pack 'sayaya1090/nerv-demo.git'" ]]
printf 'ssh %s %s\\n' "$(date -u +%FT%T.%6NZ)" "${@: -1}" >> /tmp/events
exec /usr/bin/git receive-pack /tmp/sink
""",
    "runner": """git init -q --bare sink
bash -eo pipefail publish
git --git-dir=sink rev-parse --verify refs/heads/gh-pages
git --version
cat events
""",
}


def payload(site, sha, step):
    data = io.BytesIO()
    with tarfile.open(mode="w", fileobj=data) as tar:
        for path in site.rglob("*"):
            require(not path.is_symlink() and ".git" not in path.parts, "unsafe demo entry")
            if not path.is_dir():
                require(path.is_file(), "non-file demo entry")
                tar.add(path, "build/demo/" + str(path.relative_to(site)), recursive=False)
        for name, content in {**TOOLS, "candidate": sha, "publish": step}.items():
            raw = content if isinstance(content, bytes) else content.encode()
            info = tarfile.TarInfo(name)
            info.mode, info.size = 0o755, len(raw)
            tar.addfile(info, io.BytesIO(raw))
    return data.getvalue()


def dropped(caps):
    # Podman expands --cap-drop=ALL into its default set. BOOT checks the
    # effective and bounding sets before reading any candidate bytes.
    defaults = set("CHOWN DAC_OVERRIDE FOWNER FSETID KILL NET_BIND_SERVICE SETFCAP SETGID SETPCAP SETUID SYS_CHROOT".split())
    names = {c.upper().removeprefix("CAP_") for c in caps or []}
    return "ALL" in names or defaults <= names


def isolation(container, image):
    host = container["HostConfig"]
    require(container["Image"].removeprefix("sha256:") == image[7:] and
            container["Config"]["User"] == "65534:65534" and
            dropped(host["CapDrop"]) and not host.get("CapAdd") and
            host["NetworkMode"] == "none" and host["PidMode"] in ("", "private") and
            not host["Privileged"] and host["ReadonlyRootfs"] and not host.get("Binds")
            and not host.get("VolumesFrom") and not host.get("Devices") and
            all(m["Type"] == "tmpfs" for m in container["Mounts"]), "unsafe runner isolation")
    return dict(image=image, network=host["NetworkMode"], pid=host["PidMode"] or "private",
                user=container["Config"]["User"], cap_drop=host["CapDrop"],
                mounts=[m["Type"] for m in container["Mounts"]], readonly=True,
                environment="env -i; placeholder only", tools=digest(canonical(TOOLS)), boot=digest(BOOT.encode()))


def execute(image, archive):
    require(re.fullmatch("sha256:[a-f0-9]{64}", image), "pin a local image ID")
    with tempfile.TemporaryDirectory() as config:
        def docker(*args, data=None):
            return sp.check_output(["docker", "--config", config, "--host", "unix:///var/run/docker.sock",
                                    *args], env={"PATH": os.environ["PATH"], "HOME": config},
                                   input=data, timeout=45)
        # Default PID namespace is private. Confirm in inspect and as PID 1 in BOOT.
        cid = docker("create", "--pull=never", "-i", "--network=none",
                     "--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only",
                     "--tmpfs=/run/secrets:ro,noexec,nosuid,nodev,size=64k",
                     "--tmpfs=/tmp:rw,exec,nosuid,nodev,size=256m,mode=1777", "--user=65534:65534",
                     "--entrypoint=/bin/bash", image, "-c", BOOT).decode().strip()
        require(re.fullmatch("[a-f0-9]{64}", cid), "invalid runner ID")
        try:
            info = isolation(json.loads(docker("inspect", cid))[0], image)
            lines = docker("start", "-ai", cid, data=archive).decode().splitlines()
            require(lines and lines[0] == "isolation-verified", "runner preflight incomplete")
            info["preflight"] = lines[0]
            return cid, info, lines[1:]
        finally:
            docker("rm", "-f", cid)


def observe(check, job):
    samples = []

    def sample():
        check()
        now = stamp()
        if not samples or samples[-1] != now:
            samples.append(now)

    sample()
    with ThreadPoolExecutor(max_workers=1) as pool:
        future = pool.submit(job)
        while not future.done():
            wait([future], timeout=.2)
            sample()
        result = future.result()
    sample()
    return samples, result


def validate(samples, lines, restored):
    require(len(lines) == 4 and re.fullmatch("[0-9a-f]{40}", lines[0]) and
            lines[1].startswith("git version "), "missing local receive or duplicate events")
    push, ssh = lines[2].split(" ", 2), lines[3].split(" ", 2)
    require(push[0] == "push" and push[2] == DEST + " gh-pages" and ssh[0] == "ssh"
            and ssh[2] == COMMAND, "wrong local transport target")
    times = list(map(parsed, samples))
    require(len(times) >= 2 and all(0 < (b-a).total_seconds() <= 1 for a, b in zip(times, times[1:]))
            and times[0] < parsed(push[1]) <= parsed(ssh[1]) < times[-1] < parsed(restored),
            "transport outside continuous downtime")
    return push[1], ssh[1]


def scope_for(overview, sha):
    release = overview["release"]
    gates = [m for m in release["test_schedule"] if m["milestone_id"] == "out-of-band-deploy"]
    require(release["deployment"]["candidate_sha"] == sha and
            overview["readiness"]["publication_kind"] == "offline_call" and len(gates) == 1
            and gates[0]["mode"] == "agent_auto", "current release requires manager offline_call registration")
    expected, step = candidate(sha)
    scope = gates[0].get("publication_scope") or {}
    approve(scope, expected)
    return dict(release_id=release["release_id"], scope=scope), step


def scripts(sha):
    return {name: digest(sp.check_output(["git", "--no-replace-objects", "show", sha + ":" + name],
                                        cwd=ROOT, env=dict(os.environ, GIT_NO_LAZY_FETCH="1")))
            for name in ("scripts/nerv-self-deploy.sh", "scripts/self_deploy_guard.py",
                         "clients/web/ui/demo/build-demo.mjs")} | {
        name: digest((ROOT / name).read_bytes())
        for name in ("scripts/verify-out-of-band.py", "scripts/offline_publish.py",
                     "clients/web/ui/test/drill-chromium.cjs")}


def proof(raw, binding, sha, image):
    require(raw["binding"] == binding and raw["scripts"] == scripts(sha), "release or scripts changed")
    scope, runner = binding["scope"], raw["runner"]
    require(runner["image"] == image and runner["network"] == "none" and
            runner["pid"] == "private" and runner["readonly"] and runner["user"] == "65534:65534" and
            dropped(runner["cap_drop"]) and runner["preflight"] == "isolation-verified" and
            all(m == "tmpfs" for m in runner["mounts"]) and runner["tools"] == digest(canonical(TOOLS))
            and runner["boot"] == digest(BOOT.encode()), "runner configuration mismatch")
    run = raw["drill_run_id"]
    require(re.fullmatch("drill-[a-f0-9]{32}", run) and re.fullmatch("[a-f0-9]{64}", raw["container"])
            and raw["server"] != raw["container"], "invalid drill identities")
    require(raw["backup"] == raw["restored"] == raw["baseline"] and
            all(raw["replacement"][key] != raw["backup"][key] for key in ("nerv", "nerv-web"))
            and raw["receipt"] == {"sha": sha, "release_id": run, "status": "passed"},
            "replacement or recovery mismatch")
    samples, restored = raw["samples"], raw["restored_at"]
    push, ssh = validate(samples, raw["transport"], restored)
    require(parsed(scope["approved_at"]) <= parsed(raw["stopped"]) <= parsed(samples[0])
            and parsed(samples[-1]) < parsed(raw["healthy"]) < parsed(restored)
            <= datetime.now(timezone.utc), "wrong approval or server interval")
    call = dict(source_sha=sha, drill_run_id=run, publish_run_sha256=scope["publish_run_sha256"],
                server=raw["server"], runner=raw["container"], basis=run + "/raw.json sha256=" + digest(canonical(raw)),
                network_none=True, private_pid=True, no_host_mounts=True, no_credentials=True,
                uninterrupted=True, destination=DEST, ssh_command=COMMAND, branch="gh-pages",
                down_samples=samples, push_at=push, ssh_at=ssh, restored_at=restored,
                backup_sha256=raw["backup"]["nerv-web"], restored_sha256=raw["restored"]["nerv-web"])
    inputs = dict(script_sha256=digest(canonical(raw["scripts"])), workflow_sha256=scope["workflow_sha256"],
                  runner_sha256=digest(canonical(dict(runner, id=raw["container"], git=raw["transport"][1]))))
    return dict(candidate_sha=sha, drill_run_id=run, replaced=True, restarted=True, restored=True,
                inputs=inputs, offline_call=call)


class Offline:
    def __init__(self, overview, sha, image):
        self.binding, self.step = scope_for(overview, sha)
        require(re.fullmatch("sha256:[0-9a-f]{64}", image), "pin a local image ID")
        self.sha, self.image = sha, image

    def collect(self, site, check, run, port, stopped, baseline, binaries):
        archive = payload(site, self.sha, self.step)
        samples, (cid, info, lines) = observe(check, lambda: execute(self.image, archive))
        self.raw = dict(binding=self.binding, scripts=scripts(self.sha), drill_run_id=run,
                        server=f"loopback:{port}/{run}", stopped=stopped, baseline=baseline,
                        backup={b.name: digest(b.with_suffix(".prev").read_bytes()) for b in binaries},
                        replacement={b.name: digest(b.read_bytes()) for b in binaries},
                        samples=samples, container=cid, runner=info, transport=lines)

    def save(self, directory, binaries, healthy, receipt):
        self.raw.update(healthy=healthy, restored_at=stamp(),
                        restored={b.name: digest(b.read_bytes()) for b in binaries},
                        receipt={k: receipt[k] for k in ("sha", "release_id", "status")})
        path = directory / self.raw["drill_run_id"]
        path.mkdir(mode=0o700)
        (path / "raw.json").write_bytes(canonical(self.raw))
        result = proof(self.raw, self.binding, self.sha, self.image)
        (path / "deployment_proof.json").write_bytes(canonical(result))

    def replay(self, path):
        raw = json.loads((path / "raw.json").read_bytes())
        require(path.name == raw["drill_run_id"], "wrong drill directory")
        result = proof(raw, self.binding, self.sha, self.image)
        require((path / "deployment_proof.json").read_bytes() == canonical(result), "proof changed")
        return result
