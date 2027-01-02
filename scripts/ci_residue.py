from fnmatch import fnmatchcase

UI = "clients/web/ui/"


def residue_mode(paths):
    full = (
        "sdk/*",
        "cmd/nerv-plugin/*",
        "examples/ext-org-coupling/*",
        "examples/ext-org-analysis/*",
        "scripts/testdata/org-coupling/*",
        "scripts/verify-org-coupling.sh",
        "scripts/check-coupling-absent.py",
        "internal/app/testdata/analysis/*",
        "internal/app/connectors.go",
        "internal/app/feature*",
        "internal/app/package*",
        "internal/adapter/pluginruntime/*",
        ".github/workflows/ci.yml",
        "go.mod",
        "go.sum",
        "cmd/nerv-web/*",
        "internal/adapter/features/*",
        "internal/adapter/web/route*",
        "internal/adapter/web/server*",
        "internal/adapter/web/capabilit*",
        "internal/adapter/web/*plugin*",
        "internal/adapter/web/org_*",
        "internal/app/org_*",
        "internal/app/*capabilit*",
        "internal/app/*plugin*",
        "internal/core/capability/*",
        "internal/core/workspace/*",
        "internal/adapter/engine/bootstrap.go",
        "internal/port/feature*",
        "internal/port/*plugin*",
        "internal/port/package*",
        "internal/port/port.go",
        "internal/adapter/web/feature*",
        "internal/adapter/web/external_package*",
        "internal/adapter/web/package*",
        "internal/adapter/web/workspaces*",
        "internal/app/service.go",
        "clients/web/ui/shell-ui/*",
        "clients/web/ui/nerv-bridge/*",
        "clients/web/ui/ui-components/*",
        "clients/web/ui/settings-ui/*",
        "clients/web/ui/demo/*",
        "clients/web/ui/*.gradle.kts",
        "clients/web/ui/test/*plugin*",
        "clients/web/ui/test/*package*",
        "clients/web/ui/test/ci-*",
        "scripts/verify-package-isolation.py",
        "scripts/*residue*",
        "scripts/*org-analysis*",
        ".github/workflows/*residue*",
        ".github/actions/*plugin*",
        "scripts/ci-*.py", "scripts/ci_*.py", "plugins/org-*/*", "scripts/verify-plugin-residue.sh", "scripts/test-ci-staging.py", "scripts/ci-restore-checkout.sh", ".github/workflows/ci-*.yml",
    )
    mode = "none"
    for path in paths:
        if path.startswith("sdk/agentruntime/"):
            continue
        if path.startswith((UI + "seats-ui/", UI + "cost-ui/", UI + "cases-ui/", UI + "test/org-")) or path == UI + "test/plugin-residue-shell.cjs":
            mode = "shell"
        elif not path.isascii() or "\n" in path or any(fnmatchcase(path, key) for key in full):
            return "full"
    return mode if paths else "full"
