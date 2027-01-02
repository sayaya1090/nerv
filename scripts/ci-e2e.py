"""Keep full release coverage and select only explicitly classified PR extras."""
import json
import os
from pathlib import Path
import re
import subprocess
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


if __name__ == "__main__":
    areas = set(os.environ.get("UI_AREAS", "").split())
    command = json.loads(Path("package.json").read_text())["scripts"]["test:e2e"]
    selected = select(command, areas)
    if not areas or "all" in areas or not selected:
        subprocess.run(["npm", "run", "test:e2e"], check=True)
    else:
        print("UI areas:", sorted(areas), flush=True)
        for name in selected:
            started = time.monotonic()
            print("Running", name, flush=True)
            try:
                subprocess.run(["node", name], check=True)
            finally:
                print(f"{name} {time.monotonic() - started:.2f}s", flush=True)
