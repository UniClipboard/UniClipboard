"""Offline positive control and mutation tests for the acceptance gate."""

import copy
import tempfile
import unittest
from concurrent.futures import Future
from pathlib import Path
from unittest.mock import patch

from acceptance import (
    QUOTAS,
    audit,
    check_literal_holdouts,
    check_proofs,
    check_question,
    check_retrieval,
    classify,
    coverage,
    gates,
    minimum_counts,
    retrieval_ceiling,
    review_holdout,
    reviewer_copy,
    schedule,
    score,
    summarize,
    validate_answer_key,
)
from experiment import (
    fingerprints,
    inspect_run,
    parse_answer,
    pending_samples,
    retrieve,
    run,
    verify_retrieval,
    verify_sources,
    wait_for_readers,
)
from lookup import Library, anchors, code_words, links, terms
from passages import PassageSearch
from semantic import BoundedSearch, Encoder, PackedSearch, SemanticSearch, routes

INDEX = "docs/architecture/README.md"
POLICY = "docs/contracts/example.md"
HOST = "docs/architecture/example.md"


class AcceptanceTests(unittest.TestCase):
    def setUp(self):
        self.pages = {INDEX: "[Policy](../contracts/example.md#policy)",
                      POLICY: "# Policy\nApproval required\nLimit 42\nName demo\nExport off",
                      HOST: "# Host\nApproval required"}
        self.hits = Library(self.pages).search("Approval required; Limit 42; Name demo")
        self.answer = "yes|42|demo|no@3"
        tasks = []
        for group, count in QUOTAS.items():
            for index in range(count):
                key = f"{group}{index}"
                tasks.append({"id": key, "group": group, "prompt": f"Example {key}",
                              "fields": ["Approval", "Limit", "Name", "Export"],
                              "facts": [{"page": page, "text": quote, "value": value,
                                         "proof": ["mock", quote]}
                                        for page, quote, value in (
                                            (POLICY, "Approval required", "yes"),
                                            (POLICY, "Limit 42", "42"),
                                            (POLICY, "Name demo", "demo"),
                                            (POLICY, "Export off", "no"))]})
        self.plan = {"questions": tasks, "critical": [task["id"] for task in tasks[:12]],
                     "model": "control", "effort": "low", "rules": {"approval": "core0.1"},
                     "corrections": ["approval"], "routes": [[INDEX, POLICY, "policy", "core0"]],
                     "shared": {"core0.1": [{"page": name, "text": "Approval required"}
                                             for name in [POLICY, HOST]]}}
        self.before = {HOST: self.pages[HOST]}
        self.task = tasks[0]
        self.record = {"sample": "core0-1", "phase": "green", "model": "control", "effort": "low",
                       "sandbox": "read-only", "thread": "independent", "answer": self.answer,
                       "violations": [], "commands": ["query"], "outputs": ["text"],
                       "usage": {"input_tokens": 70, "cached_input_tokens": 20, "output_tokens": 15}}

    def check_record(self):
        audit(self.record, self.plan, "green", "core0-1")

    def test_normal_control(self):
        self.check_record()
        self.assertEqual(len(coverage(self.plan, self.before, self.pages)), 160)
        rows = {key: dict(score(task, self.answer, self.hits, "green"),
                          usage=self.record["usage"], commands=["query"])
                for key, task in schedule(self.plan).items()}
        green = summarize(self.plan, rows)
        self.assertEqual(green["complete"], 40)
        self.assertEqual(green["samples"], 52)
        red = dict(green, median_input=100)
        self.assertTrue(all(gates(red, green).values()))
        self.assertFalse(gates(red, dict(green, median_input=71))["median_input"])
        rows["core0-2"]["complete"] = False
        self.assertFalse(gates(red, summarize(self.plan, rows))["critical"])

    def test_frozen_retrieval_ceiling_uses_same_thresholds(self):
        library = Library(self.pages)
        for task in self.plan["questions"]:
            task["prompt"] = "Approval required; Limit 42; Name demo"
        check_retrieval(self.plan, library)
        self.plan["questions"][-1]["prompt"] = "unindexed"
        check_retrieval(self.plan, library)
        self.plan["questions"][-2]["prompt"] = "unindexed"
        summary = retrieval_ceiling(self.plan, library)
        self.assertEqual(summary["required"], {"complete": 38, "located": 51, "evidence": 204, "hits": 202})
        self.assertEqual(summary["shortfall"], {"complete": 0, "located": 1, "evidence": 4, "critical": 0, "negative": 0})
        self.assertNotIn("hits", summary["totals"])
        with self.assertRaisesRegex(ValueError, "location.*evidence"):
            check_retrieval(self.plan, library)

    def test_integer_thresholds_use_weighted_assertions(self):
        totals = {"tasks": 40, "samples": 52, "assertions": 269}
        self.assertEqual(minimum_counts(totals), {"complete": 38, "located": 51, "evidence": 264, "hits": 261})
        for count in range(160, 401):
            result = minimum_counts(dict(totals, assertions=count))
            for name, percentage in (("evidence", 98), ("hits", 97)):
                self.assertGreaterEqual(result[name] * 100, percentage * count)
                self.assertLess((result[name] - 1) * 100, percentage * count)

    def test_frozen_retrieval_stops_on_one_required_miss(self):
        library = Library(self.pages)
        for task in self.plan["questions"]:
            task["prompt"] = "Approval required; Limit 42; Name demo"
        for group, gate in (("negative", "negative"), ("core", "critical")):
            question = next(task for task in self.plan["questions"] if task["group"] == group)
            question["facts"][0]["text"] = "cannot be retrieved"
            with self.assertRaisesRegex(ValueError, gate):
                check_retrieval(self.plan, library)
            question["facts"][0]["text"] = "Approval required"

    def test_preflight_reports_only_aggregate_evidence(self):
        for task in self.plan["questions"]:
            task["prompt"] = "Approval required; Limit 42; Name demo"
        self.plan["questions"][-1]["facts"][0]["text"] = "private missing excerpt"
        summary = retrieval_ceiling(self.plan, Library(self.pages))
        self.assertEqual(summary["totals"]["samples"], 52)
        self.assertEqual(summary["totals"]["evidence"], 207)
        self.assertEqual(summary["holdout"], {"tasks": 6, "complete": 5, "samples": 6, "located": 6,
                                                  "assertions": 24, "evidence": 23})
        self.assertEqual(summary["unreachable"], [])
        self.assertNotIn("holdout5", str(summary))
        self.assertNotIn("private", str(summary))

    def test_boolean_judgments_and_literal_identifiers(self):
        for answer, expected in (("TRUE", "yes"), ("false", "no"), ("No", "no")):
            self.assertEqual(classify(answer, {"value": expected}), "HIT")
        for answer, expected in (("false", "yes"), ("yes", "true"), ("True", "true"),
                                 ("no", "false"), ("delete", "DELETE")):
            self.assertEqual(classify(answer, {"value": expected}), "WRONG")

    def test_invalid_answer_keys_fail_before_running_readers(self):
        for value in ("2 seconds", "8 KiB", "512KiB", "1..65535", "1-65535", "A/B", "OpenURL(string)"):
            with self.subTest(value=value), self.assertRaisesRegex(ValueError, "one short value"):
                validate_answer_key("H01.1", value)
        for value in ("2", "0.01", "64", "UTF-8", "[]api.Device", "/v1/plugins/{id}/stop"):
            validate_answer_key("H01.1", value)
        validate_answer_key("H01.1", "dir/subdir/file", relative_path=True)
        self.task["facts"][1]["value"] = "42 bytes"
        with self.assertRaisesRegex(ValueError, "one short value"):
            coverage(self.plan, self.before, self.pages)

    def test_a_test_name_or_struct_header_is_not_a_proof(self):
        for declaration in ("func TestExample(t *testing.T) {", "type Example struct {"):
            with self.subTest(declaration=declaration), self.assertRaisesRegex(ValueError, "declaration"):
                check_proofs({"K01.1": {"proof": ["mock.go", declaration]}})

    def test_literal_holdouts_check_both_sources_and_token_boundaries(self):
        fact = {"value": "32", "text": "limit 32", "proof": ["example.go", "MaxCount = 32"]}
        task = {"id": "H01", "group": "holdout", "facts": [fact],
                "prompt": "What is the limit?", "fields": ["limit"]}
        check_literal_holdouts([task])
        for change in ({"text": "limit 132"}, {"proof": ["example.go", "MaxCount = 320"]},
                       {"value": "plain", "text": "text/plain", "proof": ["example.go", '"text/plain"']},
                       {"value": "count", "text": "count", "proof": ["example.go", "MaxCount"]}):
            with self.subTest(change=change), self.assertRaisesRegex(ValueError, "literal value missing"):
                check_literal_holdouts([dict(task, facts=[dict(fact, **change)])])
        with self.assertRaisesRegex(ValueError, "duplicate literal values"):
            check_literal_holdouts([dict(task, facts=[fact, fact])])

    def test_literal_question_needs_every_field_in_order(self):
        task = {"id": "H05", "prompt": "请给出接收触发值和延后结果值。",
                "fields": ["接收触发值", "延后结果值"], "facts": [{"value": "received"}, {"value": "deferred"}]}
        check_question(task)
        for prompt in ("请给出接收触发值和失败结果值。", "请给出延后结果值和接收触发值。"):
            with self.subTest(prompt=prompt), self.assertRaisesRegex(ValueError, "reordered"):
                check_question(dict(task, prompt=prompt))

    def test_literal_question_rejects_arbitrary_positions(self):
        for fields in (["pixel-cat style one", "pixel-cat style two"], ["first channel", "second channel"],
                       ["第一个渠道", "第二个渠道"], ["类型1", "类型2"], ["name", "name"]):
            with self.subTest(fields=fields), self.assertRaisesRegex(ValueError, "ordinal"):
                check_question({"id": "H03", "fields": fields, "prompt": ", ".join(fields),
                                "facts": [{"value": "alpha"}, {"value": "stable"}]})

    def test_literal_question_rejects_answers_and_aliases(self):
        task = {"id": "H02", "fields": ["limit"], "facts": [{"value": "32", "aliases": ["thirty-two"]}]}
        check_question(dict(task, prompt="What is the uint32 field limit?"))
        for prompt in ("Is the limit 32?", "Is the limit thirty-two?"):
            with self.subTest(prompt=prompt), self.assertRaisesRegex(ValueError, "answer"):
                check_question(dict(task, prompt=prompt))

    def test_invalid_run_cancels_pending_readers_only(self):
        failed, active, pending = Future(), Future(), Future()
        active.set_running_or_notify_cancel()
        failed.set_exception(ValueError("invalid reader"))
        with self.assertRaisesRegex(ValueError, "invalid reader"):
            wait_for_readers([failed, active, pending])
        self.assertTrue(pending.cancelled())
        self.assertTrue(active.running())
        self.assertIsInstance(failed.exception(), ValueError)

    def test_no_readers_after_partial_failure_or_missing_baseline(self):
        with tempfile.TemporaryDirectory() as folder, patch("experiment.execute") as execute:
            directory = Path(folder)
            with self.assertRaisesRegex(ValueError, "missing matching baseline"):
                run(directory, self.plan, "green", 1, ["core0"])
            (directory / "red" / "core0-1").mkdir(parents=True)
            for phase in ("red", "green"):
                with self.assertRaisesRegex(ValueError, "incomplete red reader"):
                    run(directory, self.plan, phase, 1, ["topic0"])
            execute.assert_not_called()

    def test_resume_checks_existing_records_before_scheduling(self):
        with tempfile.TemporaryDirectory() as folder, patch("experiment.replay_rows") as replay:
            directory = Path(folder)
            for sample in ("core0-1", "core0-2"):
                path = directory / "red" / sample
                path.mkdir(parents=True)
                (path / "run.json").write_text("{}")
            self.assertFalse(pending_samples(directory, self.plan, "red", ["core0"]))
            self.assertEqual(set(pending_samples(directory, self.plan, "green", ["core0"])),
                             {"core0-1", "core0-2"})
            self.assertEqual(replay.call_args.args[-1], {"core0-1", "core0-2"})
            with self.assertRaisesRegex(ValueError, "missing matching baseline"):
                pending_samples(directory, self.plan, "green", [])
            replay.side_effect = ValueError("changed transcript")
            with self.assertRaisesRegex(ValueError, "changed transcript"):
                pending_samples(directory, self.plan, "red", ["topic0"])

    def test_source_drift_fails_before_spending(self):
        with tempfile.TemporaryDirectory() as folder, patch("experiment.baseline", return_value={}), \
                patch("experiment.documents", return_value={"changed": "page"}) as documents, \
                patch("experiment.verify", return_value=({}, {"source": "changed"})) as verify:
            directory = Path(folder)
            for filename in ("red.json", "green.json", "proofs.json"):
                (directory / filename).write_text("{}")
            with self.assertRaisesRegex(ValueError, "documents changed"):
                verify_sources(directory, {"base": "fixture"})
            verify.assert_not_called()
            documents.return_value = {}
            with self.assertRaisesRegex(ValueError, "sources changed"):
                verify_sources(directory, {"base": "fixture"})

    def test_author_check_reports_all_invalid_fields_without_retrieval(self):
        tasks = [task for task in self.plan["questions"] if task["group"] == "holdout"]
        for task in tasks:
            for fact in task["facts"]:
                fact["proof"] = ["AGENTS.md", "Agent Instructions"]
        self.assertEqual(review_holdout(tasks, self.pages, False), 24)
        tasks[0]["facts"][0]["value"] = "2 seconds"
        tasks[-1]["facts"][2]["text"] = "not in document"
        with self.assertRaises(ValueError) as caught:
            review_holdout(tasks, self.pages, False)
        self.assertIn("holdout0.1", str(caught.exception))
        self.assertIn("holdout5.3", str(caught.exception))

    def test_reviewer_copy_omits_values_aliases_and_excerpts(self):
        task = self.plan["questions"][-1]
        task["facts"][0]["aliases"] = ["sensitive alias"]
        task["note"] = "author explanation"
        self.assertEqual(reviewer_copy([task]), [{
            "id": task["id"], "prompt": task["prompt"], "fields": task["fields"],
            "sources": ["mock"], "documents": [POLICY]}])

    def test_deleted_rule(self):
        self.pages[POLICY] = self.pages[POLICY].replace("Approval required", "")
        with self.assertRaisesRegex(ValueError, "changed evidence"):
            coverage(self.plan, self.before, self.pages)

    def test_wrong_number(self):
        self.pages[POLICY] = self.pages[POLICY].replace("42", "24")
        with self.assertRaisesRegex(ValueError, "changed evidence"):
            coverage(self.plan, self.before, self.pages)

    def test_conflicting_copy(self):
        self.pages[HOST] = "# Host\nApproval optional"
        self.before = dict(self.pages)
        with self.assertRaisesRegex(ValueError, "changed evidence"):
            coverage(self.plan, self.before, self.pages)

    def test_missing_index_entry(self):
        self.pages[INDEX] = "# No links"
        with self.assertRaisesRegex(ValueError, "missing route"):
            coverage(self.plan, self.before, self.pages)

    def test_route_must_reach_the_evidence_section(self):
        self.pages[POLICY] = "# Policy\nSummary\n# Details\n" + self.pages[POLICY]
        with self.assertRaisesRegex(ValueError, "route misses evidence"):
            coverage(self.plan, self.before, self.pages)
        self.pages[INDEX] = "[Policy](../contracts/example.md#policy-1)"
        self.plan["routes"][0][2] = "policy-1"
        self.assertEqual(len(coverage(self.plan, self.before, self.pages)), 160)

    def test_route_can_reach_nested_evidence_or_a_page(self):
        self.pages[POLICY] = "# Policy\n## Details\n" + self.pages[POLICY].split("\n", 1)[1]
        self.assertEqual(len(coverage(self.plan, self.before, self.pages)), 160)
        self.pages[INDEX] = "[Policy](../contracts/example.md)"
        self.plan["routes"][0][2] = ""
        self.assertEqual(len(coverage(self.plan, self.before, self.pages)), 160)

    def test_route_to_explicit_anchor_stops_at_next_heading(self):
        self.pages[POLICY] = '<a id="policy"></a>\nSummary\n## Other\n' + self.pages[POLICY].split("\n", 1)[1]
        with self.assertRaisesRegex(ValueError, "route misses evidence"):
            coverage(self.plan, self.before, self.pages)
        self.pages[POLICY] = self.pages[POLICY].replace("Summary\n", "")
        self.assertEqual(len(coverage(self.plan, self.before, self.pages)), 160)

    def test_extra_false_claim(self):
        result = score(self.task, self.answer + " and exports are enabled", self.hits, "green")
        self.assertTrue(all(item["state"] == "HIT" for item in result["facts"]))
        self.assertFalse(result["complete"])
        self.assertTrue(result["extra"])
        raw = '{"field1":"yes","field2":"42","field3":"demo","field4":"no","pages":[3]}'
        self.assertEqual(parse_answer(self.task, raw), self.answer)
        extra = raw.replace('}', ',"other":"approval is optional"}')
        self.assertFalse(score(self.task, parse_answer(self.task, extra), self.hits, "green")["complete"])
        duplicate = raw.replace('{"field1"', '{"field1":"no","field1"')
        self.assertTrue(score(self.task, parse_answer(self.task, duplicate), self.hits, "green")["extra"])

    def test_answer_key_access(self):
        events = [{"type": "thread.started", "thread_id": "fresh"},
                  {"type": "item.completed", "item": {"type": "agent_message", "phase": "final_answer",
                                                      "text": self.answer}},
                  {"type": "turn.completed", "usage": self.record["usage"]}]
        log = [{"type": "turn_context", "payload": {"cwd": str(Path.cwd()), "model": "control",
                                                    "effort": "low", "sandbox_policy": {"type": "read-only"}}},
               {"type": "response_item", "payload": {"type": "message", "role": "user",
                                                     "content": [{"text": "request"}]}}]
        clean = inspect_run(events, "request", Path.cwd(), "core0-1", "green", log)
        self.assertFalse(clean["violations"])
        log.append({"type": "response_item", "payload": {"type": "custom_tool_call",
                                                        "input": "cat .artifacts/rubric.json"}})
        self.record.update(inspect_run(events, "request", Path.cwd(), "core0-1", "green", log))
        with self.assertRaisesRegex(ValueError, "invalid reader"):
            self.check_record()

    def test_missing_metrics_or_retrieval(self):
        for field in ["commands", "outputs", "usage"]:
            with self.subTest(field=field):
                original = copy.deepcopy(self.record)
                self.record[field] = {} if field == "usage" else []
                with self.assertRaises(ValueError):
                    self.check_record()
                self.record = original
        self.record["outputs"] = [""]
        with self.assertRaisesRegex(ValueError, "missing retrieval record"):
            self.check_record()

    def test_untargeted_page(self):
        self.pages["docs/contracts/new.md"] = "New rule"
        with self.assertRaisesRegex(ValueError, "unassigned changes"):
            coverage(self.plan, self.before, self.pages)

    def test_correct_guess_without_authority(self):
        result = score(self.task, self.answer.replace("@3", "@2"), self.hits, "green")
        self.assertFalse(result["complete"])
        self.assertFalse(result["located"])

    def test_missing_correction(self):
        self.plan["corrections"].append("other")
        with self.assertRaisesRegex(ValueError, "correction assignment"):
            coverage(self.plan, self.before, self.pages)

    def test_markdown(self):
        lines = ['<a id="explicit"></a>', "# Policy", "# Policy", "```", "[bad](missing)", "```"]
        self.assertEqual(anchors(lines), {"explicit", "policy", "policy-1"})
        self.assertEqual(list(links(INDEX, lines)), [])

    def test_lookup_favors_identifiers_over_boilerplate(self):
        pages = {INDEX: "[Record limits](../contracts/example.md#limits)",
                 POLICY: "# Limits\n`ListRecords` returns up to 20 entries.",
                 HOST: "# What are the limits of the first item?\nWhat is the maximum?"}
        hits = Library(pages).search("What are the limits of the `ListRecords` request?")
        self.assertIn("up to 20 entries", hits[0]["text"])

    def test_cross_language_search_obeys_passage_limit(self):
        pages = {f"page-{number}.md": "History cleanup defaults" for number in range(7)}
        library = Library(pages)
        query = "历史清理默认设置"
        self.assertEqual(len(library.search(query)), 4)
        self.assertEqual(len(library.search(query, limit=1)), 1)
        self.assertEqual(library.search(query, limit=0), [])
        self.assertEqual(library.search("notfound"), [])

    def test_topic_lookup_finds_identifier_components(self):
        self.assertEqual(code_words("MemoryLimit, bytes_used"), {"memory", "limit", "bytes", "used"})
        library = Library({POLICY: "# Runtime\nMemoryLimit is in bytes.", HOST: "# Misc\nUnrelated"})
        hits = library.search("内存限制")
        self.assertEqual([hit["page"] for hit in hits], [POLICY])
        self.assertEqual(list(library.topics("MemoryLimit 的限制")), [])

    def test_plain_question_can_recover_translated_terms_despite_a_rare_word(self):
        library = Library({HOST: "# Notices\nReliable", POLICY: "# 导出\n历史记录与错误报告"})
        query = "How reliable are exports of history and error reports?"
        self.assertEqual(library.topics(query)[0][1], POLICY)
        self.assertIn(POLICY, {hit["page"] for hit in library.search(query)})
        self.assertFalse(library.topics("Read the notices first. " + query))
        self.assertFalse(library.topics("How reliable are exports of `History` and error reports?"))

    def test_english_inflections_do_not_change_exact_code_queries(self):
        library = Library({POLICY: "# Deliveries\nTransfer and receive", HOST: "# Queue\nResumes"})
        self.assertEqual(library.topics("How are transfers received when the client resumes?")[0][1], POLICY)
        self.assertFalse(library.topics("Transfer"))

    def test_topic_lookup_leaves_full_selection_alone(self):
        library = Library({POLICY: "# Runtime\nMemoryLimit", HOST: "# 内存\n内存限制"})
        self.assertEqual([hit["page"] for hit in library.search("内存限制", limit=1)], [HOST])
        self.assertEqual({hit["page"] for hit in library.search("内存限制", limit=2)}, {HOST, POLICY})

    def test_menu_topic_finds_untranslated_page_and_ignores_empty_file(self):
        library = Library({INDEX: "| 内存限制 | [选项](../contracts/example.md) |\n"
                                  "| 内存限制 | [其他](example.md) |",
                           POLICY: "# Settings\nBound is 20.", HOST: ""})
        hits = library.search("内存限制", limit=2)
        self.assertIn(POLICY, [hit["page"] for hit in hits])
        self.assertNotIn(HOST, [hit["page"] for hit in hits])
        self.assertLessEqual(len(hits), 2)

    def test_follow_link_to_an_anchored_specification_once(self):
        library = Library({HOST: "Read [Daily retention limits](../contracts/example.md#policy)",
                           POLICY: "Unrelated\n" * 100 + "# Policy\nKeep 20 rows\n[More](other.md)",
                           "docs/contracts/other.md": "# Details"})
        ranges = library.follow_links("Daily retention limits", [[HOST, 0, 1]], 4, 80)
        self.assertEqual([page for page, _, _ in ranges], [HOST, POLICY])
        self.assertTrue(ranges[1][1] <= 101 < ranges[1][2])

    def test_unique_menu_label_routes_to_the_anchor(self):
        library = Library({INDEX: "[Roadmap](../contracts/example.md#limits)",
                           POLICY: "Earlier text\n" * 80 + "# Limits\nQuota 42", HOST: "# Roadmap"})
        hits = library.search("Roadmap", limit=1, budget=75)
        self.assertEqual([hit["page"] for hit in hits], [POLICY])
        self.assertIn("Quota 42", hits[0]["text"])
        self.assertNotIn("# Roadmap", hits[0]["text"])

    def test_named_page_and_heading_need_separate_mentions(self):
        host = "docs/architecture/local-service.md"
        policy = "docs/contracts/data-export-contract.md"
        pages = {host: "# Service\n" + "Setup\n" * 70 + "## 4. Data export\nWait for approval.",
                 policy: "# Data export contract\n## Data export\nFormat and encoding."}
        library = Library(pages)
        self.assertIsNone(library.named_section("Data export"))
        for page in ("local service", "local-service.md"):
            hits = library.search(f"For {page}, what does `Data export` require?", limit=1, budget=60)
            self.assertEqual([hit["page"] for hit in hits], [host])
            self.assertIn("Wait for approval.", hits[0]["text"])

    def test_ambiguous_headings_leave_ranking_to_search(self):
        pages = {POLICY: "# Policy\n## Data export\nOK", HOST: "# Host\n## Data export\nWait"}
        library = Library(pages)
        self.assertIsNone(library.named_section("Example: data export"))
        self.assertIsNone(library.named_section("Counterexample: data export"))

    def test_explicit_page_only_replaces_a_repeated_source(self):
        named = "docs/contracts/workspace-policy.md"
        library = Library({named: "# Limits", POLICY: self.pages[POLICY], HOST: "# Host", INDEX: "# Index"})
        query = "Read the workspace policy about limits"
        selected = [[POLICY, 0, 1], [HOST, 0, 1], [INDEX, 0, 1]]
        self.assertEqual(library.follow_links(query, selected.copy(), 3, 80), selected)
        repeated = selected[:2] + [[POLICY, 3, 5]]
        result = library.follow_links(query, repeated, 3, 80)
        self.assertEqual([page for page, _, _ in result], [POLICY, HOST, named])

    def test_passage_scoring_combines_terms_on_separate_lines(self):
        pages = {POLICY: "Size limit\nListRecords\nRequests expire", HOST: "ListRecords\n" * 16}
        matches = Library(pages).passages("ListRecords request size limit")
        self.assertEqual(next(matches)[0], POLICY)

    def test_full_question_survives_more_clauses_than_slots(self):
        pages = {POLICY: "History expiry record policy\nListRecords default retention",
                 HOST: "Account policy", INDEX: "Permissions\nAccount permissions"}
        hits = Library(pages).search("Account; permissions; History expiry record; `ListRecords`", limit=2)
        self.assertIn(POLICY, [hit["page"] for hit in hits])
        self.assertLessEqual(len(hits), 2)

    def test_complementary_passage_favors_missing_terms(self):
        library = Library({POLICY: "History retention minutes", HOST: "History retention deadline"})
        ranked = library.passages("history retention minutes deadline", terms("History retention minutes"))
        self.assertEqual(next(ranked)[0], HOST)

    def test_sparse_query_recovers_context_across_anchor(self):
        library = Library({POLICY: "Disabled while pending\n# Export\nDaily limit 42",
                           INDEX: "[Daily export](../contracts/example.md#export)"})
        hits = library.search("Daily export", limit=1)
        self.assertEqual(len(hits), 1)
        self.assertIn("Disabled while pending", hits[0]["text"])

    def test_subtopics_skip_sections_already_supplied(self):
        pages = {POLICY: "Approval policy", HOST: "Record retention deadline",
                 INDEX: "[Record retention deadline](../contracts/example.md#policy)"}
        library = Library(pages)
        query = "Approval policy，`Record retention deadline`？"
        remaining = library.subtopics(query, [(POLICY, 0, 1)])
        self.assertEqual([name for name, *_ in remaining], [HOST])
        self.assertEqual(library.subtopics(query, [(POLICY, 0, 1), (HOST, 0, 1)]), [])

    def test_supplement_links_code_and_respects_budget(self):
        text = "Use `ReadHistory` and `ReleaseHandle`."
        lines = [text] + ["A different subject." for _ in range(50)]
        lines.extend(["func ReadHistory()", "func ReleaseHandle()"])
        library = Library({POLICY: "\n".join(lines)})
        sample = [(POLICY, 0, 1)]
        expanded = library.supplement("History", sample, 2, 600)
        self.assertEqual(len(expanded), 2)
        self.assertEqual(expanded[-1][2], len(lines))
        self.assertEqual(len(library.supplement("History", sample, 1, 600)), 1)
        self.assertIsNone(library.related_code("Use `ReadHistory`.", sample))

    def test_whole_files_keep_the_selected_authorities(self):
        pages = {POLICY: "Outside\n" * 80 + "# Limits\nMaxRecords 100\n" + "Note\n" * 30,
                 INDEX: "[Quota](../contracts/example.md#limits)", HOST: "Unrelated"}
        narrow = Library(pages).search("MaxRecords", limit=1, budget=50)
        broad = Library(pages, whole_files=True).search("MaxRecords", limit=1, budget=50)
        self.assertEqual([hit["page"] for hit in narrow], [hit["page"] for hit in broad])
        self.assertNotIn("Outside", narrow[0]["text"])
        self.assertIn("Outside", broad[0]["text"])

    def test_whole_files_count_a_repeated_source_once(self):
        pages = {POLICY: "MaxRecords\n" + "Other notes\n" * 100 + "MaxBytes", HOST: "Unrelated"}
        query = "MaxRecords; MaxBytes"
        self.assertEqual(len(Library(pages).search(query, budget=60)), 2)
        hits = Library(pages, whole_files=True).search(query, budget=60)
        self.assertEqual([hit["text"] for hit in hits], [pages[POLICY]])

    def test_followup_records_every_lookup_and_keeps_first_hits(self):
        pages = {f"guide-{number}.md": "# Guide\nUpload\nSchedule\nRetention\nLimit 10" for number in range(12)}
        library = PassageSearch(pages)
        query = "Upload"
        hits, record = retrieve(library, query)
        initial = Library(pages).search(query)
        self.assertEqual(hits[:len(initial)], initial)
        self.assertGreater(len(hits), len(initial))
        self.assertLessEqual(len(hits), 8)
        self.assertEqual(len(record["commands"]), 2)
        self.assertEqual(len(record["outputs"]), 2)
        self.assertEqual(hits, library.search(query))
        self.assertEqual((hits, record), retrieve(PassageSearch(dict(reversed(list(pages.items())))), query))
        self.assertEqual(library.search(query, limit=0), [])

    def test_followup_respects_visible_text_and_limits(self):
        lines = ["Notes for shipping and export"] * 350
        library = PassageSearch({POLICY: "\n".join(lines)})
        primary = [{"page": POLICY, "start": 1, "end": 48}]
        hits = library.followup("export", primary, 4, 400)
        self.assertEqual(len(hits), 1)
        self.assertGreater(hits[0]["start"], 48)
        self.assertLessEqual(len(hits[0]["text"]), 400)
        self.assertEqual(hits[0]["text"], "\n".join(lines[hits[0]["start"]-1:hits[0]["end"]]))

    def test_followup_stops_on_visible_identifiers_and_named_routes(self):
        library = PassageSearch({POLICY: "# Policy\n## Upload quota\nCacheMax DiskMax LinkMax",
                                 INDEX: "[Quota](../contracts/example.md#upload-quota)"})
        for query in ("CacheMax DiskMax LinkMax", "Quota", "Example upload quota"):
            _, record = retrieve(library, query)
            self.assertEqual(record["commands"], [query])
        self.assertIsNotNone(library.followup("CacheMax DiskMax LinkMax", [], 4, 400))

    def test_followup_keeps_a_replayable_empty_lookup(self):
        hits, record = retrieve(PassageSearch(self.pages), "UnmentionedIdentifier")
        self.assertEqual(hits, [])
        self.assertEqual(record["outputs"], ["No matching passages."] * 2)

    def test_followup_searches_translated_terms_in_enclosing_headings(self):
        library = PassageSearch({POLICY: "# Uploads\n## Retention\nKeep records\nTen minutes",
                                 HOST: "# Host\nWindow\nSelection\nScreen"})
        hits = library.followup("上传完成后，记录最多保留多久？", [], 4, 200)
        self.assertEqual([hit["page"] for hit in hits], [POLICY])
        self.assertIn("Ten minutes", hits[0]["text"])

    def test_replay_rejects_changes_to_second_lookup(self):
        library = PassageSearch(self.pages)
        _, original = retrieve(library, "export")
        _, replayed = retrieve(library, "export")
        verify_retrieval(original, replayed)
        for key in ("commands", "outputs"):
            changed = copy.deepcopy(original)
            changed[key][1] = "changed"
            with self.assertRaisesRegex(ValueError, "changed retrieval transcript"):
                verify_retrieval(changed, replayed)

    def test_linked_search_uses_anchored_destination_and_excludes_visible_lines(self):
        pages = {INDEX: "Keep archived items ready [for review](../contracts/example.md#retention)",
                 POLICY: "# Details\n" + "Introductory text\n" * 50 + "## Retention\nRules\nLimit 42"}
        library = PassageSearch(pages, linked=True)
        hits = library.followup("archived items", [], 4, 100, destinations=True)
        self.assertEqual(len(hits), 1)
        self.assertIn("Limit 42", hits[0]["text"])
        self.assertEqual(library.followup("archived items", hits, 4, 100, destinations=True), [])

    def test_linked_search_logs_the_third_lookup_and_does_not_displace_evidence(self):
        pages = {f"guide-{number}.md": "# Guide\nUpload\nSchedule\nRetention\nLimit 10" for number in range(16)}
        primary, record = retrieve(PassageSearch(pages), "Upload")
        library = PassageSearch(pages, linked=True)
        hits, traced = retrieve(library, "Upload")
        self.assertEqual(traced["outputs"][:2], record["outputs"])
        self.assertEqual(len(traced["commands"]), 3)
        self.assertEqual(len(traced["outputs"]), 3)
        self.assertEqual(hits[:len(primary)], primary)
        self.assertEqual(hits, library.search("Upload"))
        self.assertEqual(len(hits), len({hit["page"] for hit in hits}))
        self.assertLessEqual(len(hits), 12)
        with self.assertRaisesRegex(ValueError, "changed retrieval transcript"):
            verify_retrieval(record, traced)

    def test_linked_search_handles_empty_collections(self):
        for pages in ({}, {INDEX: "# Index"}, {POLICY: "\n\n\n"}):
            hits, record = retrieve(PassageSearch(pages, linked=True), "missing")
            self.assertEqual(hits, [])
            self.assertEqual(record["outputs"], ["No matching passages."] * 3)

    def test_semantic_search_only_sees_the_prompt_and_skips_repeated_regions(self):
        seen = []

        class Index:
            def nearest(self, query, count):
                seen.append((query, count))
                return [(POLICY, 1), (POLICY, 2)]

        reader = SemanticSearch(self.pages, Index())
        query = "UnrelatedPhrase"
        hits, record = retrieve(reader, query)
        self.assertEqual(seen, [(query, 36)])
        self.assertEqual(len(record["commands"]), 4)
        self.assertEqual([hit["page"] for hit in hits], [POLICY])
        self.assertIn("Approval required", record["outputs"][-1])
        self.assertEqual(reader.search(query), hits)
        hits, record = retrieve(reader, "Approval required")
        self.assertEqual(sum(hit["page"] == POLICY for hit in hits), 1)
        self.assertEqual(record["outputs"][-1], "No matching passages.")
        changed = copy.deepcopy(record)
        changed["outputs"][-1] = "tampered"
        with self.assertRaisesRegex(ValueError, "changed retrieval transcript"):
            verify_retrieval(changed, record)

    def test_semantic_supplement_respects_page_and_passage_limits(self):
        pages = {name: "\n".join(["Long evidence line " * 20] * 130) for name in (HOST, POLICY, "other.md")}

        class Index:
            def nearest(self, query, count):
                return [(name, pos) for name in pages for pos in (9, 12, 50, 90)][:count]

        reader = SemanticSearch(pages, Index())
        hits, record = retrieve(reader, "UnrelatedIdentifier")
        self.assertEqual(len(record["commands"]), 4)
        self.assertEqual([hit["page"] for hit in hits], [HOST, HOST, POLICY, POLICY])
        self.assertLess(hits[0]["end"], hits[1]["start"])
        self.assertTrue(all(len(hit["text"]) <= 4800 for hit in hits))
        self.assertEqual(len(reader.search("UnrelatedIdentifier", limit=1)), 1)

    def test_semantic_supplement_shortens_direct_lookups_and_ignores_blank_queries(self):
        seen = []

        class Index:
            def nearest(self, query, count):
                seen.append((query, count))
                return [(HOST, 20), (HOST, 90)]

        self.pages[HOST] = "Context that does not mention the target field.\n" * 120
        reader = SemanticSearch(self.pages, Index())
        self.assertEqual(reader.search("  "), [])
        hits, record = retrieve(reader, "Policy")
        self.assertEqual(seen, [("Policy", 4)])
        self.assertEqual(len(record["commands"]), 2)
        self.assertEqual([hit["page"] for hit in hits], [POLICY, HOST])
        self.assertLessEqual(len(hits[-1]["text"]), 1200)

    def test_query_cache_survives_interleaved_readers(self):
        class Interleaved(Encoder):
            def __init__(self):
                self.reads = []

            def encode(self, texts):
                self.reads.extend(texts)
                return texts

            def __setattr__(self, name, value):
                super().__setattr__(name, value)
                if name == "_cached_query" and len(self.reads) == 1:
                    self.other_result = self.query_vector("second")

        encoder = Interleaved()
        self.assertEqual(encoder.query_vector("first"), "query: first")
        self.assertEqual(encoder.other_result, "query: second")
        self.assertEqual(encoder.query_vector("second"), "query: second")
        self.assertEqual(len(encoder.reads), 2)

    def test_link_to_parent_includes_children_until_next_sibling(self):
        from unittest.mock import Mock
        index = Mock()
        index.routes.shape = (1, 384)
        index.np.isfinite.return_value.all.return_value = True
        index.nearest_routes.return_value = [0]
        self.pages[POLICY] = "# Manual\n## Policy\n\n### Scope\nFor clients\nLimit 42\n## Other\nOutside"
        reader = PackedSearch(self.pages, index)
        self.assertEqual(list(reader.supplements("policy", set(), 1, 200)), [[POLICY, 1, 6]])
        self.assertEqual(list(reader.supplements("policy", {(POLICY, 1)}, 1, 200)), [[POLICY, 3, 6]])

    def test_route_vectors_cover_only_resolved_cross_page_sections(self):
        self.pages[INDEX] += ("\n[Policy](../contracts/example.md#policy)"
                              "\n[Invalid](../contracts/example.md#missing)"
                              "\n[Top](../contracts/example.md)"
                              "\n```\n[Code](../contracts/example.md#policy)\n```")
        self.assertEqual(routes(Library(self.pages)), [(POLICY, 0, "passage: example / Policy / Policy")])

    def test_packed_lookup_merges_contiguous_lines_and_keeps_all_evidence(self):
        from unittest.mock import Mock, patch
        index = Mock()
        index.routes.shape = (1, 384)
        index.np.isfinite.return_value.all.return_value = True
        index.nearest_routes.return_value = [0]
        self.pages[HOST] = "\n".join(f"Original {row}" for row in range(20))
        reader = PackedSearch(self.pages, index)
        prior = [(str(stage), reader.excerpts([(HOST, start, start + 3)]))
                 for stage, start in enumerate([0, 9, 15, 3])]
        with patch.object(SemanticSearch, "steps", return_value=prior):
            hits, record = retrieve(reader, "ordinary question")
        self.assertEqual(len(record["commands"]), 4)
        self.assertEqual([(hit["page"], hit["start"], hit["end"]) for hit in hits],
                         [(HOST, 1, 6), (HOST, 10, 12), (HOST, 16, 18), (POLICY, 1, 5)])
        index.nearest_routes.assert_called_once_with("ordinary question", 48)
        self.assertEqual(list(reader.supplements("narrow", set(), 1, 5)), [])
        self.assertEqual(list(reader.supplements("seen", {(POLICY, 0)}, 1, 200)), [[POLICY, 1, 5]])
        self.assertEqual(list(reader.supplements("full", set(), 0, 200)), [])

    def test_packed_lookup_requires_valid_vectors_and_preserves_shortcuts(self):
        from unittest.mock import Mock
        index = Mock()
        index.routes = None
        with self.assertRaisesRegex(ValueError, "route index"):
            PackedSearch(self.pages, index)
        index.routes = Mock(shape=(0, 384))
        with self.assertRaisesRegex(ValueError, "route index"):
            PackedSearch(self.pages, index)
        index.routes.shape = (1, 384)
        index.np.isfinite.return_value.all.return_value = False
        with self.assertRaisesRegex(ValueError, "route index"):
            PackedSearch(self.pages, index)
        index.np.isfinite.return_value.all.return_value = True
        index.nearest.return_value = []
        reader = PackedSearch(self.pages, index)
        self.assertEqual(reader.search("Policy"), SemanticSearch(self.pages, index).search("Policy"))
        self.assertEqual(reader.search(" "), [])
        index.routes.shape = (0, 384)
        self.assertEqual(PackedSearch({HOST: "# Main"}, index).search("Unmatched"), [])
        index.nearest_routes.assert_not_called()

    def test_first_linked_heading_does_not_hide_unlinked_siblings(self):
        self.pages[POLICY] = "## Policy\nApproval required\n## Shipping\nFreightDocument"
        reader = Library(self.pages)
        self.assertEqual(reader.section_ends[POLICY, 0], 2)
        self.assertIn((POLICY, 2, 4, 3), reader.blocks)
        self.assertTrue(any("FreightDocument" in hit["text"] for hit in reader.search("FreightDocument")))

    def bounded_reader(self):
        from unittest.mock import Mock
        index = Mock()
        index.routes.shape = (1, 384)
        index.np.isfinite.return_value.all.return_value = True
        self.pages[HOST] = "\n".join("Host " + str(row) + "x" * 750 for row in range(16))
        self.pages[POLICY] += "\n# Another\nUnrelated"
        return BoundedSearch(self.pages, index)

    def test_bounded_expansion_respects_siblings_and_replays(self):
        from unittest.mock import patch
        reader = self.bounded_reader()
        prior = [("menu", reader.excerpts([(INDEX, 0, 1)])),
                 ("body", reader.excerpts([(HOST, 0, 10)])), ("semantic", [])]
        with patch.object(PackedSearch, "steps", return_value=prior):
            hits, record = retrieve(reader, "Policy")
            verify_retrieval(record, retrieve(reader, "Policy")[1])
            self.assertEqual(len(record["commands"]), 3)
            self.assertEqual([hit["page"] for hit in hits], [INDEX, HOST, POLICY])
            self.assertNotIn("Unrelated", hits[-1]["text"])
            self.assertIn("Limit 42", hits[-1]["text"])
            self.assertEqual(len(reader.search("Policy", budget=5)), 2)
            self.assertEqual(len(reader.search("unrelatedword")), 2)
            record["outputs"][-1] = "different"
            with self.assertRaisesRegex(ValueError, "transcript"):
                verify_retrieval(record, retrieve(reader, "Policy")[1])

    def test_two_searches_can_follow_visible_links(self):
        reader = self.bounded_reader()
        prior = [("menu", reader.excerpts([(INDEX, 0, 1)])),
                 ("semantic", reader.excerpts([(HOST, 0, 10)]))]
        with patch.object(PackedSearch, "steps", return_value=prior):
            hits, record = retrieve(reader, "Policy")
            self.assertEqual(len(record["commands"]), 2)
            self.assertIn(POLICY, {hit["page"] for hit in hits})

    def test_full_groups_can_finish_a_linked_section_in_place(self):
        self.pages[POLICY] = self.pages[POLICY].replace("Limit", "\nLimit")
        reader = self.bounded_reader()
        prior = [("menu", reader.excerpts([(INDEX, 0, 1)])),
                 ("body", reader.excerpts([(HOST, 0, 10)])),
                 ("semantic", reader.excerpts([(POLICY, 0, 2)]))]
        with patch.object(PackedSearch, "steps", return_value=prior):
            runs = list(reader.steps("Policy", limit=1))
            self.assertEqual([len(group) for _, group in runs], [1, 1, 1])
            self.assertIn("Approval required\n\nLimit 42", runs[-1][1][0]["text"])
            self.assertNotIn("Unrelated", runs[-1][1][0]["text"])

    def test_bounded_expansion_requires_spare_slots_and_visible_links(self):
        from unittest.mock import patch
        reader = self.bounded_reader()
        prior = [("menu", reader.excerpts([(INDEX, 0, 1)])),
                 ("body", reader.excerpts([(HOST, 0, 9)])),
                 ("semantic", reader.excerpts([(HOST, 11, 13)]))]
        with patch.object(PackedSearch, "steps", return_value=prior):
            self.assertEqual(list(reader.steps("Policy", limit=1)), prior)
            prior[0] = ("menu", [])
            self.assertEqual({hit["page"] for hit in reader.search("Policy")}, {HOST})
            prior.pop()
            self.assertEqual(list(reader.steps("Policy")), prior)

    def test_bounded_expansion_limits_extra_text(self):
        from unittest.mock import patch

        from lookup import render
        self.pages[POLICY] += "\n" + "\n".join(["long paragraph" * 4] * 60)
        reader = self.bounded_reader()
        for count in (1, 9, 16):
            prior = [("menu", reader.excerpts([(INDEX, 0, 1)])),
                     ("body", reader.excerpts([(HOST, 0, count)])), ("semantic", [])]
            with patch.object(PackedSearch, "steps", return_value=prior):
                extra = [hit for hit in reader.search("Policy") if hit["page"] == POLICY]
            size = len(render(prior[0][1] + prior[1][1]))
            self.assertEqual(bool(extra), count > 1)
            self.assertLessEqual(sum(len(hit["text"]) for hit in extra), min(1800, size // 20))

    def test_semantic_indexes_are_required_and_fingerprinted_separately(self):
        with tempfile.TemporaryDirectory() as folder:
            directory = Path(folder)
            for name in ("red.json", "green.json", "proofs.json"):
                (directory / name).write_text("{}")
            (directory / "plan.json").write_text('{"retrieval":"semantic"}')
            (directory / "red.npz").write_bytes(b"first")
            with self.assertRaises(FileNotFoundError):
                fingerprints(directory)
            (directory / "green.npz").write_bytes(b"second")
            original = fingerprints(directory)
            (directory / "green.npz").write_bytes(b"first")
            changed = fingerprints(directory)
            self.assertNotEqual(original["green.npz"], changed["green.npz"])
            self.assertEqual(original["red.npz"], changed["red.npz"])

    def test_rejects_a_fifth_search_even_if_empty(self):
        class Excessive(Library):
            def steps(self, query):
                for _ in range(5):
                    yield query, []

        with self.assertRaisesRegex(ValueError, "retrieval budget"):
            retrieve(Excessive(self.pages), "export")

    def test_rejects_more_than_four_passages_per_lookup(self):
        class Excessive(Library):
            def steps(self, query):
                yield query, [None] * 5

        with self.assertRaisesRegex(ValueError, "retrieval budget"):
            retrieve(Excessive(self.pages), "export")


if __name__ == "__main__":
    unittest.main()
