"""Back-merge reuse must fail closed when evidence is incomplete."""
import datetime as dt
import unittest
from unittest.mock import patch
import ci_staging as ci


class TestStaging(unittest.TestCase):
    def setUp(self):
        self.now = dt.datetime.now(dt.timezone.utc)
        self.head = dict(repo={"full_name": "org/repo"}, ref="release/v1.2.3", sha="head")
        self.base = dict(repo={"full_name": "org/repo"}, ref="main", sha="base")
        self.git = {"HEAD^1": "base\nhead", "HEAD^{tree}": "same", "head^{tree}": "same"}
        self.run = dict(id=123, head_sha="head", event="workflow_dispatch",
                        head_branch=self.head["ref"], path=".github/workflows/ci.yml",
                        head_repository={"full_name": "org/repo"}, status="completed",
                        conclusion="success", run_attempt=1, created_at=self.now.isoformat())
        self.release = dict(tag_name="v1.2.3", draft=False, prerelease=False, published_at="today")
        self.tag = dict(sha="head")
        self.jobs = [dict(name=n, run_id=123, head_sha="head", conclusion="success",
                          labels=["self-hosted", "nerv-local"])
                     for n in sorted(ci.REQUIRED | {"staging-mac"})]

    def api(self, path):
        return {"releases/tags/v1.2.3": self.release, "commits/v1.2.3": self.tag,
                "actions/workflows/ci.yml/runs": {"workflow_runs": [self.run]},
                "actions/runs/123/attempts/1/jobs": {"jobs": self.jobs}}[path.split("?")[0]]

    def verify(self, env="mac"):
        return ci.proof(dict(head=self.head, base=self.base), "org/repo", self.api,
                        lambda _, key, *rest: self.git[key], self.now, lambda: env)

    def test_bindings(self):
        self.assertEqual(self.verify(), 123)
        for obj, key, other in [
                (self.head, "repo", {"full_name": "fork/repo"}), (self.base, "ref", "dev"),
                (self.git, "HEAD^1", "old\nhead"), (self.git, "HEAD^{tree}", "changed"),
                (self.tag, "sha", "other"), (self.release, "draft", True),
                (self.run, "conclusion", "failure"), (self.run, "head_sha", "other"),
                (self.run, "event", "pull_request"), (self.run, "run_attempt", 2),
                (self.run, "created_at", (self.now - dt.timedelta(days=2)).isoformat()),
                (self.jobs[0], "labels", []), (self.jobs[0], "run_id", 456)]:
            with self.subTest(key=key), patch.dict(obj, {key: other}):
                self.assertIsNone(self.verify())

    def test_jobs(self):
        for job in self.jobs:
            for state in ["skipped", "cancelled", "failure"]:
                with patch.dict(job, conclusion=state):
                    self.assertIsNone(self.verify())
        self.assertIsNone(self.verify("linux"))
        self.jobs.pop()
        self.assertIsNone(self.verify())

    def test_package_coverage(self):
        self.assertEqual(ci.uncovered("./internal/app ./internal/app/sub ./cmd/nerv ./sdk ./internal/app2"),
                         "./sdk ./internal/app2")
        self.assertEqual(ci.uncovered("./internal/adapter/web"), "")
        root = ci.Path.cwd()
        with patch.object(ci, "run", return_value=f"{root}/internal/core\n{root}/sdk/plugin"):
            self.assertEqual(ci.uncovered("./..."), "./sdk/plugin")


if __name__ == "__main__":
    unittest.main()
