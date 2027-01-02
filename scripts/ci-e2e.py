"""Keep full release coverage and select only explicitly classified PR extras."""
import concurrent.futures
import contextlib
import fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import threading
import time

# Anything unlisted is required on every UI PR, including newly added checks.
EXTRAS = {
    "inbox-auto-merge-mobile-browser.cjs": {"inbox"},
    "work-viz-redesign-browser.cjs": {"work"},
    "companion-order-banner-layout-browser.cjs": {"seats"},
    "companion-order-all-screens-browser.cjs": {"seats", "work", "cost", "cases", "releases", "dashboard", "settings", "inbox"},
    "companion-edit-label-browser.cjs": {"seats", "settings"},
    "cost-grid-cold-start-browser.cjs": {"cost", "settings"},
    "cost-case-pagination-browser.cjs": {"cost", "cases"},
    "cost-active-companions-browser.cjs": {"cost", "seats"},
    "seat-display-name-browser.cjs": {"seats", "inbox", "cases", "releases"},
    "guide-spotlight-transition-browser.cjs": {"guide"},
    "case-stage-graph-browser.cjs": {"cases", "work"},
    "height-motion-all-screens-browser.cjs": {"motion", "releases", "seats", "settings", "cases", "work"},
}


def select(command, areas):
    selected = []
    for part in command.split("&&"):
        match = re.fullmatch(r"node ([A-Za-z0-9_.-]+\.cjs)", part.strip())
        if not match:
            return None  # Preserve npm semantics when the command format changes.
        name = match[1]
        if name not in EXTRAS or EXTRAS[name] & areas or name in areas:
            selected.append(name)
    return selected or None


# Runners on the same Mac share fixed test ports. Hold a script lock
# before claiming a browser slot so a duplicate never occupies a slot.
MAX_WORKERS = 5
LONG = {"e2e-uncovered-screens.cjs", "e2e-console-regressions.cjs",
        "semantic-palette-browser.cjs", "routine-run-history-browser.cjs", "work-navigation.cjs"}


@contextlib.contextmanager
def slot(directory, name):
    with (directory / name).open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        # Stop short suites repeatedly reclaiming a slot while an earlier
        # long suite is waiting. Only admission is serialized, never the test.
        with (directory / "admission").open("a") as admission:
            fcntl.flock(admission, fcntl.LOCK_EX)
            while True:
                for i in range(MAX_WORKERS):
                    with (directory / f"slot-{i}").open("a") as token:
                        try:
                            fcntl.flock(token, fcntl.LOCK_EX | fcntl.LOCK_NB)
                        except BlockingIOError:
                            continue
                        fcntl.flock(admission, fcntl.LOCK_UN)
                        yield
                        return
                time.sleep(0.05)


def run_suites(names, workers, directory):
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)

    output = threading.Lock()

    def run(name):
        with slot(directory, name), tempfile.TemporaryFile() as log:
            started = time.monotonic()
            result = subprocess.run(["node", name], stdout=log, stderr=subprocess.STDOUT)
            elapsed = time.monotonic() - started
            log.seek(0)
            with output:
                print(f"::group::{name} ({elapsed:.2f}s, exit {result.returncode})",
                  log.read().decode(errors="replace"), "::endgroup::", sep="\n", flush=True)
            return name, result.returncode

    with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as pool:
        ordered = sorted(names, key=lambda n: n not in LONG)
        failures = [name for name, code in pool.map(run, ordered) if code]
    if failures:
        raise SystemExit("Failed browser suites: " + ", ".join(failures))


if __name__ == "__main__":
    areas = set(os.environ.get("UI_AREAS", "").split())
    command = json.loads(Path("package.json").read_text())["scripts"]["test:e2e"]
    full = not areas or "all" in areas
    selected = select(command, set(EXTRAS) if full else areas)
    if not selected:
        subprocess.run(["npm", "run", "test:e2e"], check=True)
    else:
        workers = int(os.environ.get("NERV_E2E_WORKERS", MAX_WORKERS))
        if not 1 <= workers <= MAX_WORKERS:
            raise SystemExit("NERV_E2E_WORKERS must be in 1..5")
        print(f"Running {len(selected)} browser suites with {workers} workers", flush=True)
        run_suites(selected, workers, Path.home() / ".cache/nerv-ci/browser-locks")
