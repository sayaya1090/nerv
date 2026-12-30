"""Service and binary pair checks for nerv-self-deploy.sh. No service mutations."""
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import stat
import subprocess
import sys
import tempfile
from datetime import datetime, timezone


def require(ok, message):
    if not ok:
        raise ValueError(message)


def approved_wrapper_pin():
    """Read a data-only, per-user approval outside the candidate and web.env."""
    home = Path.home()
    directory = home / ".nerv"
    path = directory / "io.nerv.magi-nerv-web.sha256"
    inherited = os.environ.get("NERV_LAUNCHD_WRAPPER_SHA256", "")
    try:
        path.lstat()
    except FileNotFoundError:
        return ""
    require(home.is_absolute() and directory.resolve(strict=True) == directory,
            "unsafe wrapper approval directory")
    for parent in (home, directory):
        info = parent.stat()
        require(info.st_uid in (0, os.getuid()) and not info.st_mode & 0o022,
                "unsafe wrapper approval directory permissions")
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        info = os.fstat(fd)
        require(stat.S_ISREG(info.st_mode) and info.st_uid in (0, os.getuid())
                and info.st_nlink == 1 and not info.st_mode & 0o077,
                "unsafe wrapper approval file")
        raw = os.read(fd, 66)
    finally:
        os.close(fd)
    require(re.fullmatch(rb"[0-9a-f]{64}\n?", raw), "invalid wrapper approval file")
    pin = raw.decode("ascii").rstrip("\n")
    require(not inherited or inherited == pin, "conflicting wrapper approvals")
    return pin


def launchd_wrapper(web, label, output, pin):
    # Only the independently reviewed foreground profile. Never run/source it.
    wrapper = web.with_name("magi-nerv-web")
    require(label == "io.nerv.magi-nerv-web", "launchd wrapper requires io.nerv.magi-nerv-web label")
    require(pin, "missing reviewed NERV_LAUNCHD_WRAPPER_SHA256 in deployment environment")
    require(re.fullmatch("[0-9a-f]{64}", pin),
            "invalid NERV_LAUNCHD_WRAPPER_SHA256 format; expected 64 lowercase hex digits")
    require(output.splitlines().count("\targuments = {") == 1 and
            f"\n\targuments = {{\n\t\t{wrapper}\n\t\trun-foreground\n\t}}\n" in output,
            "launchd wrapper arguments mismatch")
    require(wrapper.resolve(strict=True) == wrapper, "noncanonical wrapper path")
    for path in (wrapper, web, *wrapper.parents):
        info = path.lstat()
        sticky_parent = path in wrapper.parent.parents and info.st_uid == 0 and info.st_mode & 0o1000
        require(info.st_uid in (0, os.getuid()) and (not info.st_mode & 0o022 or sticky_parent),
                "unsafe wrapper ownership or permissions")
    require(web.is_file() and not web.is_symlink() and os.access(web, os.X_OK), "unsafe wrapper target")
    require(wrapper.is_file() and os.access(wrapper, os.X_OK), "unsafe wrapper executable")
    raw = wrapper.read_bytes()
    require(hashlib.sha256(raw).hexdigest() == pin, "launchd wrapper digest mismatch")
    # The pin authenticates control flow. Also bind its literal target to --bin-dir.
    require(re.findall(rb"^[ \t]*exec[ \t]+(.+)$", raw, re.M) == [os.fsencode(shlex.quote(str(web))) + b" \\"],
            "launchd wrapper exec target mismatch")
    return pin


def service(web, label, unit):
    mac = sys.platform == "darwin"
    name = label if mac else unit
    require(re.fullmatch(r"[\w@][\w@.-]*", name), "invalid service name")
    target = f"gui/{os.getuid()}/{label}" if mac else f"user/{os.getuid()}/{unit}"
    cmd = (["launchctl", "print", target] if mac else
           ["systemctl", "--user", "show", "--property=Id,LoadState,ExecStart", unit])
    try:
        output = subprocess.check_output(cmd, stderr=subprocess.DEVNULL, text=True, timeout=10)
    except (OSError, subprocess.SubprocessError):
        raise ValueError(f"cannot inspect {target}; check registration, user domain and permissions")
    if mac:
        require(output.splitlines()[:1] == [target + " = {"], "launchd domain/label mismatch")
        paths = re.findall(r"^[ \t]*program = (.+)$", output, re.M)
        pin = os.environ.get("NERV_LAUNCHD_WRAPPER_SHA256", "")
        if paths == [str(web.with_name("magi-nerv-web"))]:
            return target + " via magi-nerv-web@" + launchd_wrapper(web, label, output, pin)
        require(not pin, "expected pinned launchd wrapper registration")
    else:
        lines = output.splitlines()
        require("Id=" + unit in lines and "LoadState=loaded" in lines, "systemd user unit mismatch")
        paths = re.findall(r"\{\s*path=([^;]+?)\s*;", output)
    require(paths == [str(web)], f"service executable mismatch for {target}; check --bin-dir")
    return target


def digest(path):
    require(not path.is_symlink() and path.is_file(), f"missing or unsafe {path.name}")
    require(os.access(path, os.R_OK | os.X_OK), f"check read/execute permissions on {path.name}")
    sha = hashlib.sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            sha.update(chunk)
    return sha.hexdigest()


def installed(paths):
    pair = {}
    for path in paths:
        sha = digest(path)
        version = subprocess.check_output([path, "--version"], text=True,
                                          stderr=subprocess.DEVNULL, timeout=10).strip()
        match = re.fullmatch(re.escape(path.name) + r" (\S+) \(([^,]+), .+\)", version)
        require(match, f"cannot identify installed {path.name}")
        pair[path.name] = dict(version=match[1], commit=match[2], sha256=sha)
    require(len({(v["version"], v["commit"]) for v in pair.values()}) == 1,
            "mixed installed CLI/web versions or commits")
    return pair


def verify(paths, pair):
    # Never execute a backup to discover its version. Bind it by exact bytes.
    hashes = [digest(path) for path in paths]
    matches = [sha == pair[name]["sha256"] for sha, name in zip(hashes, ("nerv", "nerv-web"))]
    require(any(matches), "stale or changed backup pair; check deployment receipt")
    require(all(matches), "mixed CLI/web backup pair; recover both from the same deployment")


def replace_pair(sources, destinations, pair):
    with tempfile.TemporaryDirectory(dir=destinations[0].parent) as tmp:
        staged = []
        for src in sources:
            staged.append(Path(shutil.copy2(src, tmp)))
        verify(staged, pair)
        for stage, dest in zip(staged, destinations):
            stage.replace(dest)
        verify(destinations, pair)


def save_record(path, record):
    raw = json.dumps(record, sort_keys=True).encode()
    with tempfile.TemporaryDirectory(dir=path.parent) as tmp:
        staged = Path(tmp) / path.name
        staged.write_bytes(raw)
        staged.chmod(0o600)
        staged.replace(path)
    return hashlib.sha256(raw).hexdigest()


def preserve_legacy(backups, receipt):
    require(not receipt.is_symlink(), "unsafe backup receipt")
    if receipt.exists():
        require(receipt.is_file(), "unsafe backup receipt")
        return
    legacy = [p for p in backups if p.exists() or p.is_symlink()]
    if not legacy:
        return
    require(os.environ.get("NERV_ARCHIVE_LEGACY_BACKUP") == "1",
            "unverified legacy backup; review and set NERV_ARCHIVE_LEGACY_BACKUP=1 for one deployment")
    archive = Path(tempfile.mkdtemp(prefix="unverified-", dir=receipt.parent))
    print(f"preserving unverified files in {archive}", file=sys.stderr)
    for src in legacy:
        sha = digest(src)
        copy = Path(shutil.copy2(src, archive))
        require(digest(copy) == sha, "legacy backup archive mismatch")
        copy.chmod(0o600)


def baseline(action, paths, binding, expected):
    """Capture the independently attested installation, never adopt legacy .prev files."""
    root = paths[0].parent
    destination = root / ("nerv.baseline-" + binding["candidate_sha"])
    binding = dict(binding, kind="pre-deployment")
    if action == "prepare-baseline":
        require(not destination.exists() and not destination.is_symlink(), "baseline already exists")
        pins = [os.environ.get(key, "") for key in
                ("NERV_INSTALLED_CLI_SHA256", "NERV_INSTALLED_WEB_SHA256")]
        require(all(re.fullmatch("[0-9a-f]{64}", pin) for pin in pins),
                "supply independently approved installed CLI/web SHA256 values")
        require([digest(p) for p in paths] == pins, "installed pair differs from approved hashes")
        pair = installed(paths)
        require([pair[p.name]["sha256"] for p in paths] == pins, "installed pair changed")
        with tempfile.TemporaryDirectory(dir=root) as tmp:
            stage = Path(tmp) / "baseline"
            stage.mkdir(mode=0o700)
            copies = [Path(shutil.copy2(p, stage / (p.name + ".prev"))) for p in paths]
            verify(copies, pair)
            record = dict(binding, previous=pair, captured_at=datetime.now(timezone.utc).isoformat())
            receipt = stage / "nerv.prev.json"
            sha = save_record(receipt, record)
            require(hashlib.sha256(receipt.read_bytes()).hexdigest() == sha, "baseline receipt mismatch")
            verify(paths, pair)
            stage.rename(destination)
        print(f"baseline={destination} backup_manifest_sha256={sha}")
        return
    require(destination.is_dir() and not destination.is_symlink(), "missing or unsafe baseline")
    receipt = destination / "nerv.prev.json"
    require(receipt.is_file() and not receipt.is_symlink(), "missing or unsafe baseline receipt")
    raw = receipt.read_bytes()
    require(hashlib.sha256(raw).hexdigest() == expected, "baseline receipt digest mismatch")
    record = json.loads(raw)
    require(all(record[k] == v for k, v in binding.items()), "baseline binding mismatch")
    verify([destination / (p.name + ".prev") for p in paths], record["previous"])
    verify(paths, record["previous"])
    print(f"verified pre-deployment baseline {destination} for {binding['release_id']}")


def guard(action, binary, label, unit, release, candidate, expected):
    cli = Path(binary)
    require(cli.is_absolute() and cli.name == "nerv", "set absolute --bin-dir containing nerv")
    paths = [cli, cli.with_name("nerv-web")]
    backups = [p.with_suffix(".prev") for p in paths]
    target = service(paths[1], label, unit)
    if action == "service":
        print(f"verified {target} -> {paths[1]}")
        return
    require(release and re.fullmatch("[0-9a-f]{40}", candidate),
            "set NERV_RELEASE_ID and full NERV_CANDIDATE_SHA from deployment receipt")
    receipt = cli.with_name("nerv.prev.json")
    binding = dict(release_id=release, candidate_sha=candidate, service=target, binary=str(cli))
    if action in ("prepare-baseline", "check-baseline"):
        return baseline(action, paths, binding, expected)
    healthy = cli.with_name("nerv.last-healthy.json")
    if action == "backup":
        previous = None
        if healthy.exists() or healthy.is_symlink():
            require(healthy.is_file() and not healthy.is_symlink(), "unsafe previous deployment receipt")
            previous = json.loads(healthy.read_bytes())
            require(previous["service"] == target and previous["binary"] == str(cli)
                    and previous["status"] == "passed", "previous deployment receipt mismatch")
            require(previous["hashes"] == {p.name: digest(p) for p in paths},
                    "installed pair differs from last healthy deployment; inspect previous receipt")
        pair = installed(paths)
        replacements = {p.name: digest(p.with_suffix(".new")) for p in paths}
        record = dict(binding, previous=pair, replacements=replacements, previous_receipt=previous,
                      captured_at=datetime.now(timezone.utc).isoformat())
        preserve_legacy(backups, receipt)
        replace_pair(paths, backups, pair)
        verify(paths, pair)
        print(save_record(receipt, record))
        return
    require(action in ("check", "restore", "healthy"), "unknown guard operation")
    require(receipt.is_file() and not receipt.is_symlink(), "missing backup receipt nerv.prev.json")
    raw = receipt.read_bytes()
    require(expected and hashlib.sha256(raw).hexdigest() == expected,
            "check NERV_BACKUP_MANIFEST_SHA256 against deployment receipt; stale or changed backup receipt")
    record = json.loads(raw)
    require("kind" not in record, "expected deployment receipt, not a baseline")
    require(all(record[k] == v for k, v in binding.items()), "deployment or service receipt mismatch")
    pair = record["previous"]
    verify(backups, pair)
    for path in paths:
        allowed = {record["replacements"][path.name]}
        if action == "restore":  # A failed second rename may leave the old web binary.
            allowed.add(pair[path.name]["sha256"])
        require(digest(path) in allowed, "installed files differ from deployment receipt")
    if action == "healthy":
        save_record(healthy, dict(binding, status="passed", hashes=record["replacements"],
                                  backup_manifest_sha256=expected,
                                  checked_at=datetime.now(timezone.utc).isoformat()))
    if action == "restore":
        replace_pair(backups, paths, pair)
    print(f"{action}: verified {target} CLI/web {pair['nerv']['version']} for {release} {candidate}")


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["wrapper-pin"]:
            print(approved_wrapper_pin())
        else:
            guard(*sys.argv[1:])
    except ValueError as exc:
        sys.exit(f"recovery blocked: {exc}")
    except (OSError, subprocess.SubprocessError, KeyError, TypeError):
        sys.exit("recovery blocked: inspect binary permissions, version and backup receipt")
