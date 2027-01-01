"""Build isolated production hosts from source and verify the resulting binaries."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
UI = Path("clients/web/ui")
SPLIT = {
    "20b-settings-capabilities-model.js", "20c-settings-capabilities-view.js",
    "24b-onboarding-capabilities-model.js", "30-releases.css", "23-work.css",
    "32-cases-detail-and-projects.css", "35-cases-and-issues.css",
    "20-settings-core.css", "50-workspace-projects.css", "55-setup-provisioning.css",
}


DOCUMENT = "document-approval"
MODULES = ("repo", "connector", "releases", "stages")
ALL = MODULES + (DOCUMENT,)


def source_bundle(name):
    folder = Path("internal/adapter/documentapproval") if name == DOCUMENT else UI / "packages" / name
    return (ROOT / folder / "bundle.mjs").read_bytes()


def variants():
    yield ()
    for name in ALL:
        yield (name,)
    yield ("repo", "stages")
    for name in ALL:
        yield tuple(i for i in ALL if i != name)
    yield ALL


def copy(root, rel):
    dst = root / rel
    dst.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(ROOT / rel, dst)


def shell(root):
    for name in ("gradlew", "settings.gradle.kts", "build.gradle.kts", "shell-ui/assemble-assets.mjs"):
        copy(root, UI / name)
    for folder in ("gradle", "shell-ui/src", "nerv-bridge/src", "ui-components/src"):
        for src in (ROOT / UI / folder).rglob("*"):
            if src.is_file() and src.name not in SPLIT | {"console.js", "console.css"} and "packages" not in src.parts:
                copy(root, src.relative_to(ROOT))
    ui = root / UI
    subprocess.run(["./gradlew", "-PshellOnly", ":shell-ui:gwtCompile", "mergeI18n",
                    "--no-build-cache", "--rerun-tasks", "--no-daemon", "--console=plain"], cwd=ui, check=True,
                   env=dict(os.environ, JAVA_TOOL_OPTIONS=f"-Djava.io.tmpdir={root}"))


def build(root, shared, selected):
    for doc in (ROOT / "docs").glob("*.md"):
        copy(root, doc.relative_to(ROOT))
    for name in ("go.mod", "go.sum", "docs/embed.go", "docs/guide-actions.json"):
        copy(root, name)
    excluded = set()
    if not selected:
        excluded.update(("internal/adapter/features", "cmd/nerv/catalog_builtin.go",
                         "cmd/nerv-web/catalog_builtin.go"))
    if DOCUMENT in selected:
        copy(root, "internal/adapter/documentapproval/bundle.mjs")
    else:
        excluded.update(("internal/adapter/documentapproval", "cmd/nerv-web/catalog_document.go"))
    if selected:
        copy(root, UI / "packages/embed.go")
    for name in MODULES:
        if name in selected:
            copy(root, UI / f"packages/embed_{name}.go")
            copy(root, UI / f"packages/{name}/bundle.mjs")
        else:
            folder = "repository" if name == "repo" else name
            excluded.update((f"internal/adapter/features/{folder}",
                             f"internal/adapter/features/assemble_{name}.go"))
    # The delegate imports AgentRuntime even in minimal builds. Include its
    # go:embed inputs without installing any operator runtime or credentials.
    shutil.copytree(ROOT / "sdk/agentruntime/bundled", root / "sdk/agentruntime/bundled")
    for base in ("internal", "cmd/nerv-web", "cmd/nerv", "sdk/organalysis", "sdk/agentruntime",
                 "sdk/pluginmanifest", "sdk/pluginbundle"):
        for src in (ROOT / base).rglob("*.go"):
            rel = src.relative_to(ROOT)
            if (src.name.endswith("_test.go") or "testdata" in rel.parts or
                    any(rel.is_relative_to(path) for path in excluded)):
                continue
            copy(root, rel)

    ui = root / UI
    compiled = shared / UI
    shutil.copytree(compiled / "shell-ui/src/main/webapp", ui / "shell-ui/src/main/webapp")
    copy(root, UI / "shell-ui/assemble-assets.mjs")
    subprocess.run(["node", "shell-ui/assemble-assets.mjs", "--shell-only"], cwd=ui, check=True)
    webapp = ui / "shell-ui/src/main/webapp"
    console = root / "cmd/nerv-web/console"
    shutil.copytree(webapp, console, ignore=shutil.ignore_patterns("css", "js"))
    shutil.copytree(compiled / "shell-ui/build/gwt/war/shell", console / "shell")
    shutil.copytree(compiled / "build/i18n", console / "i18n")
    assets = console / "packages"
    expected = set(selected) & set(MODULES)
    manifest = json.loads((assets / "manifest.json").read_text()) if assets.exists() else {}
    if ({f.parent.name for f in assets.rglob("bundle.mjs")} != expected or
            set(manifest.get("packages", {})) != expected or
            (assets.exists() and manifest["contract_version"] != 1) or
            b"document-approval" in (console / "console.js").read_bytes()):
        raise RuntimeError("unexpected package assets")
    for name in expected:
        data = (assets / name / "bundle.mjs").read_bytes()
        entry = manifest["packages"][name]
        if (data != source_bundle(name) or
                entry["esm_hash"] != hashlib.sha256(data).hexdigest()[:12] or
                entry["esm_bytes"] != len(data)):
            raise RuntimeError(f"bad bundle: {name}")
    env = dict(os.environ, GOWORK="off", GOFLAGS="", GOCACHE=str(shared / "go-cache"))
    flags = [] if selected else ["-tags=nerv_minimal"]
    for binary in ("nerv", "nerv-web"):
        subprocess.run(["go", "build", "-mod=readonly", "-trimpath", *flags, "-o", binary,
                        "./cmd/" + binary], cwd=root, env=env, check=True)
    # Check the executable itself, including dependencies and static copies
    # that an inactive route could otherwise conceal.
    executable = (root / "nerv-web").read_bytes()
    for name in ALL:
        if (source_bundle(name) in executable) != (name in selected):
            raise RuntimeError(f"unexpected embedded bundle membership: {name}")
    if selected == ("repo",):
        (ui / "packages/repo/bundle.mjs").unlink()
        bad = subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "./cmd/nerv-web"],
                             cwd=root, env=env, capture_output=True, text=True)
        if not bad.returncode or "repo/bundle.mjs: no matching files found" not in bad.stderr:
            raise RuntimeError("missing bundle was not rejected as expected: " + bad.stderr)
        print("PASS incomplete package rejected", bad.stderr.strip())


def check_packages(api, selected, restart):
    management = "/api/package-management?zone=secure"

    def act(name, action, ws="", expected=200):
        path = management + ("&workspace_id=" + ws if ws else "")
        revision = api(path, ws=ws)["revision"]
        return api(path, {"id": name, "action": action, "expected_revision": revision},
                   ws=ws, expected=expected)

    def access(name, allowed=False, ws="qa", zone="secure"):
        prefix = f"/api/packages/{name}/"
        query = f"?zone={zone}&workspace_id={ws}"
        code = 200 if allowed else 403
        data = api(prefix + "read" + query, ws=ws, expected=code)
        bundle = api(prefix + "bundle.js" + query, ws=ws, expected=code, raw=True)
        if allowed:
            if data["workspace_id"] != ws or bundle != source_bundle(name):
                raise RuntimeError("wrong workspace or served bundle: " + name)

    for name in ALL:
        access(name)
    if not selected:
        return
    catalog = api(management, ws="")
    if catalog["contract_version"] != 1 or sorted(p["id"] for p in catalog["packages"]) != sorted(selected):
        raise RuntimeError(f"unexpected package catalog: {catalog}")
    active = []
    for name in selected:
        if not restart:
            act(name, "allow")
            act(name, "install")
        access(name)
        if name == "stages" and "repo" not in selected:
            error = act(name, "enable", "qa", 409)
            if "dependency_blocked" not in str(error):
                raise RuntimeError(error)
            access(name)
            continue
        act(name, "enable", "qa")
        active.append(name)
        access(name, True)
        access(name, ws="other")
        access(name, zone="open")
    for name in reversed(active):
        act(name, "disable", "qa")
        access(name)


def host_hashes(root):
    console = root / "cmd/nerv-web/console"
    digest = hashlib.sha256()
    for asset in sorted(console.rglob("*")):
        if asset.is_file():
            digest.update(asset.relative_to(console).as_posix().encode() + b"\0")
            digest.update(hashlib.sha256(asset.read_bytes()).digest())
    return {"host": hashlib.sha256((root / "nerv-web").read_bytes()).hexdigest(),
            "shell": digest.hexdigest()}


def smoke(root, selected):
    if not selected:
        baseline = host_hashes(root)
        candidate = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
        print("EXTERNAL candidate", candidate, "before", baseline, flush=True)
        subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-o", root / "nerv-plugin",
                        "./cmd/nerv-plugin"], cwd=ROOT, check=True)
        (root / "pins.json").write_text("[]")
        projects = Path(tempfile.mkdtemp(prefix="sdk-projects-", dir=root.parent))
    token = secrets.token_hex(24)
    (root / "qa.toml").write_text(f"""deployment_tier = "hybrid-zones"
[repos.fixture]
path = {json.dumps(str(root))}
[workspaces.qa]
name = "QA"
repositories = ["fixture"]
[workspaces.other]
name = "Other"
""")
    env = {k: v for k, v in os.environ.items() if not k.startswith(("NERV_", "MAGI_"))}
    env["NERV_WEB_TOKEN"] = token
    if os.getenv("NERV_CHROME_CHANNEL"):
        env["NERV_CHROME_CHANNEL"] = os.environ["NERV_CHROME_CHANNEL"]
    phases = ["startup", "restart"]
    if selected == ALL:
        phases = ["legacy", *phases, "restore"]
    for phase in phases:
        managed = selected and phase in ("startup", "restart")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            addr = "127.0.0.1:" + str(sock.getsockname()[1])
        url = "http://" + addr

        def api(path, body=None, auth=True, expected=200, ws="qa", raw=False):
            headers = {"Origin": url, "Content-Type": "application/json"}
            if ws:
                headers["X-Nerv-Workspace"] = ws
            if auth:
                headers["X-Nerv-Token"] = token
            req = urllib.request.Request(url + path, json.dumps(body).encode() if body else None, headers)
            try:
                res = urllib.request.urlopen(req, timeout=5)
            except urllib.error.HTTPError as error:
                res = error
            with res:
                if res.status != expected:
                    raise RuntimeError(f"{path} returned {res.status}, expected {expected}: {res.read(200)!r}")
                if raw:
                    return res.read()
                if expected != 401:
                    return json.load(res)

        command = ["./nerv-web", "-addr", addr, "-config", "qa.toml", "-state", "state",
                   "-disable-delegates"]
        if not selected:
            command.extend(["-external-plugins", str(root / "pins.json")])
        if managed:
            command.append("-manage-packages")
        proc = subprocess.Popen(command, cwd=root, env=env, stdout=subprocess.DEVNULL)
        try:
            for _ in range(100):
                if proc.poll() is not None:
                    raise RuntimeError("host exited during startup")
                try:
                    api("/api/menus", auth=False, expected=401)
                    break
                except urllib.error.URLError:
                    time.sleep(.1)
            else:
                raise RuntimeError("host not ready")
            if not selected and api("/api/capabilities?zone=secure&workspace_id=qa")["features"] != []:
                raise RuntimeError("nonempty catalog")
            menus = api("/api/menus?zone=secure")["menus"]
            releases = any(m["id"] == "releases" or m["path"].startswith("/releases") for m in menus)
            if (not any(m["id"] == "cases" for m in menus) or
                    any(m["path"].startswith("/plugins/") for m in menus) or
                    releases != (phase == "legacy")):
                raise RuntimeError(f"unexpected navigation during {phase}: {menus}")
            if phase == phases[0]:
                api("/api/cases?zone=secure", {"goal": "QA durable case", "auto_investigate": False}, expected=201)
            if "QA durable case" not in json.dumps(api("/api/cases?zone=secure")):
                raise RuntimeError("missing case")
            subprocess.run(["node", "minimal-host.cjs", url], cwd=ROOT / UI / "test", env=env, check=True)
            check_packages(api, selected if managed else (), phase == "restart")
            print("PASS 401, case and browser", phase, flush=True)
            if not selected:
                subprocess.run(["node", "external-lifecycle.cjs", url, str(root), phase, str(projects)],
                               cwd=ROOT / UI / "test", env=env, check=True, timeout=240)
                if "QA durable case" not in json.dumps(api("/api/cases?zone=secure")):
                    raise RuntimeError("plugin lifecycle disturbed core case")
                after = host_hashes(root)
                if after != baseline:
                    raise RuntimeError(f"host or shell changed during {phase}: {after}")
                print("PASS unchanged host and shell", phase, after, flush=True)
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def regressions():
    tests = {"TestSoftwareModules", "TestHostPackageModes", "TestHostPackageMenus",
             "TestHostPackageComposition", "TestHexagonalLayering", "TestCapabilityBuiltinLifecycle",
             "TestOnboardingV1Managed", "TestOnboardingV1", "TestWorkerIsolation",
             "TestExternalPlugin", "TestExternalCatalog"}
    result = subprocess.run(["go", "test", "-json", "-count=1", "./cmd/nerv-web", "./internal/arch",
                             "./internal/adapter/features", "./internal/adapter/web", "./internal/adapter/pluginruntime",
                             "-run", "^(" + "|".join(sorted(tests)) + ")$"],
                            cwd=ROOT, env=dict(os.environ, NERV_PLUGIN_BROWSER="1"), capture_output=True, text=True)
    passed = set()
    for line in result.stdout.splitlines():
        event = json.loads(line)
        if event["Action"] == "pass":
            passed.add(event.get("Test"))
        if event["Action"] == "output":
            print(event["Output"], end="")
    if result.stderr:
        print(result.stderr)
    result.check_returncode()
    if tests - passed:
        raise RuntimeError(f"missing regression tests: {tests - passed}")

    with (ROOT / UI / "shell-ui/src/main/webapp/js/24-setup-wizard-model.js").open() as model:
        subprocess.run(["node", "docs/onboarding/check-examples.cjs"], cwd=ROOT, stdin=model, check=True)
    subprocess.run(["node", "docs/onboarding/check-package.mjs"], cwd=ROOT, check=True)
    browser = subprocess.run(["node", "--test", "--test-reporter=tap", "optional-feature-packages.test.cjs"],
                             cwd=ROOT / UI / "test", stdout=subprocess.PIPE, text=True)
    print(browser.stdout)
    browser.check_returncode()
    lines = browser.stdout.splitlines()
    if "# skipped 0" not in lines or sum(line.startswith("ok ") for line in lines) < 2:
        raise RuntimeError("required package browser coverage missing")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--matrix", action="store_true")
    args = parser.parse_args()
    if args.matrix:
        regressions()
    with tempfile.TemporaryDirectory() as tmp:
        shared = Path(tmp)
        shell(shared)
        builds = list(variants()) if args.matrix else [()]
        for selected in builds:
            print("BUILD", selected, flush=True)
            with tempfile.TemporaryDirectory(dir=tmp) as directory:
                root = Path(directory)
                build(root, shared, selected)
                smoke(root, selected)
        print(f"PASS {len(builds)} isolated CLI/web builds")
