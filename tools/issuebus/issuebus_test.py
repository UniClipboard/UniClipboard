import datetime as dt
import unittest

import issuebus


class IssueBusTest(unittest.TestCase):
    def setUp(self) -> None:
        self.now = dt.datetime(2026, 12, 8, 12, 0, 0, tzinfo=dt.timezone.utc)

    def test_unclaimed_triage_issue_is_claim_ready(self) -> None:
        issue = {
            "number": 2780,
            "title": "[Bug] Untranslated strings",
            "labels": [{"name": "bug"}, {"name": "status:triage"}],
            "comments": [],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "claim_ready")

    def test_blocked_label_is_skipped(self) -> None:
        issue = {
            "number": 2781,
            "title": "[Bug] Needs contract decision",
            "labels": [{"name": "bug"}, {"name": "status:needs-decision"}],
            "comments": [],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "skip")
        self.assertIn("blocked_label", res["reason"])

    def test_active_lease_is_skipped(self) -> None:
        marker = issuebus.format_marker(
            state="claimed",
            owner="lody:sess-a",
            host="mac",
            lease_until="2026-12-08T12:30:00Z",
        )
        issue = {
            "number": 2782,
            "title": "[Bug] Race condition",
            "labels": [{"name": "bug"}, {"name": "status:in-progress"}],
            "comments": [{"createdAt": "2026-12-08T11:00:00Z", "body": f"Taking this\n{marker}"}],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "skip")
        self.assertEqual(res["reason"], "lease_active")

    def test_expired_lease_without_pr_triggers_warn_ready(self) -> None:
        marker = issuebus.format_marker(
            state="claimed",
            owner="lody:sess-a",
            host="mac",
            lease_until="2026-12-08T11:30:00Z",
        )
        issue = {
            "number": 9166,
            "title": "[Bug] Slow member retry",
            "labels": [{"name": "bug"}],
            "comments": [{"createdAt": "2026-12-08T10:00:00Z", "body": f"Taking this\n{marker}"}],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "warn_ready")
        self.assertEqual(res["owner"], "lody:sess-a")
        self.assertEqual(res["recommended_takeover_at"], "2026-12-08T12:30:00Z")

    def test_expired_lease_with_recent_pr_is_not_stolen(self) -> None:
        marker = issuebus.format_marker(
            state="claimed",
            owner="lody:sess-a",
            host="mac",
            lease_until="2026-12-08T11:30:00Z",
        )
        issue = {
            "number": 9166,
            "title": "[Bug] Slow member retry",
            "labels": [{"name": "bug"}],
            "comments": [{"createdAt": "2026-12-08T10:00:00Z", "body": f"Taking this\n{marker}"}],
        }
        open_prs = [
            {
                "number": 2900,
                "title": "fix: slow member retry",
                "body": "Fixes #9166",
                "headRefName": "fix/issue-9166",
                "updatedAt": "2026-12-08T11:50:00Z",
            }
        ]
        res = issuebus.evaluate_issue(issue, open_prs, now=self.now)
        self.assertEqual(res["action"], "skip")
        self.assertEqual(res["reason"], "active_pr_progress")

    def test_warned_issue_after_grace_triggers_takeover_ready(self) -> None:
        claim = issuebus.format_marker(
            state="claimed",
            owner="lody:sess-a",
            host="mac",
            lease_until="2026-12-08T11:00:00Z",
        )
        warn = issuebus.format_marker(
            state="warned",
            owner="lody:scanner",
            host="hq",
            takeover_at="2026-12-08T11:55:00Z",
            takeover_from="lody:sess-a",
        )
        issue = {
            "number": 9166,
            "title": "[Bug] Slow member retry",
            "labels": [{"name": "bug"}],
            "comments": [
                {"createdAt": "2026-12-08T09:30:00Z", "body": claim},
                {"createdAt": "2026-12-08T11:25:00Z", "body": warn},
            ],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "takeover_ready")
        self.assertEqual(res["previous_owner"], "lody:sess-a")

    def test_fencing_first_claim_wins_and_resets_after_warn(self) -> None:
        c1 = issuebus.format_marker(state="claimed", owner="lody:sess-a", host="m1")
        c2 = issuebus.format_marker(state="claimed", owner="lody:sess-b", host="m2")
        comments = [
            {"createdAt": "2026-12-08T10:00:00Z", "body": c1},
            {"createdAt": "2026-12-08T10:00:05Z", "body": c2},
        ]
        self.assertTrue(issuebus.evaluate_fencing(comments, "lody:sess-a")["won"])
        self.assertFalse(issuebus.evaluate_fencing(comments, "lody:sess-b")["won"])

        warn = issuebus.format_marker(state="warned", owner="lody:scanner", host="hq")
        c3 = issuebus.format_marker(state="claimed", owner="lody:sess-c", host="m3")
        comments.extend(
            [
                {"createdAt": "2026-12-08T11:30:00Z", "body": warn},
                {"createdAt": "2026-12-08T12:02:00Z", "body": c3},
            ]
        )
        self.assertTrue(issuebus.evaluate_fencing(comments, "lody:sess-c")["won"])

    def test_escalation_gate(self) -> None:
        ok = issuebus.evaluate_escalation(["internal/sync/retry.go", "internal/sync/retry_test.go"])
        self.assertFalse(ok["escalate"])
        self.assertEqual(ok["tier"], "L1")

        contract = issuebus.evaluate_escalation(["docs/contracts/sync-contract.md", "internal/sync/retry.go"])
        self.assertTrue(contract["escalate"])
        self.assertEqual(contract["tier"], "L3")

        gomod_missing_nix = issuebus.evaluate_escalation(["go.mod", "go.sum"])
        self.assertTrue(gomod_missing_nix["escalate"])

        gomod_with_nix = issuebus.evaluate_escalation(["go.mod", "go.sum", "nix/package.nix", "nix/unic.nix"])
        self.assertFalse(gomod_with_nix["escalate"])

    def test_compute_label_diff_keeps_status_labels_mutually_exclusive(self) -> None:
        add, rem = issuebus.compute_label_diff("claimed", {"bug", "status:triage"})
        self.assertEqual(add, ["status:in-progress"])
        self.assertEqual(rem, ["status:triage"])

        add_w, rem_w = issuebus.compute_label_diff("warned", {"bug", "status:in-progress"})
        self.assertEqual(add_w, [])
        self.assertEqual(rem_w, [])

        add_nd, rem_nd = issuebus.compute_label_diff("needs_decision", {"bug", "status:in-progress"})
        self.assertEqual(add_nd, ["status:needs-decision"])
        self.assertEqual(rem_nd, ["status:in-progress"])

        add_pr, rem_pr = issuebus.compute_label_diff("pr_opened", {"bug", "status:in-progress"})
        self.assertEqual(add_pr, ["status:ready-for-test"])
        self.assertEqual(rem_pr, ["status:in-progress"])

    def test_needs_decision_ignores_plain_reply_and_external_resume(self) -> None:
        nd = issuebus.format_marker(state="needs_decision", owner="lody:sess-a", host="mac")
        issue = {
            "number": 2790,
            "title": "[Bug] Ambiguous behavior",
            "labels": [{"name": "bug"}, {"name": "status:needs-decision"}],
            "comments": [
                {"createdAt": "2026-12-08T10:00:00Z", "body": nd, "authorAssociation": "OWNER"},
                {
                    "createdAt": "2026-12-08T10:15:00Z",
                    "body": "Can you share more logs first?",
                    "authorAssociation": "OWNER",
                    "author": {"login": "maintainer"},
                },
                {
                    "createdAt": "2026-12-08T10:20:00Z",
                    "body": "/resume",
                    "authorAssociation": "NONE",
                    "author": {"login": "random-user"},
                },
            ],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "skip")
        self.assertEqual(res["reason"], "terminal_or_handoff:needs_decision")

    def test_needs_decision_resumes_on_maintainer_command(self) -> None:
        nd = issuebus.format_marker(state="needs_decision", owner="lody:sess-a", host="mac")
        issue = {
            "number": 2791,
            "title": "[Bug] Contract confirmed",
            "labels": [{"name": "bug"}, {"name": "status:needs-decision"}],
            "comments": [
                {"createdAt": "2026-12-08T10:00:00Z", "body": nd, "authorAssociation": "OWNER"},
                {
                    "createdAt": "2026-12-08T10:30:00Z",
                    "body": "Confirmed: keep existing contract and fix the nil check.\n/resume",
                    "authorAssociation": "OWNER",
                    "author": {"login": "mark"},
                },
            ],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "claim_ready")
        self.assertEqual(res["reason"], "decision_resolved_by_command")
        self.assertEqual(res["resumed_by"], "mark")

    def test_needs_decision_resumes_on_label_switch_to_triage(self) -> None:
        nd = issuebus.format_marker(state="needs_decision", owner="lody:sess-a", host="mac")
        issue = {
            "number": 2792,
            "title": "[Bug] Unlabeled needs-decision and re-triaged",
            "labels": [{"name": "bug"}, {"name": "status:triage"}],
            "comments": [
                {"createdAt": "2026-12-08T10:00:00Z", "body": nd, "authorAssociation": "OWNER"},
            ],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "claim_ready")
        self.assertEqual(res["reason"], "decision_resolved_by_label")

    def test_fencing_resets_epoch_after_needs_decision(self) -> None:
        c1 = issuebus.format_marker(state="claimed", owner="lody:sess-a", host="m1")
        nd = issuebus.format_marker(state="needs_decision", owner="lody:sess-a", host="m1")
        c2 = issuebus.format_marker(state="claimed", owner="lody:sess-b", host="m2")
        comments = [
            {"createdAt": "2026-12-08T10:00:00Z", "body": c1},
            {"createdAt": "2026-12-08T10:10:00Z", "body": nd},
            {"createdAt": "2026-12-08T11:00:00Z", "body": c2},
        ]
        self.assertTrue(issuebus.evaluate_fencing(comments, "lody:sess-b")["won"])

    def test_ensure_ai_notice_auto_language_and_idempotency(self) -> None:
        zh = issuebus.ensure_ai_notice("已接手排查这个问题。")
        self.assertTrue(zh.startswith(issuebus.AI_NOTICE_ZH + "\n\n"))

        en = issuebus.ensure_ai_notice("Taking this issue now.")
        self.assertTrue(en.startswith(issuebus.AI_NOTICE_EN + "\n\n"))

        forced_zh = issuebus.ensure_ai_notice("Taking this.", lang="zh")
        self.assertTrue(forced_zh.startswith(issuebus.AI_NOTICE_ZH + "\n\n"))

        already = "> 本消息由 Agent 代理回复\n\n已定位原因。"
        self.assertEqual(issuebus.ensure_ai_notice(already), already)

    def test_pr_opened_stays_skipped_while_pr_is_open(self) -> None:
        marker = issuebus.format_marker(state="pr_opened", owner="lody:sess-a", host="mac", pr=2900)
        issue = {
            "number": 2795,
            "title": "[Bug] Ready for test",
            "labels": [{"name": "bug"}, {"name": "status:ready-for-test"}],
            "comments": [{"createdAt": "2026-12-08T10:00:00Z", "body": marker}],
        }
        open_prs = [{"number": 2900, "title": "fix: 2795", "body": "Fixes #2795", "headRefName": "fix/2795"}]
        res = issuebus.evaluate_issue(issue, open_prs, now=self.now)
        self.assertEqual(res["action"], "skip")
        self.assertEqual(res["reason"], "terminal_or_handoff:pr_opened")

    def test_pr_opened_auto_requeues_when_pr_closed_unmerged(self) -> None:
        marker = issuebus.format_marker(state="pr_opened", owner="lody:sess-a", host="mac", pr=2900)
        issue = {
            "number": 2795,
            "title": "[Bug] Abandoned PR",
            "labels": [{"name": "bug"}, {"name": "status:ready-for-test"}],
            "comments": [{"createdAt": "2026-12-08T10:00:00Z", "body": marker}],
        }
        res = issuebus.evaluate_issue(issue, [], now=self.now)
        self.assertEqual(res["action"], "claim_ready")
        self.assertEqual(res["reason"], "linked_pr_closed_unmerged")
        self.assertEqual(res["closed_pr"], 2900)

    def test_pr_opened_requeues_on_maintainer_requeue_command(self) -> None:
        marker = issuebus.format_marker(state="pr_opened", owner="lody:sess-a", host="mac", pr=2900)
        issue = {
            "number": 2796,
            "title": "[Bug] Failed verification",
            "labels": [{"name": "bug"}, {"name": "status:ready-for-test"}],
            "comments": [
                {"createdAt": "2026-12-08T10:00:00Z", "body": marker, "authorAssociation": "OWNER"},
                {
                    "createdAt": "2026-12-08T10:40:00Z",
                    "body": "Still reproduces on Windows.\n/requeue",
                    "authorAssociation": "OWNER",
                    "author": {"login": "mark"},
                },
            ],
        }
        open_prs = [{"number": 2900, "title": "fix: 2796", "body": "Fixes #2796", "headRefName": "fix/2796"}]
        res = issuebus.evaluate_issue(issue, open_prs, now=self.now)
        self.assertEqual(res["action"], "claim_ready")
        self.assertEqual(res["reason"], "requeued_by_command")
        self.assertEqual(res["resumed_by"], "mark")


if __name__ == "__main__":
    unittest.main()
