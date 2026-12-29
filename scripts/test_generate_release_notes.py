#!/usr/bin/env python3
"""Unit tests for scripts/generate-release-notes.py commit classification."""

from __future__ import annotations

import importlib.util
import pathlib
import unittest

SCRIPT_PATH = pathlib.Path(__file__).resolve().parent / "generate-release-notes.py"
SPEC = importlib.util.spec_from_file_location("generate_release_notes", SCRIPT_PATH)
assert SPEC is not None and SPEC.loader is not None
MOD = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MOD)


class ReleaseNotesClassificationTest(unittest.TestCase):
    def test_nerv_case_prefix_feat_ui_fix_maint(self) -> None:
        cases = [
            ("nerv(CASE-NERV-490): [feat/cases-releases] 케이스에 대상 릴리즈 자동 편입 (#491)", "feat"),
            ("[CASE-NERV-482] [UX/motion] 화면 이동 시 즉시 비우기 전환 애니메이션 도입 (#483)", "ui"),
            ("nerv(CASE-NERV-477): [UX/motion] 콘솔 비주얼 폴리싱 및 마이크로 애니메이션 보강 (#479)", "ui"),
            ("nerv(CASE-NERV-476): [UX/safety] 실수 방지 안전장치 일괄 도입 (#480)", "ui"),
            ("nerv(CASE-NERV-478): [UX/keyboard] 커맨드 팔레트(⌘K) 및 독 메시지 히스토리 (#481)", "ui"),
            ("nerv(CASE-NERV-352): [UI] 프로비저닝 위자드 시퀀셜·포크 단계 분리 (#357)", "ui"),
            ("nerv(CASE-302): [릴리즈 v0.10.73] 마일스톤 console-build 실패 수정 — console-smoke (#488)", "fix"),
            ("nerv(CASE-NERV-454): [bug] Cluster upgrade reports up-to-date even with older build (#457)", "fix"),
            ("nerv(CASE-NERV-456): [bug/scheduler] 워크스페이스 모드 자율 루틴 버튼 미표시 수정 (#460)", "fix"),
            ("nerv(CASE-NERV-437): [question/bug] 클러스터 업그레이드 피어 자동 적용 경로 미연결 (#442)", "fix"),
            ("nerv(CASE-NERV-466): [refactor/css] 거대 shell-ui CSS 모듈 컴포넌트별 분할 (#470)", "maint"),
            ("[CASE-NERV-432] [docs] 최근 UX/IA 개편 문서 일괄 현행화 (#435)", "maint"),
            ("nerv(CASE-STALE-F999E503): 상위 정본 변경에 따른 산출물 재검증: docs/web-ui@v7 (#492)", "maint"),
        ]
        for subject, expected in cases:
            with self.subTest(subject=subject):
                self.assertEqual(MOD.classify_commit(subject), expected)

    def test_release_metadata(self) -> None:
        sha = "a" * 40
        self.assertEqual(MOD.range_marker("prod/1.0", sha), f"<!-- release-range:v1 base=prod/1.0 head={sha} -->")
        for base, head in [("v1", sha[:8]), ("v1 -->", sha), ("a..b", sha)]:
            with self.assertRaises(ValueError):
                MOD.range_marker(base, head)

    def test_conventional_commits_still_classified(self) -> None:
        cases = [
            ("feat(releases): add auto-merge progress dialog (#459)", "feat"),
            ("fix(web): allow workspace operator to save release options (#503)", "fix"),
            ("ux(shell): slim top toolbar chrome (#465)", "ui"),
            ("chore(ci): update workflow cache key (#410)", "maint"),
        ]
        for subject, expected in cases:
            with self.subTest(subject=subject):
                self.assertEqual(MOD.classify_commit(subject), expected)

    def test_categorize_populates_expected_sections(self) -> None:
        commits = [
            ("1111111111111111", "nerv(CASE-NERV-490): [feat/cases-releases] 자동 편입 (#491)"),
            ("2222222222222222", "nerv(CASE-302): [릴리즈 v0.10.73] 마일스톤 실패 수정 (#488)"),
            ("3333333333333333", "[CASE-NERV-482] [UX/motion] 전환 애니메이션 (#483)"),
            ("4444444444444444", "nerv(CASE-NERV-466): [refactor/css] CSS 분할 (#470)"),
        ]
        buckets = MOD.categorize(commits, "sayaya1090/nerv")
        self.assertEqual(len(buckets["feat"]), 1)
        self.assertEqual(len(buckets["fix"]), 1)
        self.assertEqual(len(buckets["ui"]), 1)
        self.assertEqual(len(buckets["maint"]), 1)


if __name__ == "__main__":
    unittest.main()
