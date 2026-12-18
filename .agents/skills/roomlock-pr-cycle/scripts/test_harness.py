#!/usr/bin/env python3
"""Unit tests for precheck.py and post_review.py in the Antigravity harness."""

from __future__ import annotations

import os
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPTS_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS_DIR))

import post_review  # noqa: E402
import precheck  # noqa: E402


class TestPostReviewEnvFallback(unittest.TestCase):
    def test_loads_env_file_and_key_file(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            key_path = Path(tmp) / "reviewer.pem"
            key_path.write_text("DUMMY-KEY-BODY-FOR-ENV-FILE-TEST\n", encoding="utf-8")
            os.chmod(key_path, 0o600)

            env_path = Path(tmp) / "reviewer.env"
            env_path.write_text(
                "\n".join(
                    [
                        "# comment",
                        "export ROOMLOCK_REVIEWER_APP_ID='123456'",
                        f'ROOMLOCK_REVIEWER_PRIVATE_KEY_FILE="{key_path}"',
                        "ROOMLOCK_REVIEWER_INSTALLATION_ID=999",
                    ]
                )
                + "\n",
                encoding="utf-8",
            )
            os.chmod(env_path, 0o600)

            app_id, key, inst_id = post_review.load_credentials(env={}, env_file=str(env_path))
            self.assertEqual(app_id, "123456")
            self.assertEqual(key, "DUMMY-KEY-BODY-FOR-ENV-FILE-TEST")
            self.assertEqual(inst_id, "999")

    def test_env_vars_override_env_file(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            env_path = Path(tmp) / "reviewer.env"
            env_path.write_text("ROOMLOCK_REVIEWER_APP_ID=111\nROOMLOCK_REVIEWER_PRIVATE_KEY=file-key\n", encoding="utf-8")
            os.chmod(env_path, 0o600)

            app_id, key, _ = post_review.load_credentials(
                env={"ROOMLOCK_REVIEWER_APP_ID": "222", "ROOMLOCK_REVIEWER_PRIVATE_KEY": "env-key"},
                env_file=str(env_path),
            )
            self.assertEqual(app_id, "222")
            self.assertEqual(key, "env-key")

    def test_rejects_world_readable_env_file(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            env_path = Path(tmp) / "reviewer.env"
            env_path.write_text("ROOMLOCK_REVIEWER_APP_ID=111\n", encoding="utf-8")
            os.chmod(env_path, 0o644)

            with self.assertRaises(RuntimeError) as ctx:
                post_review.load_credentials(env={}, env_file=str(env_path))
            self.assertIn("chmod 600", str(ctx.exception))


class TestPrecheckClassificationAndLogic(unittest.TestCase):
    def test_classify_pr_kinds(self) -> None:
        self.assertEqual(
            precheck.classify_pr(["docs/specs/009-room-holds.md", "docs/specs/BACKLOG.md"], "docs(009): spec room holds"),
            "spec",
        )
        self.assertEqual(
            precheck.classify_pr(["docs/specs/008-accounts-and-auth.md", "docs/specs/BACKLOG.md"], "docs(008): mark spec 008 Approved"),
            "close_out",
        )
        self.assertEqual(
            precheck.classify_pr(["docs/specs/008-accounts-and-auth.md", "docs/specs/BACKLOG.md"], "docs(008): mark spec 008 Done with the Outcome"),
            "close_out",
        )
        self.assertEqual(
            precheck.classify_pr([".agents/skills/roomlock-pr-cycle/SKILL.md"], "chore(agents): update harness"),
            "docs_only",
        )
        self.assertEqual(
            precheck.classify_pr(["api/internal/httpapi/auth.go", "docs/review-log.md"], "feat(008): auth endpoints"),
            "code",
        )

    def test_review_log_only_followup_commit_does_not_retrigger(self) -> None:
        pr = {
            "number": 74,
            "title": "feat(008): auth endpoints (spec 008, PR 2)",
            "body": "Implements 008 R1-R10",
            "headRefName": "claude/project-thread-s05pu3",
            "headRefOid": "dd013d6d28872f449cf488c7166ae67ac0033af6",
            "files": [{"path": "api/internal/httpapi/auth.go"}, {"path": "docs/review-log.md"}],
            "statusCheckRollup": [{"name": "CI ok", "status": "COMPLETED", "conclusion": "SUCCESS"}],
            "reviews": [
                {"body": "Clean review\n<!-- agy-code-review: 7bbd60af4d5da52f0c8c4a958c7f6439d0dda367 -->"},
                {"body": "Clean security\n<!-- agy-security-review: 7bbd60af4d5da52f0c8c4a958c7f6439d0dda367 -->"},
            ],
            "comments": [],
            "commits": [],
        }
        action, blocked = precheck.evaluate_state(
            open_prs=[pr],
            specs=[],
            milestones=[],
            issues=[],
            compare_files_fn=lambda _n, _a, _b: {"docs/review-log.md"},
            creds_ok=True,
            creds_reason=None,
        )
        self.assertIsNone(action)
        self.assertEqual(blocked, [])

    def test_risky_code_pr_triggers_both_code_and_security_review(self) -> None:
        pr = {
            "number": 75,
            "title": "feat(008): promote CLI (spec 008, PR 3)",
            "body": "Closes #71",
            "headRefName": "claude/project-thread-s05pu3",
            "headRefOid": "1111111111111111111111111111111111111111",
            "files": [{"path": "api/cmd/promote/main.go"}],
            "statusCheckRollup": [{"name": "CI ok", "status": "COMPLETED", "conclusion": "SUCCESS"}],
            "reviews": [],
            "comments": [],
            "commits": [],
        }
        action, blocked = precheck.evaluate_state(
            open_prs=[pr],
            specs=[],
            milestones=[],
            issues=[],
            compare_files_fn=lambda _n, _a, _b: None,
            creds_ok=True,
            creds_reason=None,
        )
        self.assertIsNotNone(action)
        self.assertEqual(action["action"], "review_pr")
        self.assertEqual(action["missing_reviews"], ["code", "security"])
        self.assertEqual(blocked, [])

    def test_spec_011_code_pr_requires_security_review(self) -> None:
        pr = {
            "number": 97,
            "title": "feat(011): session relay and account pages (spec 011, PR 1)",
            "body": "Implements 011 R1-R7",
            "headRefName": "claude/project-thread-d7e750",
            "headRefOid": "96b32063ed72b0433c750c59f29718040181dbe8",
            "files": [{"path": "web/src/lib/api/session.ts"}],
            "statusCheckRollup": [{"name": "CI ok", "status": "COMPLETED", "conclusion": "SUCCESS"}],
            "reviews": [
                {"body": "Clean code review\n<!-- agy-code-review: 96b32063ed72b0433c750c59f29718040181dbe8 -->"},
            ],
            "comments": [],
            "commits": [],
        }
        action, blocked = precheck.evaluate_state(
            open_prs=[pr],
            specs=[],
            milestones=[],
            issues=[],
            compare_files_fn=lambda _n, _a, _b: None,
            creds_ok=True,
            creds_reason=None,
        )
        self.assertIsNotNone(action)
        self.assertEqual(action["action"], "review_pr")
        self.assertEqual(action["missing_reviews"], ["security"])
        self.assertEqual(blocked, [])

    def test_code_review_caps_at_two_rounds(self) -> None:
        pr = {
            "number": 76,
            "title": "feat(003): search tweaks",
            "body": "",
            "headRefName": "claude/search",
            "headRefOid": "3333333333333333333333333333333333333333",
            "files": [{"path": "api/internal/search/query.go"}],
            "statusCheckRollup": [{"name": "CI ok", "status": "COMPLETED", "conclusion": "SUCCESS"}],
            "reviews": [
                {"body": "Round 1\n<!-- agy-code-review: 1111111111111111111111111111111111111111 -->"},
                {"body": "Round 2\n<!-- agy-code-review: 2222222222222222222222222222222222222222 -->"},
            ],
            "comments": [],
            "commits": [],
        }
        action, _ = precheck.evaluate_state(
            open_prs=[pr],
            specs=[],
            milestones=[],
            issues=[],
            compare_files_fn=lambda _n, _a, _b: {"api/internal/search/query.go"},
            creds_ok=True,
            creds_reason=None,
        )
        self.assertIsNone(action)

    def test_missing_creds_blocks_review_without_returning_actionable(self) -> None:
        pr = {
            "number": 75,
            "title": "feat(008): promote CLI",
            "body": "",
            "headRefName": "claude/project-thread-s05pu3",
            "headRefOid": "1111111111111111111111111111111111111111",
            "files": [{"path": "api/cmd/promote/main.go"}],
            "statusCheckRollup": [{"name": "CI ok", "status": "COMPLETED", "conclusion": "SUCCESS"}],
            "reviews": [],
            "comments": [],
            "commits": [],
        }
        action, blocked = precheck.evaluate_state(
            open_prs=[pr],
            specs=[],
            milestones=[],
            issues=[],
            compare_files_fn=lambda _n, _a, _b: None,
            creds_ok=False,
            creds_reason="ROOMLOCK_REVIEWER_APP_ID missing",
        )
        self.assertIsNone(action)
        self.assertEqual(len(blocked), 1)
        self.assertIn("PR #75", blocked[0])

    def test_never_triggers_fix_own_pr_on_claude_branch(self) -> None:
        pr = {
            "number": 75,
            "title": "feat(008): promote CLI",
            "body": "",
            "headRefName": "claude/project-thread-s05pu3",
            "headRefOid": "1111111111111111111111111111111111111111",
            "mergeable": "CONFLICTING",
            "files": [{"path": "api/cmd/promote/main.go"}],
            "statusCheckRollup": [{"name": "CI ok", "status": "COMPLETED", "conclusion": "FAILURE"}],
            "reviews": [],
            "comments": [],
            "commits": [],
        }
        action, _ = precheck.evaluate_state(
            open_prs=[pr],
            specs=[],
            milestones=[],
            issues=[],
            compare_files_fn=lambda _n, _a, _b: None,
            creds_ok=True,
            creds_reason=None,
        )
        self.assertIsNone(action)

    def test_triggers_fix_own_pr_for_spec_findings(self) -> None:
        pr = {
            "number": 80,
            "title": "docs(009): spec room holds",
            "body": "",
            "headRefName": "spec/009-room-holds",
            "headRefOid": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
            "mergeable": "MERGEABLE",
            "files": [{"path": "docs/specs/009-room-holds.md"}],
            "statusCheckRollup": [{"name": "CI ok", "status": "COMPLETED", "conclusion": "SUCCESS"}],
            "reviews": [
                {
                    "author": {"login": "roomlock-reviewer"},
                    "body": "| #80 | 009 | blocker | spec-sql-mismatch | Missing FOR UPDATE lock order | TODO | P1 |\n<!-- agy-spec-review: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa -->",
                }
            ],
            "comments": [],
            "commits": [],
        }
        action, _ = precheck.evaluate_state(
            open_prs=[pr],
            specs=[],
            milestones=[],
            issues=[],
            compare_files_fn=lambda _n, _a, _b: None,
            creds_ok=True,
            creds_reason=None,
        )
        self.assertIsNotNone(action)
        self.assertEqual(action["action"], "fix_own_pr")
        self.assertEqual(action["reason"], "spec_review_findings")

    def test_post_merge_setup_close_out_and_milestone_closure_are_left_to_claude(self) -> None:
        # Since 2026-12-11 Claude owns the Approved PR, milestones, issues, the
        # Done PR and milestone closure, so none of these states is actionable
        # for Antigravity.
        cases = [
            ([{"num": "009", "title": "Room holds", "file": "docs/specs/009-room-holds.md", "spec_status": "In review"}], [], []),
            (
                [{"num": "008", "title": "Accounts and auth", "file": "docs/specs/008-accounts-and-auth.md", "spec_status": "Implementing"}],
                [{"number": 9, "title": "008 Accounts and auth", "state": "open"}],
                [{"number": 69, "title": "008 PR 1: schema", "state": "CLOSED"}],
            ),
            (
                [{"num": "008", "title": "Accounts and auth", "file": "docs/specs/008-accounts-and-auth.md", "spec_status": "Done"}],
                [{"number": 9, "title": "008 Accounts and auth", "state": "open"}],
                [],
            ),
        ]
        for specs, milestones, issues in cases:
            action, blocked = precheck.evaluate_state(
                open_prs=[],
                specs=specs,
                milestones=milestones,
                issues=issues,
                compare_files_fn=lambda _n, _a, _b: None,
                creds_ok=True,
                creds_reason=None,
            )
            self.assertIsNone(action)
            self.assertEqual(blocked, [])

if __name__ == "__main__":
    unittest.main()
