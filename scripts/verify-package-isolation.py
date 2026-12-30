"""Build the minimal production host and shell from source only, then restart."""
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


def remove_wiring(path, declaration, replacement=""):
    source = path.read_text()
    if source.count(declaration) != 1:
        raise RuntimeError(f"unexpected composition in {path.name}")
    path.write_text(source.replace(declaration, replacement))


def build(root):
    def copy(rel):
        dst = root / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(ROOT / rel, dst)

    for doc in (ROOT / "docs").glob("*.md"):
        copy(doc.relative_to(ROOT))
    for name in ("go.mod", "go.sum", "docs/embed.go", "docs/guide-actions.json"):
        copy(name)
    for base in ("internal", "cmd/nerv-web"):
        for src in (ROOT / base).rglob("*.go"):
            rel = src.relative_to(ROOT)
            if (src.name.endswith("_test.go") or "testdata" in rel.parts or
                    rel.parts[:3] in {("internal","adapter","features"), ("internal","adapter","packages"), ("internal","adapter","plugins"),
                                      ("internal","adapter","documentapproval")} or
                    src.name == "catalog_builtin.go"):
                continue
            copy(rel)
    for name in ("gradlew", "settings.gradle.kts", "build.gradle.kts", "shell-ui/assemble-assets.mjs"):
        copy(UI / name)
    for folder in ("gradle", "shell-ui/src", "nerv-bridge/src", "ui-components/src"):
        for src in (ROOT / UI / folder).rglob("*"):
            if src.is_file() and src.name not in SPLIT | {"console.js", "console.css"} and "packages" not in src.parts:
                copy(src.relative_to(ROOT))
    ui = root / UI
    webapp = ui / "shell-ui/src/main/webapp"
    # Drop only the optional host registration. Other references must still fail to build.
    host = root / "cmd/nerv-web/main.go"
    if "documentapproval" in host.read_text():
        remove_wiring(host, '\t"github.com/sayaya1090/nerv/internal/adapter/documentapproval"\n')
        remove_wiring(host, '\tif *documents != "" {\n'
                           '\t\tpackages = append(packages, documentapproval.Package(svc.ListGenericStages))\n'
                           '\t}\n')
    assembler = ui / "shell-ui/assemble-assets.mjs"
    remove_wiring(assembler, 'import "./guide-actions.mjs";')
    if "assembleFeaturePackages" in assembler.read_text():
        remove_wiring(assembler, 'const pkgInfo = assembleFeaturePackages();',
                      'const pkgInfo = {count:0,totalCssBytes:0,totalJsBytes:0};')
    subprocess.run(["node", "shell-ui/assemble-assets.mjs", "--shell-only"], cwd=ui, check=True)
    subprocess.run(["./gradlew", "-PshellOnly", ":shell-ui:gwtCompile", "mergeI18n",
                    "--no-build-cache", "--rerun-tasks", "--no-daemon", "--console=plain"], cwd=ui, check=True,
                   env=dict(os.environ, JAVA_TOOL_OPTIONS=f"-Djava.io.tmpdir={root}"))
    console = root / "cmd/nerv-web/console"
    shutil.copytree(webapp, console, ignore=shutil.ignore_patterns("css", "js"))
    shutil.copytree(ui / "shell-ui/build/gwt/war/shell", console / "shell")
    shutil.copytree(ui / "build/i18n", console / "i18n")
    if (console / "packages").exists() or b"document-approval" in (console / "console.js").read_bytes():
        raise RuntimeError("optional assets leaked into shell")
    env = dict(os.environ, GOWORK="off", GOFLAGS="", GOCACHE=str(root / "go-cache"))
    subprocess.run(["go", "build", "-mod=readonly", "-tags=nerv_minimal", "-o", "nerv-web",
                    "./cmd/nerv-web"], cwd=root, env=env, check=True)


def smoke(root):
    token = secrets.token_hex(24)
    (root / "qa.toml").write_text('deployment_tier = "hybrid-zones"\n[workspaces.qa]\nname = "QA"\n')
    env = {k:v for k,v in os.environ.items() if not k.startswith(("NERV_", "MAGI_"))}
    env["NERV_WEB_TOKEN"] = token
    if os.getenv("NERV_CHROME_CHANNEL"):
        env["NERV_CHROME_CHANNEL"] = os.environ["NERV_CHROME_CHANNEL"]
    for restart in (False, True):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            addr = "127.0.0.1:" + str(sock.getsockname()[1])
        url = "http://" + addr

        def api(path, body=None, auth=True, expected=200):
            headers = {"Origin":url, "X-Nerv-Workspace":"qa", "Content-Type":"application/json"}
            if auth:
                headers["X-Nerv-Token"] = token
            req = urllib.request.Request(url + path, json.dumps(body).encode() if body else None, headers)
            try:
                res = urllib.request.urlopen(req, timeout=5)
            except urllib.error.HTTPError as error:
                res = error
            with res:
                if res.status != expected:
                    raise RuntimeError(f"{path} returned {res.status}, expected {expected}")
                if expected != 401:
                    return json.load(res)

        proc = subprocess.Popen(["./nerv-web", "-addr", addr, "-config", "qa.toml", "-state", "state",
                                 "-disable-delegates"], cwd=root, env=env, stdout=subprocess.DEVNULL)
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
            if api("/api/capabilities?zone=secure&workspace_id=qa")["features"] != []:
                raise RuntimeError("nonempty catalog")
            if not restart:
                api("/api/cases?zone=secure", {"goal":"QA durable case", "auto_investigate":False}, expected=201)
            if "QA durable case" not in json.dumps(api("/api/cases?zone=secure")):
                raise RuntimeError("missing case")
            subprocess.run(["node", "minimal-host.cjs", url], cwd=ROOT/UI/"test", env=env, check=True)
            print("PASS zero packages, 401, empty catalog, case and browser", "restart" if restart else "startup")
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        build(Path(tmp))
        smoke(Path(tmp))
