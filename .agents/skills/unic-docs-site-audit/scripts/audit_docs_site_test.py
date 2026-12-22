#!/usr/bin/env python3
"""Unit tests for audit_docs_site.py."""

from __future__ import annotations

import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

import audit_docs_site as audit


def write_file(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content, encoding="utf-8")


def write_png_stub(path: Path) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(b"\x89PNG\r\n\x1a\n")


def build_clean_fixture(root: Path) -> Path:
    """Create a minimal, clean bilingual docs-site fixture with 0 findings."""
    site = root / "docs-site"
    write_png_stub(site / "public/images/docs/overview/hero.png")
    write_png_stub(site / "public/images/docs/getting-started/step.png")

    write_file(
        site / "content/docs/zh/meta.json",
        json.dumps({"title": "文档", "pages": ["index", "getting-started", "cli"]}, ensure_ascii=False),
    )
    write_file(
        site / "content/docs/en/meta.json",
        json.dumps({"title": "Docs", "pages": ["index", "getting-started", "cli"]}, ensure_ascii=False),
    )
    write_file(
        site / "content/docs/zh/getting-started/meta.json",
        json.dumps({"title": "快速上手", "pages": ["quick-start"]}, ensure_ascii=False),
    )
    write_file(
        site / "content/docs/en/getting-started/meta.json",
        json.dumps({"title": "Getting Started", "pages": ["quick-start"]}, ensure_ascii=False),
    )
    write_file(
        site / "content/docs/zh/cli/meta.json",
        json.dumps({"title": "命令行", "pages": ["reference"]}, ensure_ascii=False),
    )
    write_file(
        site / "content/docs/en/cli/meta.json",
        json.dumps({"title": "CLI", "pages": ["reference"]}, ensure_ascii=False),
    )

    write_file(
        site / "content/docs/zh/index.mdx",
        """---
title: 首页
description: Unic 用户文档。
---

Unic 可在多台设备间自动同步剪贴板，也支持临时传输。

![主界面](/images/docs/overview/hero.png)

> 提示：文件超过 100 MiB 时请在局域网内传输（数值 > 100 MiB）。

<Cards>
  <Card title="快速上手" href="./getting-started/quick-start#配对设备" />
  <Card title="命令行" href="./cli/reference" />
</Cards>

打开 **设置 → 同步** 即可调整规则。
访问 [Unic 官网](https://uniclipboard.app) 或本地预览 `http://localhost:3000`。
也支持带链接的代码形式 [`https://cloud.uniclipboard.app`](https://cloud.uniclipboard.app)。

```md
{/* 代码块内的内容不应触发误报 */}
<https://example.com>
Cloud D1 PUT /v1/config Reload() 待截图占位符 快速传送
设置 > 同步
```
""",
    )
    write_file(
        site / "content/docs/en/index.mdx",
        """---
title: Home
description: Unic user documentation.
---

Unic syncs your clipboard across devices and supports Quick Transfer.

![Main window](/images/docs/overview/hero.png)

> Tip: Keep files under 100 MiB over relay (size > 100 MiB uses LAN).

<Cards>
  <Card title="Quick Start" href="./getting-started/quick-start#pair-a-device" />
  <Card title="CLI" href="./cli/reference" />
</Cards>

Open **Settings → Sync** to adjust rules.
Visit [Unic](https://uniclipboard.app) or preview locally at `http://localhost:3000`.
Linked code spans like [`https://cloud.uniclipboard.app`](https://cloud.uniclipboard.app) are valid.
""",
    )
    write_file(
        site / "content/docs/zh/getting-started/quick-start.mdx",
        """---
title: 快速上手
description: 三步开始同步。
---

## 配对设备

查看 [命令行参考](../cli/reference#常用命令)。

<img src="/images/docs/getting-started/step.png" alt="配对步骤" />
""",
    )
    write_file(
        site / "content/docs/en/getting-started/quick-start.mdx",
        """---
title: Quick Start
description: Start syncing in three steps.
---

## Pair a Device

See [CLI Reference](../cli/reference#common-commands).

<img src="/images/docs/getting-started/step.png" alt="Pairing steps" />
""",
    )
    write_file(
        site / "content/docs/zh/cli/reference.mdx",
        """---
title: 命令行参考
description: unic 命令列表。
---

## 常用命令

本地测试地址示例 `https://relay.example.com`。
""",
    )
    write_file(
        site / "content/docs/en/cli/reference.mdx",
        """---
title: CLI Reference
description: unic commands.
---

## Common Commands

Example self-hosted URL: `https://relay.example.com` or internal container `http://minio:9000`.

Enter `Hi 你好` to match entries containing both terms, or `"Hi 你好"` for a contiguous phrase in English docs without triggering the Chinese sentence length rule.
""",
    )
    return site


class AuditDocsSiteTest(unittest.TestCase):
    def test_clean_repo_has_zero_findings_and_skips_issue(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            out = root / "out"

            mech = audit.scan_docs_site(site)
            self.assertEqual(mech["findings"], [], f"Expected 0 findings, got: {mech['findings']}")
            audit.save_json(out / "mechanical.json", mech)

            issue = audit.generate_report(out, week="2026-W52")
            self.assertFalse(issue["has_findings"])
            self.assertEqual(issue["counts"]["total"], 0)
            self.assertIn("<!-- docs-site-weekly-audit:2026-W52 -->", issue["body"])
            self.assertIn("<!-- docs-site-audit-hash:", issue["body"])

            with mock.patch("subprocess.check_output") as mock_gh:
                result = audit.publish_issue(out, dry_run=False, repo="UniClipboard/UniClipboard")
                self.assertEqual(result["action"], "clean")
                mock_gh.assert_not_called()

    def test_detects_mirror_and_meta_mismatches(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            # Add zh-only page not mirrored in en and not listed in meta.json
            write_file(site / "content/docs/zh/cli/extra.mdx", "---\ntitle: Extra\n---\n\n内容。\n")
            # Add missing page entry in en meta.json
            write_file(
                site / "content/docs/en/cli/meta.json",
                json.dumps({"title": "CLI", "pages": ["reference", "ghost-page"]}),
            )

            mech = audit.scan_docs_site(site)
            rules = {f["rule"] for f in mech["findings"]}
            self.assertIn("mirror-missing", rules)
            self.assertIn("meta-unlisted-page", rules)
            self.assertIn("meta-page-missing-file", rules)
            self.assertIn("meta-pages-mismatch", rules)

    def test_detects_images_placeholders_and_ui_heavy_zero_screenshots(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            # Place fixture under a dot-prefixed ancestor dir (like .lody/worktrees/...)
            root = Path(tmp) / ".hidden-worktree"
            site = build_clean_fixture(root)
            # Orphan image + hidden dotfile (hidden file must be ignored)
            write_png_stub(site / "public/images/docs/core-features/unused.png")
            write_file(site / "public/images/docs/.DS_Store", "ignore")
            # UI-heavy page with 0 real images, broken images, and placeholders
            write_file(
                site / "content/docs/zh/core-features/meta.json",
                json.dumps({"title": "核心功能", "pages": ["sync", "empty-ui", "diagrammed", "self-hosting-relay"]}),
            )
            write_file(
                site / "content/docs/en/core-features/meta.json",
                json.dumps({"title": "Core", "pages": ["sync", "empty-ui", "diagrammed", "self-hosting-relay"]}),
            )
            write_file(
                site / "content/docs/zh/meta.json",
                json.dumps({"title": "文档", "pages": ["index", "getting-started", "core-features", "cli"]}),
            )
            write_file(
                site / "content/docs/en/meta.json",
                json.dumps({"title": "Docs", "pages": ["index", "getting-started", "core-features", "cli"]}),
            )
            write_file(
                site / "content/docs/zh/core-features/sync.mdx",
                """---
title: 同步
---

![缺失截图](/images/docs/core-features/does-not-exist.png)

<Callout title="待截图占位符">
TODO: screenshot
</Callout>
""",
            )
            write_file(
                site / "content/docs/en/core-features/sync.mdx",
                """---
title: Sync
---

<img src="/images/docs/core-features/also-missing.png" alt="missing" />

<Callout title="Screenshot Placeholder">
Replace later.
</Callout>
""",
            )
            write_file(
                site / "content/docs/zh/core-features/empty-ui.mdx",
                "---\ntitle: 空截图页\n---\n\n这是一个没有截图的界面说明页。\n",
            )
            write_file(
                site / "content/docs/en/core-features/empty-ui.mdx",
                "---\ntitle: Empty UI\n---\n\nA UI-heavy page with no screenshots.\n",
            )
            write_file(
                site / "content/docs/zh/core-features/diagrammed.mdx",
                "---\ntitle: 架构图页\n---\n\n```mermaid\nflowchart LR\n  A --> B\n```\n",
            )
            write_file(
                site / "content/docs/en/core-features/diagrammed.mdx",
                "---\ntitle: Diagrammed\n---\n\n```mermaid\nflowchart LR\n  A --> B\n```\n",
            )
            write_file(
                site / "content/docs/zh/core-features/self-hosting-relay.mdx",
                "---\ntitle: 自部署混合中转\n---\n\n使用 Docker Compose 部署服务。\n",
            )
            write_file(
                site / "content/docs/en/core-features/self-hosting-relay.mdx",
                "---\ntitle: Self-Hosting Hybrid Relay\n---\n\nDeploy with Docker Compose.\n",
            )

            mech = audit.scan_docs_site(site)
            by_rule = {}
            for f in mech["findings"]:
                by_rule.setdefault(f["rule"], []).append(f)

            self.assertEqual(len(by_rule.get("broken-image", [])), 2)
            self.assertEqual(len(by_rule.get("orphan-image", [])), 1)
            self.assertGreaterEqual(len(by_rule.get("screenshot-placeholder", [])), 3)
            missing_ui_files = {f["file"] for f in by_rule.get("missing-ui-screenshot", [])}
            self.assertIn("docs-site/content/docs/zh/core-features/empty-ui.mdx", missing_ui_files)
            self.assertNotIn("docs-site/content/docs/zh/core-features/diagrammed.mdx", missing_ui_files)
            self.assertNotIn("docs-site/content/docs/zh/core-features/self-hosting-relay.mdx", missing_ui_files)
            self.assertNotIn("docs-site/content/docs/zh/cli/reference.mdx", missing_ui_files)

    def test_detects_links_cards_autolinks_and_backtick_urls(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            write_file(
                site / "content/docs/zh/cli/reference.mdx",
                """---
title: 命令行参考
---

## 常用命令

裸链接：<https://uniclipboard.app/download>
未加链接的反引号网址：`https://cloud.uniclipboard.app/account/devices` 和 `try.uniclipboard.app`。
坏相对链接：[不存在](./not-found) 和 [坏锚点](../getting-started/quick-start#no-such-heading)。
<Card
  title="坏卡片"
  href="./missing-card-target"
/>
""",
            )

            mech = audit.scan_docs_site(site)
            rules = [f["rule"] for f in mech["findings"]]
            self.assertIn("bare-autolink", rules)
            self.assertEqual(rules.count("backtick-url"), 2)
            self.assertIn("broken-link", rules)
            self.assertIn("broken-anchor", rules)
            self.assertIn("broken-card-link", rules)

    def test_detects_long_sentences_dense_paragraphs_dev_leaks_arrows_and_term_drift(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            long_sentence = "当你第一次在新电脑上安装并打开剪贴板同步工具时" + ("系统会在后台自动检测网络状态并且同步配置项" * 8) + "。"
            dense_para = ("这是一段很短但堆在一起的说明文字。" * 22)
            write_file(
                site / "content/docs/zh/cli/reference.mdx",
                f"""---
title: 命令行参考
---

## 常用命令

{long_sentence}

{dense_para}

打开 设置 > 同步 查看配置，或者使用快速传送发送文件。
内部实现通过 Cloud D1、PUT /v1/config、Reload()、NormalizeRelayOrigin 和 d51e721 处理，目前尚未全部完成原生验收且持续完善验收。

| 表格很长列 | 说明 |
| --- | --- |
| 长单元格不触发句子检查 | {"这是一段放在表格里的很长很长的配置字段解释内容" * 10} |
""",
            )
            write_file(
                site / "content/docs/en/cli/reference.mdx",
                """---
title: CLI Reference
---

## Common Commands

Open **Settings** > **Sync** to configure options.
""",
            )

            mech = audit.scan_docs_site(site)
            by_rule = {}
            for f in mech["findings"]:
                by_rule.setdefault(f["rule"], []).append(f)

            self.assertEqual(len(by_rule.get("long-zh-sentence", [])), 1)
            self.assertGreaterEqual(len(by_rule.get("dense-paragraph", [])), 1)
            self.assertEqual(len(by_rule.get("term-drift", [])), 1)
            self.assertEqual(len(by_rule.get("menu-arrow-inconsistency", [])), 2)
            self.assertEqual(len(by_rule.get("dev-jargon-leak", [])), 7)

    def test_check_docs_log_ingestion(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            log = root / "check-docs.log"
            write_file(
                log,
                "Warnings:\n  orphan-image: /images/docs/old.png\nErrors:\n  zh/index.mdx: 某项错误\n\n1 error(s).\n",
            )
            mech = audit.scan_docs_site(site, check_docs_log=log, check_docs_exit=1)
            self.assertEqual(mech["check_docs"]["exit_code"], 1)
            self.assertEqual(mech["check_docs"]["error_count"], 1)
            self.assertEqual(mech["check_docs"]["warning_count"], 1)
            self.assertEqual(len(mech["findings"]), 1)
            self.assertEqual(mech["findings"][0]["rule"], "check-docs-error")
            self.assertEqual(mech["findings"][0]["file"], "docs-site/content/docs/zh/index.mdx")

    def test_llm_review_skips_cleanly_without_api_key(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            out = root / "out"
            out.mkdir()
            with mock.patch.dict(os.environ, {"CODEX_API_KEY": ""}, clear=False):
                review = audit.run_llm_review(out, site)
            self.assertTrue(review["skipped"])
            self.assertEqual(review["findings"], [])
            self.assertTrue((out / "review.json").is_file())

    def test_llm_review_validates_and_rejects_fabricated_findings(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            out = root / "out"
            out.mkdir()
            audit.save_json(out / "mechanical.json", audit.scan_docs_site(site))

            fake_api_payload = {
                "status": "completed",
                "output": [
                    {
                        "type": "message",
                        "content": [
                            {
                                "type": "output_text",
                                "text": json.dumps(
                                    {
                                        "reviewed_pages": ["zh/index.mdx", "en/index.mdx"],
                                        "summary": "Found one real issue <!-- injected -->.",
                                        "findings": [
                                            {
                                                "severity": "P1",
                                                "category": "gui_first",
                                                "file": "docs-site/content/docs/zh/index.mdx",
                                                "line": 6,
                                                "title": "Add GUI steps first",
                                                "evidence": "Shows CLI before Desktop settings.",
                                                "fix": "Put Desktop UI steps before CLI.",
                                            },
                                            {
                                                "severity": "P0",
                                                "category": "links",
                                                "file": "docs-site/content/docs/zh/fabricated.mdx",
                                                "line": 1,
                                                "title": "Hallucinated file",
                                                "evidence": "Does not exist.",
                                                "fix": "Ignore.",
                                            },
                                            {
                                                "severity": "P1",
                                                "category": "readability",
                                                "file": "docs-site/content/docs/zh/index.mdx",
                                                "line": 9999,
                                                "title": "Out of range line",
                                                "evidence": "Line 9999 does not exist.",
                                                "fix": "Ignore.",
                                            },
                                        ],
                                    }
                                ),
                            }
                        ],
                    }
                ],
            }

            class FakeResp:
                def __enter__(self) -> io.BytesIO:
                    return io.BytesIO(json.dumps(fake_api_payload).encode("utf-8"))

                def __exit__(self, *args: object) -> None:
                    return None

            env = {
                "CODEX_API_KEY": "test-key",
                "CODEX_API_ENDPOINT": "https://api.openai.com/v1/responses",
                "CODEX_MODEL": "gpt-test",
            }
            with mock.patch.dict(os.environ, env, clear=False), mock.patch(
                "urllib.request.urlopen", return_value=FakeResp()
            ):
                review = audit.run_llm_review(out, site)

            self.assertFalse(review["skipped"])
            self.assertNotIn("<!--", review["summary"])
            self.assertEqual(len(review["findings"]), 1)
            self.assertEqual(review["findings"][0]["file"], "docs-site/content/docs/zh/index.mdx")
            self.assertEqual(review["findings"][0]["rule"], "llm-gui_first")

    def test_report_deduplicates_mechanical_and_llm_findings(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "out"
            out.mkdir()
            mech_finding = audit.make_finding(
                source="mechanical",
                rule="dev-jargon-leak",
                severity="P1",
                category="jargon",
                file="docs-site/content/docs/zh/index.mdx",
                line=10,
                title="Internal dev/QA jargon leak: Cloud D1",
                evidence="Found Cloud D1.",
                fix="Remove Cloud D1.",
            )
            llm_dup = audit.make_finding(
                source="llm",
                rule="llm-jargon",
                severity="P1",
                category="jargon",
                file="docs-site/content/docs/zh/index.mdx",
                line=10,
                title="Mentions Cloud D1",
                evidence="Duplicate of mechanical finding.",
                fix="Remove Cloud D1.",
            )
            llm_unique = audit.make_finding(
                source="llm",
                rule="llm-parity",
                severity="P0",
                category="parity",
                file="docs-site/content/docs/zh/index.mdx",
                line=12,
                title="zh/en factual mismatch",
                evidence="zh claims disabled while en says enabled.",
                fix="Align zh with en.",
            )
            audit.save_json(
                out / "mechanical.json",
                {"stats": {"zh_pages": 1, "en_pages": 1, "total_pages": 2}, "findings": [mech_finding]},
            )
            audit.save_json(
                out / "review.json",
                {"skipped": False, "model": "gpt-test", "summary": "ok", "findings": [llm_dup, llm_unique]},
            )

            issue = audit.generate_report(out, week="2026-W52")
            self.assertTrue(issue["has_findings"])
            self.assertEqual(issue["counts"], {"P0": 1, "P1": 1, "P2": 0, "total": 2})
            self.assertEqual(issue["findings"][0]["severity"], "P0")
            self.assertEqual(issue["findings"][1]["source"], "mechanical")
            self.assertIn("docs-site/content/docs/zh/index.mdx:12", issue["body"])
            self.assertIn("docs-site/content/docs/zh/index.mdx:10", issue["body"])

    def test_publish_dedup_dry_run_and_label_fallback(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "out"
            out.mkdir()
            finding = audit.make_finding(
                source="mechanical",
                rule="term-drift",
                severity="P1",
                category="terminology",
                file="docs-site/content/docs/zh/index.mdx",
                line=5,
                title="Outdated term '快速传送'",
                evidence="Found 快速传送",
                fix="Use 临时传输",
            )
            audit.save_json(
                out / "mechanical.json",
                {"stats": {"zh_pages": 1, "en_pages": 1, "total_pages": 2}, "findings": [finding]},
            )
            issue = audit.generate_report(out, week="2026-W52")

            # 1) Duplicate by week marker -> skips POST
            calls: list[list[str]] = []

            def gh_dup_week(cmd: list[str], **kwargs: object) -> bytes:
                calls.append(cmd)
                if "GET" in cmd:
                    return json.dumps(
                        [
                            {
                                "number": 42,
                                "html_url": "https://github.com/UniClipboard/UniClipboard/issues/42",
                                "body": f"old body\n{issue['week_marker']}\n",
                            }
                        ]
                    ).encode("utf-8")
                raise AssertionError(f"Unexpected mutating call: {cmd}")

            with mock.patch("subprocess.check_output", side_effect=gh_dup_week):
                res = audit.publish_issue(out, dry_run=False, repo="UniClipboard/UniClipboard")
            self.assertEqual(res["action"], "duplicate")
            self.assertEqual(res["number"], 42)

            # 2) Duplicate by content hash (even on a different week) -> skips POST
            def gh_dup_hash(cmd: list[str], **kwargs: object) -> bytes:
                if "GET" in cmd:
                    return json.dumps(
                        [
                            {
                                "number": 43,
                                "html_url": "https://github.com/UniClipboard/UniClipboard/issues/43",
                                "body": f"<!-- docs-site-weekly-audit:2026-W51 -->\n{issue['hash_marker']}\n",
                            }
                        ]
                    ).encode("utf-8")
                raise AssertionError(f"Unexpected mutating call: {cmd}")

            with mock.patch("subprocess.check_output", side_effect=gh_dup_hash):
                res = audit.publish_issue(out, dry_run=False, repo="UniClipboard/UniClipboard")
            self.assertEqual(res["action"], "duplicate")
            self.assertEqual(res["number"], 43)

            # 3) --dry-run with no duplicates -> never calls POST
            def gh_empty(cmd: list[str], **kwargs: object) -> bytes:
                if "GET" in cmd:
                    return b"[]"
                raise AssertionError(f"POST must not run in --dry-run: {cmd}")

            with mock.patch("subprocess.check_output", side_effect=gh_empty):
                res = audit.publish_issue(out, dry_run=True, repo="UniClipboard/UniClipboard")
            self.assertEqual(res["action"], "dry_run")

            # 4) Real publish with fallback when secondary label triggers 422
            posted_payloads: list[dict[str, object]] = []

            def gh_create_with_fallback(cmd: list[str], input: bytes | None = None, **kwargs: object) -> bytes:
                endpoint = cmd[-1] if "--input" not in cmd else cmd[-3]
                method = cmd[cmd.index("--method") + 1]
                if method == "GET" and endpoint.endswith("issues?state=open&labels=docs%3Asite-audit&per_page=100&page=1"):
                    return b"[]"
                if method == "GET" and "/labels/" in endpoint:
                    return json.dumps({"name": "docs:site-audit"}).encode("utf-8")
                if method == "POST" and endpoint.endswith("/issues"):
                    payload = json.loads((input or b"{}").decode("utf-8"))
                    posted_payloads.append(payload)
                    if "documentation" in payload.get("labels", []):
                        raise subprocess.CalledProcessError(
                            1, cmd, stderr=b"HTTP 422: Validation Failed (label documentation)"
                        )
                    return json.dumps(
                        {"number": 99, "html_url": "https://github.com/UniClipboard/UniClipboard/issues/99"}
                    ).encode("utf-8")
                raise AssertionError(f"Unexpected gh call: {cmd}")

            with mock.patch("subprocess.check_output", side_effect=gh_create_with_fallback):
                res = audit.publish_issue(out, dry_run=False, repo="UniClipboard/UniClipboard")
            self.assertEqual(res["action"], "created")
            self.assertEqual(res["url"], "https://github.com/UniClipboard/UniClipboard/issues/99")
            self.assertEqual(res["labels"], ["docs:site-audit"])
            self.assertEqual(len(posted_payloads), 2)
            self.assertEqual(posted_payloads[0]["title"], "docs(docs-site): weekly readability & quality audit (2026-W52)")

    def test_cli_run_dry_run_skip_llm(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            site = build_clean_fixture(root)
            out = root / "out"
            rc = audit.main(
                [
                    "run",
                    "--out",
                    str(out),
                    "--docs-site",
                    str(site),
                    "--week",
                    "2026-W52",
                    "--dry-run",
                    "--skip-llm",
                ]
            )
            self.assertEqual(rc, 0)
            self.assertTrue((out / "mechanical.json").is_file())
            self.assertTrue((out / "review.json").is_file())
            self.assertTrue((out / "report.md").is_file())
            self.assertTrue((out / "issue.json").is_file())
            review = json.loads((out / "review.json").read_text(encoding="utf-8"))
            self.assertTrue(review["skipped"])


if __name__ == "__main__":
    unittest.main()
