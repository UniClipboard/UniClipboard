#!/usr/bin/env python3
"""Audit UniClipboard user documentation (docs-site/) and file a deduplicated weekly issue.

Subcommands:
  scan     Deterministic mechanical scan of docs-site/content/docs/{zh,en} and public/images/docs
  review   Optional LLM beginner-readability review via OpenAI Responses API (skips if CODEX_API_KEY unset)
  report   Merge and deduplicate findings into report.md and issue.json
  publish  Open a deduplicated GitHub issue when findings exist (supports --dry-run)
  run      Convenience pipeline: scan -> review -> report -> publish
"""

from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import unicodedata
import urllib.error
import urllib.parse
import urllib.request

HERE = Path(__file__).resolve().parents[1]
DEFAULT_REPO = "UniClipboard/UniClipboard"
DEFAULT_LABEL = "docs:site-audit"
SECONDARY_LABEL = "documentation"
DEFAULT_ENDPOINT = "https://api.openai.com/v1/responses"
DEFAULT_MODEL = "gpt-6-luna"
LANGS = ("zh", "en")

UI_HEAVY_PREFIXES = ("getting-started/", "core-features/", "migration/")
UI_HEAVY_EXACT = ("plugins/marketplace.mdx", "plugins/external-channels.mdx")
UI_HEAVY_EXCLUDED = (
    "getting-started/install.mdx",
    "core-features/self-hosting-relay.mdx",
)
MERMAID_BLOCK_RE = re.compile(r"^\s*`{3,}\s*mermaid\b", re.MULTILINE)

SEVERITY_ORDER = {"P0": 0, "P1": 1, "P2": 2}
VALID_CATEGORIES = (
    "structure",
    "images",
    "links",
    "readability",
    "jargon",
    "gui_first",
    "parity",
    "terminology",
)
LLM_CATEGORIES = (
    "readability",
    "links",
    "images",
    "jargon",
    "gui_first",
    "parity",
    "terminology",
)

# Regex patterns
FRONTMATTER_RE = re.compile(r"^---\r?\n[\s\S]*?\r?\n---\r?\n")
FENCE_OPEN_RE = re.compile(r"^(`{3,}|~{3,})")
INLINE_CODE_RE = re.compile(r"(`+)([^`\n]+?)\1")
HEADING_RE = re.compile(r"^(#{1,6})\s+(.+?)\s*$")
REL_LINK_RE = re.compile(r"(?<!!)\]\(((?:\.{1,2})/[^\s)]*?)(?:#([^\s)]+))?\)")
CARD_TAG_RE = re.compile(r"<Card\b[\s\S]*?>")
HREF_ATTR_RE = re.compile(r"""\bhref\s*=\s*(?:"([^"]+)"|'([^']+)')""")
MD_IMAGE_RE = re.compile(r"""!\[[^\]]*\]\((/images/[^)\s"']+)""")
SRC_IMAGE_RE = re.compile(r"""\bsrc\s*=\s*(?:"(/images/[^"]+)"|'(/images/[^']+)')""")
BARE_AUTOLINK_RE = re.compile(r"<https?://[^\s>]+>")
PLACEHOLDER_RE = re.compile(
    r"待截图占位符|Screenshot\s+Placeholder|TODO:\s*screenshot",
    re.IGNORECASE,
)
CJK_RE = re.compile(r"[\u4e00-\u9fff]")
SENTENCE_SPLIT_RE = re.compile(r"[。！？；]+")
STANDALONE_URL_RE = re.compile(
    r"^(?:https?://[^\s<>\"']+|(?:[a-z0-9-]+\.)*uniclipboard\.app(?:/[^\s<>\"']*)?)$",
    re.IGNORECASE,
)
IGNORED_URL_HOSTS = {
    "localhost",
    "127.0.0.1",
    "0.0.0.0",
    "::1",
    "example.com",
    "example.org",
    "example.net",
}
JSX_TAG_LINE_RE = re.compile(r"^\s*</?[A-Za-z][A-Za-z0-9._-]*\b[^>]*>\s*$")
JSX_ATTR_ONLY_RE = re.compile(r"""^\s*(?:[a-zA-Z_:][\w:.-]*\s*=\s*(?:"[^"]*"|'[^']*'|\{[^}]*\})|/?\s*>)\s*$""")
HTML_COMMENT_RE = re.compile(r"<!--[\s\S]*?-->")
INLINE_HTML_TAG_RE = re.compile(r"</?[A-Za-z][A-Za-z0-9._-]*(?:\s+[^<>]*?)?/?>")
MD_LINK_TEXT_RE = re.compile(r"\[([^\]]+)\]\([^)]+\)")
MD_IMAGE_FULL_RE = re.compile(r"!\[[^\]]*\]\([^)]+\)")
LIST_PREFIX_RE = re.compile(r"^\s*(?:[-*+]|\d+\.)\s+")

DEV_LEAK_PATTERNS: list[tuple[str, re.Pattern[str], str]] = [
    ("Cloud D1", re.compile(r"\bCloud\s+D1\b", re.IGNORECASE), "Replace internal database detail 'Cloud D1' with plain user-facing wording (e.g. Unic Cloud account)."),
    ("PUT /v1/config", re.compile(r"\bPUT\s+/v1/config\b"), "Remove internal local API endpoint 'PUT /v1/config' from user-facing prose."),
    ("Reload()", re.compile(r"\bReload\(\)"), "Replace internal Go method name 'Reload()' with plain language (e.g. takes effect automatically)."),
    ("NormalizeRelayOrigin", re.compile(r"\bNormalizeRelayOrigin\b"), "Remove internal Go function name 'NormalizeRelayOrigin' and explain the URL behavior in plain terms."),
    ("d51e721", re.compile(r"\bd51e721\b", re.IGNORECASE), "Replace raw commit hash 'd51e721' with a user-facing version/compatibility explanation."),
    ("尚未全部完成原生验收", re.compile(r"尚未全部完成原生验收"), "Remove internal QA acceptance disclaimer from user documentation."),
    ("持续完善验收", re.compile(r"持续完善验收"), "Remove internal QA acceptance disclaimer from user documentation."),
    ("进程级验收仅在主机平台运行", re.compile(r"进程级验收仅在主机平台运行"), "Remove internal test-runner status note from user documentation."),
]

MENU_ARROW_PATTERNS: list[re.Pattern[str]] = [
    re.compile(
        r"(?:设置|偏好设置|系统设置|设备管理|历史|插件|隐私|同步|存储与备份|存储|诊断与隐私|支持|常规|通用|外部渠道|菜单)"
        r"(?:\*\*|」|》|\")?\s*>\s*(?:\*\*|「|《|\")?[\u4e00-\u9fffA-Za-z]"
    ),
    re.compile(
        r"(?:\*\*|「)[\u4e00-\u9fff][\u4e00-\u9fffA-Za-z0-9 /&-]{0,20}(?:\*\*|」)\s*>\s*"
        r"(?:\*\*|「)[\u4e00-\u9fff]"
    ),
    re.compile(
        r"\b(?:Settings|Preferences|System Settings|Devices|Plugins|History|Privacy|Sync|Storage|Diagnostics|Support|General)"
        r"(?:\*\*|\"|')?\s*>\s*(?:\*\*|\"|')?[A-Z]"
    ),
    re.compile(
        r"\*\*[A-Z][A-Za-z0-9 /&()-]{1,28}\*\*\s*>\s*\*\*[A-Z][A-Za-z0-9 /&()-]{1,28}\*\*"
    ),
]

TERM_DRIFT_PATTERNS: list[tuple[str, re.Pattern[str], str]] = [
    ("快速传送", re.compile(r"快速传送"), "Use the standard Chinese feature name '临时传输' instead of '快速传送'."),
]


def save_json(path: Path, data: object) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def iso_week_now() -> str:
    iso = datetime.now(timezone.utc).isocalendar()
    return f"{iso.year}-W{iso.week:02d}"


def utc_now_iso() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def repo_rel(path: Path, base_dir: Path) -> str:
    try:
        return path.resolve().relative_to(base_dir.resolve()).as_posix()
    except ValueError:
        return path.as_posix()


def strip_fenced_code_lines(src: str) -> list[str]:
    """Return lines with fenced code block interiors blanked out, preserving 1:1 line indices."""
    lines = src.splitlines()
    out: list[str] = []
    fence_char: str | None = None
    fence_len = 0
    for line in lines:
        trimmed = line.lstrip()
        if fence_char is None:
            m = FENCE_OPEN_RE.match(trimmed)
            if m:
                fence_char = m.group(1)[0]
                fence_len = len(m.group(1))
                out.append("")
                continue
            out.append(line)
        else:
            if re.match(rf"^{re.escape(fence_char)}{{{fence_len},}}\s*$", trimmed):
                fence_char = None
                fence_len = 0
            out.append("")
    return out


def strip_inline_code(text: str) -> str:
    """Replace inline code spans with spaces while preserving line positions."""
    return INLINE_CODE_RE.sub(lambda m: " " * len(m.group(0)), text)


def github_slug(text: str, occurrences: dict[str, int]) -> str:
    """Match github-slugger@2.0.0 slug generation."""
    out: list[str] = []
    for ch in text.lower():
        if ch == " ":
            out.append("-")
        elif ch in ("-", "_"):
            out.append(ch)
        elif unicodedata.category(ch)[0] in ("L", "M", "N"):
            out.append(ch)
    base = "".join(out)
    slug = base
    while slug in occurrences:
        occurrences[base] = occurrences.get(base, 0) + 1
        slug = f"{base}-{occurrences[base]}"
    occurrences[slug] = 0
    return slug


def extract_headings(path: Path) -> set[str]:
    src = path.read_text(encoding="utf-8")
    m = FRONTMATTER_RE.match(src)
    body = src[m.end() :] if m else src
    lines = strip_fenced_code_lines(body)
    occurrences: dict[str, int] = {}
    slugs: set[str] = set()
    for line in lines:
        hm = HEADING_RE.match(line)
        if not hm:
            continue
        text = hm.group(2)
        text = MD_LINK_TEXT_RE.sub(r"\1", text)
        text = re.sub(r"`([^`]+)`", r"\1", text)
        text = re.sub(r"\*\*([^*]+)\*\*", r"\1", text)
        text = re.sub(r"\*([^*]+)\*", r"\1", text)
        text = re.sub(r"(^|[^\w])_([^_]+)_(?=[^\w]|$)", r"\1\2", text)
        slugs.add(github_slug(text, occurrences))
    return slugs


def is_within(child: Path, parent: Path) -> bool:
    try:
        child.resolve().relative_to(parent.resolve())
        return True
    except ValueError:
        return False


def is_ui_heavy_page(rel_posix: str) -> bool:
    if rel_posix in UI_HEAVY_EXCLUDED:
        return False
    return rel_posix.startswith(UI_HEAVY_PREFIXES) or rel_posix in UI_HEAVY_EXACT


def is_ignored_url(url_text: str) -> bool:
    if any(tok in url_text for tok in ("<", ">", "{", "}", "...", "*", "$")):
        return True
    parsed = urllib.parse.urlparse(url_text if "://" in url_text else "https://" + url_text)
    host = (parsed.hostname or "").lower()
    if not host or "." not in host:
        # Ignore empty hosts and single-label internal hostnames (e.g. localhost, minio, unicd)
        return True
    if host in IGNORED_URL_HOSTS:
        return True
    if re.match(r"^(?:127\.|10\.|192\.168\.|172\.(?:1[6-9]|2\d|3[01])\.|0\.0\.0\.0$)", host):
        return True
    if host.endswith((".example.com", ".example.org", ".example.net", ".local", ".invalid", ".test")):
        return True
    return False


def is_cjk_dominant(text: str) -> bool:
    cjk_count = len(CJK_RE.findall(text))
    return cjk_count >= 12 and (cjk_count / max(len(text), 1)) >= 0.20


def is_meta_slug_entry(entry: object) -> bool:
    if not isinstance(entry, str):
        return False
    s = entry.strip()
    if not s:
        return False
    # Fumadocs separators "---Title---", rest spreads "...", or external links "[Name](url)"
    if (s.startswith("---") and s.endswith("---")) or s == "..." or s.startswith("..."):
        return False
    if s.startswith("[") and "](" in s:
        return False
    return True


def clean_visible_text(text: str) -> str:
    s = HTML_COMMENT_RE.sub("", text)
    s = MD_IMAGE_FULL_RE.sub("", s)
    s = MD_LINK_TEXT_RE.sub(r"\1", s)
    s = INLINE_HTML_TAG_RE.sub("", s)
    s = s.replace("**", "").replace("`", "")
    s = re.sub(r"\s+", " ", s)
    return s.strip()


def make_finding(
    *,
    source: str,
    rule: str,
    severity: str,
    category: str,
    file: str,
    line: int,
    title: str,
    evidence: str,
    fix: str,
) -> dict[str, object]:
    return {
        "source": source,
        "rule": rule,
        "severity": severity,
        "category": category,
        "file": file,
        "line": int(line),
        "title": title,
        "evidence": evidence,
        "fix": fix,
    }


def parse_check_docs_log(log_path: Path, exit_code: int) -> tuple[dict[str, object], list[dict[str, object]]]:
    text = log_path.read_text(encoding="utf-8", errors="replace") if log_path.exists() else ""
    errors: list[str] = []
    warnings: list[str] = []
    section: str | None = None
    for raw_line in text.splitlines():
        stripped = raw_line.strip()
        if stripped == "Errors:":
            section = "errors"
            continue
        if stripped == "Warnings:":
            section = "warnings"
            continue
        if not stripped or re.match(r"^\d+\s+error\(s\)\.$", stripped):
            section = None
            continue
        if section == "errors":
            errors.append(stripped)
        elif section == "warnings":
            warnings.append(stripped)

    findings: list[dict[str, object]] = []
    if exit_code != 0:
        if errors:
            for err in errors:
                file_path = "docs-site/scripts/check-docs.mjs"
                m = re.match(r"^(?:mirror:\s*)?((?:zh|en)/[^\s:]+\.mdx)\b", err)
                if m:
                    file_path = f"docs-site/content/docs/{m.group(1)}"
                findings.append(
                    make_finding(
                        source="check-docs",
                        rule="check-docs-error",
                        severity="P0",
                        category="structure",
                        file=file_path,
                        line=0,
                        title="check:docs failed",
                        evidence=err[:400],
                        fix="Resolve the error reported by `cd docs-site && bun run check:docs`.",
                    )
                )
        else:
            tail = " | ".join(line.strip() for line in text.splitlines()[-5:] if line.strip())
            findings.append(
                make_finding(
                    source="check-docs",
                    rule="check-docs-error",
                    severity="P0",
                    category="structure",
                    file="docs-site/scripts/check-docs.mjs",
                    line=0,
                    title=f"check:docs exited with code {exit_code}",
                    evidence=(tail or f"bun run check:docs exited with status {exit_code}")[:400],
                    fix="Inspect check-docs.log and fix the failing docs-site consistency check.",
                )
            )
    meta = {
        "exit_code": exit_code,
        "error_count": len(errors),
        "warning_count": len(warnings),
        "errors": errors,
        "warnings": warnings,
    }
    return meta, findings


def scan_docs_site(
    docs_site_dir: Path,
    *,
    long_sentence_chars: int = 130,
    dense_paragraph_chars: int = 280,
    check_docs_log: Path | None = None,
    check_docs_exit: int = 0,
) -> dict[str, object]:
    """Run all deterministic mechanical checks over docs-site/."""
    site_dir = docs_site_dir.resolve()
    base_dir = site_dir.parent
    docs_root = site_dir / "content" / "docs"
    public_root = site_dir / "public"
    docs_images_root = public_root / "images" / "docs"

    findings: list[dict[str, object]] = []
    heading_cache: dict[Path, set[str]] = {}

    def headings_for(path: Path) -> set[str]:
        if path not in heading_cache:
            heading_cache[path] = extract_headings(path)
        return heading_cache[path]

    lang_mdx: dict[str, set[str]] = {}
    lang_meta: dict[str, dict[str, Path]] = {}
    for lang in LANGS:
        lang_dir = docs_root / lang
        if not lang_dir.is_dir():
            lang_mdx[lang] = set()
            lang_meta[lang] = {}
            continue
        lang_mdx[lang] = {
            p.relative_to(lang_dir).as_posix()
            for p in sorted(lang_dir.rglob("*.mdx"))
            if p.is_file()
        }
        lang_meta[lang] = {
            p.relative_to(lang_dir).as_posix(): p
            for p in sorted(lang_dir.rglob("meta.json"))
            if p.is_file()
        }

    # 1) zh/en mirror checks (.mdx)
    for lang, other in (("zh", "en"), ("en", "zh")):
        for rel in sorted(lang_mdx[lang] - lang_mdx[other]):
            findings.append(
                make_finding(
                    source="mechanical",
                    rule="mirror-missing",
                    severity="P0",
                    category="parity",
                    file=repo_rel(docs_root / lang / rel, base_dir),
                    line=0,
                    title=f"Missing {other}/ mirror for {lang}/{rel}",
                    evidence=f"{lang}/{rel} exists, but {other}/{rel} is missing.",
                    fix=f"Add the matching {other}/{rel} page to keep zh/en documentation in 1:1 parity.",
                )
            )

    # 2) meta.json mirror, alignment, and target verification
    for lang, other in (("zh", "en"), ("en", "zh")):
        for rel_meta in sorted(set(lang_meta[lang]) - set(lang_meta[other])):
            findings.append(
                make_finding(
                    source="mechanical",
                    rule="meta-mirror-missing",
                    severity="P0",
                    category="parity",
                    file=repo_rel(lang_meta[lang][rel_meta], base_dir),
                    line=0,
                    title=f"Missing {other}/ mirror for {lang}/{rel_meta}",
                    evidence=f"{lang}/{rel_meta} exists, but {other}/{rel_meta} is missing.",
                    fix=f"Create the paired {other}/{rel_meta} navigation metadata file.",
                )
            )

    meta_slugs_by_lang: dict[str, dict[str, list[str]]] = {"zh": {}, "en": {}}
    for lang in LANGS:
        for rel_meta, meta_path in sorted(lang_meta[lang].items()):
            file_rel = repo_rel(meta_path, base_dir)
            try:
                data = json.loads(meta_path.read_text(encoding="utf-8"))
            except json.JSONDecodeError as exc:
                findings.append(
                    make_finding(
                        source="mechanical",
                        rule="meta-invalid-json",
                        severity="P0",
                        category="structure",
                        file=file_rel,
                        line=exc.lineno or 1,
                        title="Invalid JSON in meta.json",
                        evidence=str(exc),
                        fix="Fix the JSON syntax error in meta.json.",
                    )
                )
                continue

            pages = data.get("pages")
            if not isinstance(pages, list):
                continue
            slugs = [str(p).strip() for p in pages if is_meta_slug_entry(p)]
            meta_slugs_by_lang[lang][rel_meta] = slugs
            meta_dir = meta_path.parent

            # Check every listed page exists
            for slug in slugs:
                if (
                    (meta_dir / f"{slug}.mdx").is_file()
                    or (meta_dir / slug / "index.mdx").is_file()
                    or (meta_dir / slug / "meta.json").is_file()
                    or (meta_dir / slug).is_dir()
                ):
                    continue
                findings.append(
                    make_finding(
                        source="mechanical",
                        rule="meta-page-missing-file",
                        severity="P0",
                        category="structure",
                        file=file_rel,
                        line=0,
                        title=f"meta.json lists missing page '{slug}'",
                        evidence=f"'{slug}' in {lang}/{rel_meta} has no matching .mdx file or subdirectory.",
                        fix=f"Create '{slug}.mdx' or remove '{slug}' from {lang}/{rel_meta}.",
                    )
                )

            # Check direct .mdx files in this directory are registered in meta.json
            slug_set = set(slugs)
            for mdx_file in sorted(meta_dir.glob("*.mdx")):
                stem = mdx_file.stem
                if stem not in slug_set:
                    findings.append(
                        make_finding(
                            source="mechanical",
                            rule="meta-unlisted-page",
                            severity="P1",
                            category="structure",
                            file=repo_rel(mdx_file, base_dir),
                            line=0,
                            title=f"Page '{stem}' is not listed in meta.json",
                            evidence=f"{lang}/{mdx_file.relative_to(docs_root / lang).as_posix()} is missing from {lang}/{rel_meta} pages.",
                            fix=f"Add '{stem}' to the 'pages' array in {lang}/{rel_meta}.",
                        )
                    )

    # Compare zh/en meta.json pages alignment
    common_metas = sorted(set(meta_slugs_by_lang["zh"]) & set(meta_slugs_by_lang["en"]))
    for rel_meta in common_metas:
        zh_pages = meta_slugs_by_lang["zh"][rel_meta]
        en_pages = meta_slugs_by_lang["en"][rel_meta]
        zh_set, en_set = set(zh_pages), set(en_pages)
        if zh_set != en_set:
            only_zh = sorted(zh_set - en_set)
            only_en = sorted(en_set - zh_set)
            details = []
            if only_zh:
                details.append(f"only in zh: {', '.join(only_zh)}")
            if only_en:
                details.append(f"only in en: {', '.join(only_en)}")
            findings.append(
                make_finding(
                    source="mechanical",
                    rule="meta-pages-mismatch",
                    severity="P0",
                    category="parity",
                    file=repo_rel(lang_meta["zh"][rel_meta], base_dir),
                    line=0,
                    title=f"zh/en meta.json pages mismatch in {rel_meta}",
                    evidence="; ".join(details),
                    fix="Align the 'pages' entries in both zh and en meta.json files.",
                )
            )
        elif zh_pages != en_pages:
            findings.append(
                make_finding(
                    source="mechanical",
                    rule="meta-pages-order",
                    severity="P1",
                    category="parity",
                    file=repo_rel(lang_meta["zh"][rel_meta], base_dir),
                    line=0,
                    title=f"zh/en meta.json page order differs in {rel_meta}",
                    evidence=f"zh={zh_pages} vs en={en_pages}",
                    fix="Keep the sidebar page order identical across zh and en meta.json.",
                )
            )

    referenced_images: set[str] = set()
    scanned_pages: list[str] = []

    def check_relative_target(
        *,
        lang: str,
        file_path: Path,
        file_rel: str,
        line_no: int,
        target: str,
        anchor: str | None,
        rule_missing: str,
        kind: str,
    ) -> None:
        lang_root = docs_root / lang
        raw = Path(os.path.normpath(str(file_path.parent / target)))
        candidates: list[Path] = []
        if raw.suffix == ".mdx":
            candidates.append(raw)
        else:
            trimmed = Path(str(raw).rstrip("/"))
            candidates.append(Path(str(trimmed) + ".mdx"))
            candidates.append(trimmed / "index.mdx")

        if not any(is_within(c, lang_root) for c in candidates):
            findings.append(
                make_finding(
                    source="mechanical",
                    rule="link-cross-locale",
                    severity="P1",
                    category="links",
                    file=file_rel,
                    line=line_no,
                    title=f"{kind} escapes '{lang}/' tree",
                    evidence=f"{kind} target '{target}' resolves outside docs/{lang}/.",
                    fix="Keep relative links within the same language tree.",
                )
            )
            return

        resolved: Path | None = None
        for cand in candidates:
            if is_within(cand, lang_root) and cand.is_file():
                resolved = cand
                break

        if resolved is None:
            findings.append(
                make_finding(
                    source="mechanical",
                    rule=rule_missing,
                    severity="P0",
                    category="links",
                    file=file_rel,
                    line=line_no,
                    title=f"Broken {kind}: {target}",
                    evidence=f"Target '{target}' does not resolve to an existing .mdx page.",
                    fix="Update the relative path to point to an existing page in the same locale.",
                )
            )
            return

        if anchor:
            slugs = headings_for(resolved)
            decoded = urllib.parse.unquote(anchor)
            if anchor not in slugs and decoded not in slugs:
                target_rel = resolved.relative_to(docs_root).as_posix()
                findings.append(
                    make_finding(
                        source="mechanical",
                        rule="broken-anchor",
                        severity="P0",
                        category="links",
                        file=file_rel,
                        line=line_no,
                        title=f"Broken anchor #{anchor}",
                        evidence=f"Anchor '#{anchor}' does not exist in {target_rel}.",
                        fix=f"Update '#{anchor}' to match an existing heading slug in {target_rel}.",
                    )
                )

    def check_image_ref(file_rel: str, line_no: int, raw_img: str) -> None:
        clean = re.split(r"[?#]", raw_img, maxsplit=1)[0]
        if not clean.startswith("/images/"):
            return
        referenced_images.add(clean)
        img_file = (public_root / clean.lstrip("/")).resolve()
        if not is_within(img_file, public_root) or not img_file.is_file():
            findings.append(
                make_finding(
                    source="mechanical",
                    rule="broken-image",
                    severity="P0",
                    category="images",
                    file=file_rel,
                    line=line_no,
                    title=f"Missing image asset: {clean}",
                    evidence=f"Referenced image '{clean}' does not exist under docs-site/public/.",
                    fix="Fix the image path or commit the real screenshot under docs-site/public/images/docs/.",
                )
            )

    # 3) Per-page checks
    for lang in LANGS:
        for rel in sorted(lang_mdx[lang]):
            file_path = docs_root / lang / rel
            file_rel = repo_rel(file_path, base_dir)
            scanned_pages.append(f"{lang}/{rel}")
            src = file_path.read_text(encoding="utf-8")
            lines_no_fence = strip_fenced_code_lines(src)
            text_no_fence = "\n".join(lines_no_fence)
            prose_lines = [strip_inline_code(line) for line in lines_no_fence]
            prose_text = "\n".join(prose_lines)

            # Determine frontmatter end line (1-based exclusive)
            fm_end_line = 0
            fm_match = FRONTMATTER_RE.match(src)
            if fm_match:
                fm_end_line = src[: fm_match.end()].count("\n")

            page_image_count = 0

            # Card tags can span multiple lines
            for m in CARD_TAG_RE.finditer(prose_text):
                href_m = HREF_ATTR_RE.search(m.group(0))
                if not href_m:
                    continue
                href = href_m.group(1) or href_m.group(2) or ""
                if not href.startswith(("./", "../")):
                    continue
                line_no = prose_text.count("\n", 0, m.start()) + 1
                if "#" in href:
                    target, anchor = href.split("#", 1)
                else:
                    target, anchor = href, None
                check_relative_target(
                    lang=lang,
                    file_path=file_path,
                    file_rel=file_rel,
                    line_no=line_no,
                    target=target,
                    anchor=anchor,
                    rule_missing="broken-card-link",
                    kind="<Card href>",
                )

            # Line-by-line mechanical checks
            for idx, (raw_line, prose_line) in enumerate(zip(lines_no_fence, prose_lines), start=1):
                if idx <= fm_end_line:
                    continue

                # Unfilled screenshot placeholders
                pm = PLACEHOLDER_RE.search(raw_line)
                if pm:
                    findings.append(
                        make_finding(
                            source="mechanical",
                            rule="screenshot-placeholder",
                            severity="P0",
                            category="images",
                            file=file_rel,
                            line=idx,
                            title="Unfilled screenshot placeholder",
                            evidence=f"Found placeholder marker '{pm.group(0)}'.",
                            fix="Replace the placeholder with a real screenshot or plain-language UI steps.",
                        )
                    )

                # Bare autolinks <https://...>
                for bm in BARE_AUTOLINK_RE.finditer(prose_line):
                    findings.append(
                        make_finding(
                            source="mechanical",
                            rule="bare-autolink",
                            severity="P0",
                            category="links",
                            file=file_rel,
                            line=idx,
                            title=f"Bare autolink {bm.group(0)}",
                            evidence=f"MDX 3 parses '{bm.group(0)}' as JSX and fails the build.",
                            fix="Replace the bare autolink with a Markdown link [label](url).",
                        )
                    )

                # Relative Markdown links
                for lm in REL_LINK_RE.finditer(prose_line):
                    check_relative_target(
                        lang=lang,
                        file_path=file_path,
                        file_rel=file_rel,
                        line_no=idx,
                        target=lm.group(1),
                        anchor=lm.group(2),
                        rule_missing="broken-link",
                        kind="relative link",
                    )

                # Image references
                for im in MD_IMAGE_RE.finditer(prose_line):
                    page_image_count += 1
                    check_image_ref(file_rel, idx, im.group(1))
                for im in SRC_IMAGE_RE.finditer(prose_line):
                    img_url = im.group(1) or im.group(2) or ""
                    page_image_count += 1
                    check_image_ref(file_rel, idx, img_url)

                # Unlinked backtick URLs (outside `[`...`](...)`)
                for cm in INLINE_CODE_RE.finditer(raw_line):
                    code_val = cm.group(2).strip()
                    if not STANDALONE_URL_RE.match(code_val):
                        continue
                    if is_ignored_url(code_val):
                        continue
                    before = raw_line[: cm.start()]
                    after = raw_line[cm.end() :]
                    if before.endswith("[") and after.startswith("]("):
                        continue
                    findings.append(
                        make_finding(
                            source="mechanical",
                            rule="backtick-url",
                            severity="P1",
                            category="links",
                            file=file_rel,
                            line=idx,
                            title=f"Unlinked backtick URL `{code_val}`",
                            evidence=f"URL/domain `{code_val}` is rendered as inline code instead of a clickable link.",
                            fix=f"Convert `{code_val}` into a clickable Markdown link.",
                        )
                    )

                # Internal dev-jargon leaks
                for label, pat, fix_msg in DEV_LEAK_PATTERNS:
                    if pat.search(raw_line):
                        findings.append(
                            make_finding(
                                source="mechanical",
                                rule="dev-jargon-leak",
                                severity="P1",
                                category="jargon",
                                file=file_rel,
                                line=idx,
                                title=f"Internal dev/QA jargon leak: {label}",
                                evidence=f"Line contains internal term '{label}': {raw_line.strip()[:160]}",
                                fix=fix_msg,
                            )
                        )

                # UI menu arrow inconsistency (> vs →)
                line_for_arrow = re.sub(r"^\s*(?:>\s*)+", "", prose_line)
                line_for_arrow = INLINE_HTML_TAG_RE.sub("", line_for_arrow)
                for pat in MENU_ARROW_PATTERNS:
                    am = pat.search(line_for_arrow)
                    if am:
                        findings.append(
                            make_finding(
                                source="mechanical",
                                rule="menu-arrow-inconsistency",
                                severity="P2",
                                category="terminology",
                                file=file_rel,
                                line=idx,
                                title="UI menu path uses '>' instead of '→'",
                                evidence=f"Matched '{am.group(0).strip()}' using '>' as menu separator.",
                                fix="Replace '>' with '→' in UI navigation paths for consistency.",
                            )
                        )
                        break

                # Known term drift
                for bad_term, pat, fix_msg in TERM_DRIFT_PATTERNS:
                    if pat.search(raw_line):
                        findings.append(
                            make_finding(
                                source="mechanical",
                                rule="term-drift",
                                severity="P1",
                                category="terminology",
                                file=file_rel,
                                line=idx,
                                title=f"Outdated term '{bad_term}'",
                                evidence=f"Found '{bad_term}' in: {raw_line.strip()[:160]}",
                                fix=fix_msg,
                            )
                        )

            # UI-heavy page with 0 screenshots or Mermaid diagrams
            has_mermaid = bool(MERMAID_BLOCK_RE.search(src))
            if is_ui_heavy_page(rel) and page_image_count == 0 and not has_mermaid:
                findings.append(
                    make_finding(
                        source="mechanical",
                        rule="missing-ui-screenshot",
                        severity="P2",
                        category="images",
                        file=file_rel,
                        line=0,
                        title="UI-heavy page has 0 screenshots",
                        evidence=f"{lang}/{rel} is in a UI-focused section but embeds 0 images or diagrams.",
                        fix="Add real UI screenshot(s) under docs-site/public/images/docs/ where visual steps help beginners (never fabricate screenshots).",
                    )
                )

            # Long Chinese sentences & dense paragraphs (prose outside code/tables/JSX)
            _scan_readability_blocks(
                lines_no_fence=lines_no_fence,
                fm_end_line=fm_end_line,
                file_rel=file_rel,
                long_sentence_chars=long_sentence_chars,
                dense_paragraph_chars=dense_paragraph_chars,
                findings=findings,
            )

    # 4) Orphan images under docs-site/public/images/docs/
    if docs_images_root.is_dir():
        for img_path in sorted(docs_images_root.rglob("*")):
            rel_parts = img_path.relative_to(docs_images_root).parts
            if not img_path.is_file() or any(part.startswith(".") for part in rel_parts):
                continue
            web_path = "/" + img_path.relative_to(public_root).as_posix()
            if web_path not in referenced_images:
                findings.append(
                    make_finding(
                        source="mechanical",
                        rule="orphan-image",
                        severity="P2",
                        category="images",
                        file=repo_rel(img_path, base_dir),
                        line=0,
                        title=f"Unused orphan image: {web_path}",
                        evidence=f"{web_path} is not referenced by any zh/ or en/ documentation page.",
                        fix="Embed this screenshot in the relevant page or remove the obsolete image file.",
                    )
                )

    check_docs_meta: dict[str, object] | None = None
    if check_docs_log is not None:
        check_docs_meta, check_docs_findings = parse_check_docs_log(check_docs_log, check_docs_exit)
        findings.extend(check_docs_findings)

    return {
        "generated_at": utc_now_iso(),
        "docs_site": repo_rel(site_dir, base_dir),
        "thresholds": {
            "long_sentence_chars": long_sentence_chars,
            "dense_paragraph_chars": dense_paragraph_chars,
        },
        "stats": {
            "zh_pages": len(lang_mdx["zh"]),
            "en_pages": len(lang_mdx["en"]),
            "total_pages": len(scanned_pages),
            "referenced_images": len(referenced_images),
            "finding_count": len(findings),
        },
        "check_docs": check_docs_meta,
        "scanned_pages": scanned_pages,
        "findings": findings,
    }


def _scan_readability_blocks(
    *,
    lines_no_fence: list[str],
    fm_end_line: int,
    file_rel: str,
    long_sentence_chars: int,
    dense_paragraph_chars: int,
    findings: list[dict[str, object]],
) -> None:
    en_dense_threshold = int(dense_paragraph_chars * 2.2)
    in_html_comment = False
    para_lines: list[tuple[int, str]] = []

    def flush_paragraph() -> None:
        if not para_lines:
            return
        start_line = para_lines[0][0]
        joined = " ".join(text for _, text in para_lines)
        visible = clean_visible_text(joined)
        para_lines.clear()
        if not visible:
            return

        # Dense paragraph check
        cjk_dominant = is_cjk_dominant(visible)
        threshold = dense_paragraph_chars if cjk_dominant else en_dense_threshold
        if len(visible) >= threshold:
            findings.append(
                make_finding(
                    source="mechanical",
                    rule="dense-paragraph",
                    severity="P2",
                    category="readability",
                    file=file_rel,
                    line=start_line,
                    title=f"Dense paragraph ({len(visible)} chars)",
                    evidence=f"Paragraph starting at line {start_line} has {len(visible)} visible chars (threshold {threshold}): {visible[:120]}...",
                    fix="Split this dense block into shorter paragraphs, bullet points, or numbered steps.",
                )
            )

        # Ultra-long Chinese sentences check (only on genuinely Chinese sentences)
        if cjk_dominant:
            for sent in SENTENCE_SPLIT_RE.split(visible):
                s = sent.strip()
                if len(s) >= long_sentence_chars and is_cjk_dominant(s):
                    findings.append(
                        make_finding(
                            source="mechanical",
                            rule="long-zh-sentence",
                            severity="P1",
                            category="readability",
                            file=file_rel,
                            line=start_line,
                            title=f"Overly long Chinese sentence ({len(s)} chars)",
                            evidence=f"Single sentence has {len(s)} chars (>= {long_sentence_chars}): {s[:120]}...",
                            fix="Break this sentence into 2-3 shorter, direct sentences or a bulleted list.",
                        )
                    )

    for idx, line in enumerate(lines_no_fence, start=1):
        if idx <= fm_end_line:
            continue
        stripped = line.strip()

        if in_html_comment:
            if "-->" in stripped:
                in_html_comment = False
            continue
        if stripped.startswith("<!--"):
            flush_paragraph()
            if "-->" not in stripped:
                in_html_comment = True
            continue

        # Structural boundaries that break paragraphs and are excluded from prose checks
        if (
            not stripped
            or stripped.startswith("#")
            or stripped.startswith("|")
            or re.match(r"^[-*_]{3,}\s*$", stripped)
            or JSX_TAG_LINE_RE.match(stripped)
            or JSX_ATTR_ONLY_RE.match(stripped)
            or stripped.startswith("<img ")
            or stripped.startswith("<Card ")
            or stripped.startswith("![")
        ):
            flush_paragraph()
            continue

        # Treat each list item as its own logical block so bullets aren't glued into one giant paragraph
        if LIST_PREFIX_RE.match(line):
            flush_paragraph()
            para_lines.append((idx, LIST_PREFIX_RE.sub("", line, count=1).strip()))
            continue

        # Strip blockquote prefix '>' for prose readability inside blockquotes
        content_line = re.sub(r"^\s*(?:>\s*)+", "", line).strip()
        if not content_line:
            flush_paragraph()
            continue
        para_lines.append((idx, content_line))

    flush_paragraph()


def _sanitize_llm_text(value: object, max_len: int) -> str:
    if not isinstance(value, str):
        return ""
    cleaned = re.sub(r"[\x00-\x1f\x7f]+", " ", value).strip()
    cleaned = cleaned.replace("<!--", "").replace("-->", "")
    cleaned = re.sub(r"\s+", " ", cleaned)
    return cleaned[:max_len]


def _llm_response_schema() -> dict[str, object]:
    def obj(props: dict[str, object]) -> dict[str, object]:
        return {
            "type": "object",
            "properties": props,
            "required": list(props),
            "additionalProperties": False,
        }

    finding_props: dict[str, object] = {
        "severity": {"type": "string", "enum": ["P0", "P1", "P2"]},
        "category": {"type": "string", "enum": list(LLM_CATEGORIES)},
        "file": {"type": "string"},
        "line": {"type": "integer"},
        "title": {"type": "string"},
        "evidence": {"type": "string"},
        "fix": {"type": "string"},
    }
    return obj(
        {
            "reviewed_pages": {"type": "array", "items": {"type": "string"}},
            "summary": {"type": "string"},
            "findings": {"type": "array", "items": obj(finding_props)},
        }
    )


def _call_responses_api(
    *,
    endpoint: str,
    api_key: str,
    model: str,
    instructions: str,
    payload: dict[str, object],
    schema: dict[str, object],
) -> dict[str, object]:
    request_body = {
        "model": model,
        "store": False,
        "instructions": instructions,
        "input": json.dumps(payload, ensure_ascii=False),
        "text": {
            "format": {
                "type": "json_schema",
                "name": "docs_site_audit",
                "strict": True,
                "schema": schema,
            }
        },
    }
    req = urllib.request.Request(
        endpoint,
        data=json.dumps(request_body).encode("utf-8"),
        headers={
            "Authorization": f"Bearer {api_key}",
            "Content-Type": "application/json",
        },
    )
    with urllib.request.urlopen(req, timeout=240) as resp:
        result = json.load(resp)
    if result.get("status") != "completed":
        raise RuntimeError(f"Incomplete LLM review response: status={result.get('status')!r}")
    texts = [
        content["text"]
        for message in result.get("output", [])
        if message.get("type") == "message"
        for content in message.get("content", [])
        if content.get("type") == "output_text"
    ]
    if len(texts) != 1:
        raise RuntimeError(f"Unexpected LLM output block count: {len(texts)}")
    return json.loads(texts[0])


def run_llm_review(
    out_dir: Path,
    docs_site_dir: Path,
    *,
    rubric_path: Path = HERE / "rubric.md",
    batch_char_budget: int = 80000,
) -> dict[str, object]:
    """Run optional LLM readability review using OpenAI Responses API."""
    api_key = (os.getenv("CODEX_API_KEY") or "").strip()
    if not api_key:
        print("Skipping LLM review: CODEX_API_KEY is not set.")
        skipped = {
            "generated_at": utc_now_iso(),
            "skipped": True,
            "reason": "CODEX_API_KEY is not set",
            "model": None,
            "reviewed_pages": [],
            "summary": "",
            "findings": [],
        }
        save_json(out_dir / "review.json", skipped)
        return skipped

    endpoint = (os.getenv("CODEX_API_ENDPOINT") or DEFAULT_ENDPOINT).strip()
    if not endpoint.startswith("https://"):
        raise RuntimeError("CODEX_API_ENDPOINT must start with https://")
    model = (os.getenv("CODEX_MODEL") or DEFAULT_MODEL).strip()
    instructions = rubric_path.read_text(encoding="utf-8")

    site_dir = docs_site_dir.resolve()
    base_dir = site_dir.parent
    docs_root = site_dir / "content" / "docs"

    mechanical_path = out_dir / "mechanical.json"
    mechanical_findings: list[dict[str, object]] = []
    if mechanical_path.is_file():
        mechanical_findings = json.loads(mechanical_path.read_text(encoding="utf-8")).get("findings", [])

    # Pair zh and en pages so the LLM can verify zh/en factual parity in the same request.
    rel_pages = sorted(
        {
            p.relative_to(docs_root / lang).as_posix()
            for lang in LANGS
            if (docs_root / lang).is_dir()
            for p in (docs_root / lang).rglob("*.mdx")
            if p.is_file()
        }
    )

    page_bundles: list[tuple[list[dict[str, object]], int]] = []
    line_counts: dict[str, int] = {}
    for rel in rel_pages:
        pair_entries: list[dict[str, object]] = []
        pair_chars = 0
        for lang in LANGS:
            path = docs_root / lang / rel
            if not path.is_file():
                continue
            file_rel = repo_rel(path, base_dir)
            raw_lines = path.read_text(encoding="utf-8").splitlines()
            line_counts[file_rel] = len(raw_lines)
            numbered = "\n".join(f"L{i:03d}: {line}" for i, line in enumerate(raw_lines, start=1))
            pair_entries.append(
                {
                    "page": f"{lang}/{rel}",
                    "file": file_rel,
                    "content": numbered,
                }
            )
            pair_chars += len(numbered)
        if pair_entries:
            page_bundles.append((pair_entries, pair_chars))

    # Pack paired pages into batches within batch_char_budget
    batches: list[list[dict[str, object]]] = []
    current_batch: list[dict[str, object]] = []
    current_chars = 0
    for entries, chars in page_bundles:
        if current_batch and current_chars + chars > batch_char_budget:
            batches.append(current_batch)
            current_batch = []
            current_chars = 0
        current_batch.extend(entries)
        current_chars += chars
    if current_batch:
        batches.append(current_batch)

    schema = _llm_response_schema()
    all_reviewed: list[str] = []
    summaries: list[str] = []
    validated_findings: list[dict[str, object]] = []

    for batch_idx, batch_pages in enumerate(batches, start=1):
        batch_files = {entry["file"] for entry in batch_pages}
        batch_mech = [f for f in mechanical_findings if f.get("file") in batch_files]
        payload = {
            "batch": f"{batch_idx}/{len(batches)}",
            "mechanical_findings": batch_mech,
            "pages": batch_pages,
        }
        print(f"Running LLM review batch {batch_idx}/{len(batches)} ({len(batch_pages)} files)...", flush=True)
        resp = _call_responses_api(
            endpoint=endpoint,
            api_key=api_key,
            model=model,
            instructions=instructions,
            payload=payload,
            schema=schema,
        )
        all_reviewed.extend(entry["page"] for entry in batch_pages)
        summary_text = _sanitize_llm_text(resp.get("summary"), 300)
        if summary_text:
            summaries.append(summary_text)
        for item in resp.get("findings", [])[:12]:
            file_val = _sanitize_llm_text(item.get("file"), 300)
            if file_val not in batch_files:
                continue  # reject fabricated file paths
            max_line = line_counts.get(file_val, 0)
            raw_line = item.get("line", 0)
            if not isinstance(raw_line, int) or raw_line < 0 or raw_line > max_line:
                continue  # reject fabricated out-of-range lines
            sev = item.get("severity")
            cat = item.get("category")
            if sev not in SEVERITY_ORDER or cat not in LLM_CATEGORIES:
                continue
            title = _sanitize_llm_text(item.get("title"), 140)
            evidence = _sanitize_llm_text(item.get("evidence"), 400)
            fix = _sanitize_llm_text(item.get("fix"), 400)
            if not (title and evidence and fix):
                continue
            validated_findings.append(
                make_finding(
                    source="llm",
                    rule=f"llm-{cat}",
                    severity=sev,
                    category=cat,
                    file=file_val,
                    line=raw_line,
                    title=title,
                    evidence=evidence,
                    fix=fix,
                )
            )

    review_data = {
        "generated_at": utc_now_iso(),
        "skipped": False,
        "reason": None,
        "model": model,
        "batches": len(batches),
        "reviewed_pages": all_reviewed,
        "summary": " ".join(summaries)[:600],
        "findings": validated_findings,
    }
    save_json(out_dir / "review.json", review_data)
    return review_data


def deduplicate_findings(
    mechanical_findings: list[dict[str, object]],
    llm_findings: list[dict[str, object]],
) -> list[dict[str, object]]:
    """Combine and deduplicate findings, preferring mechanical findings on identical locations."""
    result: list[dict[str, object]] = []
    seen_exact: set[tuple[str, int, str, str]] = set()
    mech_loc_cat: set[tuple[str, int, str]] = set()
    mech_p0_files: set[str] = set()

    for f in mechanical_findings:
        file_val = str(f.get("file", ""))
        line_val = int(f.get("line", 0))
        rule_val = str(f.get("rule", ""))
        cat_val = str(f.get("category", ""))
        title_norm = str(f.get("title", "")).strip().lower()
        key = (file_val, line_val, rule_val, title_norm)
        if key in seen_exact:
            continue
        if rule_val == "check-docs-error" and file_val in mech_p0_files:
            continue
        seen_exact.add(key)
        mech_loc_cat.add((file_val, line_val, cat_val))
        if f.get("severity") == "P0" and rule_val != "check-docs-error":
            mech_p0_files.add(file_val)
        result.append(f)

    for f in llm_findings:
        file_val = str(f.get("file", ""))
        line_val = int(f.get("line", 0))
        cat_val = str(f.get("category", ""))
        title_norm = str(f.get("title", "")).strip().lower()
        if (file_val, line_val, cat_val) in mech_loc_cat:
            continue
        key = (file_val, line_val, cat_val, title_norm)
        if key in seen_exact:
            continue
        seen_exact.add(key)
        result.append(f)

    result.sort(
        key=lambda item: (
            SEVERITY_ORDER.get(str(item.get("severity")), 9),
            str(item.get("file", "")),
            int(item.get("line", 0)),
            str(item.get("rule", "")),
            str(item.get("title", "")),
        )
    )
    return result


def compute_content_hash(findings: list[dict[str, object]]) -> str:
    canonical = [
        [
            str(f.get("severity", "")),
            str(f.get("category", "")),
            str(f.get("rule", "")),
            str(f.get("file", "")),
            int(f.get("line", 0)),
            str(f.get("title", "")),
        ]
        for f in findings
    ]
    digest = hashlib.sha256(json.dumps(canonical, ensure_ascii=False, separators=(",", ":")).encode("utf-8")).hexdigest()
    return digest[:12]


def generate_report(out_dir: Path, *, week: str | None = None) -> dict[str, object]:
    """Merge mechanical + optional LLM findings into report.md and issue.json."""
    mech_path = out_dir / "mechanical.json"
    if not mech_path.is_file():
        raise FileNotFoundError(f"Missing {mech_path}. Run `scan` first.")
    mechanical = json.loads(mech_path.read_text(encoding="utf-8"))

    review_path = out_dir / "review.json"
    review = json.loads(review_path.read_text(encoding="utf-8")) if review_path.is_file() else None

    findings = deduplicate_findings(
        mechanical.get("findings", []),
        (review or {}).get("findings", []),
    )

    week_str = week or iso_week_now()
    week_marker = f"<!-- docs-site-weekly-audit:{week_str} -->"
    content_hash = compute_content_hash(findings)
    hash_marker = f"<!-- docs-site-audit-hash:{content_hash} -->"

    counts = {
        "P0": sum(1 for f in findings if f["severity"] == "P0"),
        "P1": sum(1 for f in findings if f["severity"] == "P1"),
        "P2": sum(1 for f in findings if f["severity"] == "P2"),
        "total": len(findings),
    }
    has_findings = counts["total"] > 0

    stats = mechanical.get("stats", {})
    check_docs = mechanical.get("check_docs")
    if review is None:
        llm_status = "not run"
    elif review.get("skipped"):
        llm_status = f"skipped ({review.get('reason') or 'disabled'})"
    else:
        llm_status = f"completed ({review.get('model')}, {len(review.get('findings', []))} finding(s))"

    lines: list[str] = [
        week_marker,
        hash_marker,
        "",
        f"# docs-site Weekly Readability & Quality Audit ({week_str})",
        "",
        f"- **Scanned pages**: {stats.get('zh_pages', 0)} `zh` + {stats.get('en_pages', 0)} `en` ({stats.get('total_pages', 0)} total)",
        f"- **Findings**: **{counts['total']}** (`P0`: {counts['P0']}, `P1`: {counts['P1']}, `P2`: {counts['P2']})",
        f"- **LLM readability review**: {llm_status}",
    ]
    if check_docs is not None:
        cd_state = "PASS" if check_docs.get("exit_code") == 0 else f"FAIL (exit {check_docs.get('exit_code')})"
        lines.append(
            f"- **`bun run check:docs`**: {cd_state} "
            f"({check_docs.get('error_count', 0)} error(s), {check_docs.get('warning_count', 0)} warning(s))"
        )
    if review and not review.get("skipped") and review.get("summary"):
        lines.extend(["", f"> **AI summary**: {review['summary']}"])

    if not has_findings:
        lines.extend(
            [
                "",
                "All mechanical and readability checks passed with **0 findings**.",
            ]
        )
    else:
        section_titles = {
            "P0": "## P0 — Blockers (broken links/images, placeholders, mirror/parity errors)",
            "P1": "## P1 — High Priority (jargon leaks, backtick URLs, long sentences, term drift)",
            "P2": "## P2 — Polish & Readability (dense paragraphs, UI arrows, orphan/missing screenshots)",
        }
        for sev in ("P0", "P1", "P2"):
            group = [f for f in findings if f["severity"] == sev]
            if not group:
                continue
            lines.extend(["", section_titles[sev], ""])
            for idx, item in enumerate(group, start=1):
                loc = f"{item['file']}:{item['line']}" if item["line"] else str(item["file"])
                lines.append(
                    f"{idx}. **`{loc}`** (`{item['category']}` / `{item['rule']}`) — **{item['title']}**"
                )
                lines.append(f"   - **Evidence**: {item['evidence']}")
                lines.append(f"   - **Suggested fix**: {item['fix']}")

    lines.extend(
        [
            "",
            "---",
            "_Generated by `.agents/skills/unic-docs-site-audit/scripts/audit_docs_site.py`. "
            "Run `python3 .agents/skills/unic-docs-site-audit/scripts/audit_docs_site.py run --out .build/docs-site-audit --dry-run` locally to reproduce._",
        ]
    )

    body = "\n".join(lines) + "\n"
    # Keep comfortably under GitHub's 65,536-character issue body limit.
    max_body_chars = 60000
    if len(body) > max_body_chars:
        trunc_note = (
            "\n\n---\n"
            "_Report truncated to fit GitHub Issue size limits. Download the full `report.md` and "
            "`mechanical.json` from the GitHub Actions workflow artifacts._\n"
        )
        body = body[: max_body_chars - len(trunc_note)].rstrip() + trunc_note

    (out_dir / "report.md").write_text(body, encoding="utf-8")

    issue_payload = {
        "has_findings": has_findings,
        "week": week_str,
        "week_marker": week_marker,
        "content_hash": content_hash,
        "hash_marker": hash_marker,
        "counts": counts,
        "title": f"docs(docs-site): weekly readability & quality audit ({week_str})",
        "labels": [DEFAULT_LABEL, SECONDARY_LABEL],
        "body": body,
        "findings": findings,
    }
    save_json(out_dir / "issue.json", issue_payload)
    print(
        f"Report {week_str} (hash {content_hash}): "
        f"{counts['total']} finding(s) [P0={counts['P0']}, P1={counts['P1']}, P2={counts['P2']}]"
    )
    return issue_payload


def gh_api(repo: str, path: str, *, method: str = "GET", payload: dict[str, object] | None = None) -> object:
    cmd = ["gh", "api", "--method", method, f"repos/{repo}/{path}"]
    stdin_bytes: bytes | None = None
    if payload is not None:
        cmd.extend(["--input", "-"])
        stdin_bytes = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    output = subprocess.check_output(cmd, input=stdin_bytes, stderr=subprocess.PIPE)
    return json.loads(output.decode("utf-8")) if output.strip() else {}


def list_open_audit_issues(repo: str, label: str) -> list[dict[str, object]]:
    encoded_label = urllib.parse.quote(label, safe="")
    issues: list[dict[str, object]] = []
    for page in range(1, 21):
        rows = gh_api(repo, f"issues?state=open&labels={encoded_label}&per_page=100&page={page}")
        if not isinstance(rows, list):
            break
        for row in rows:
            if isinstance(row, dict) and "pull_request" not in row:
                issues.append(row)
        if len(rows) < 100:
            break
    return issues


def ensure_label_exists(repo: str, label: str) -> bool:
    encoded = urllib.parse.quote(label, safe="")
    try:
        gh_api(repo, f"labels/{encoded}", method="GET")
        return True
    except (subprocess.CalledProcessError, FileNotFoundError):
        pass
    try:
        gh_api(
            repo,
            "labels",
            method="POST",
            payload={
                "name": label,
                "color": "0e8a16",
                "description": "Weekly automated docs-site readability and quality audit",
            },
        )
        return True
    except (subprocess.CalledProcessError, FileNotFoundError):
        return False


def publish_issue(
    out_dir: Path,
    *,
    dry_run: bool = False,
    repo: str | None = None,
    primary_label: str = DEFAULT_LABEL,
) -> dict[str, object]:
    """Open a deduplicated GitHub issue when issue.json has findings."""
    issue_path = out_dir / "issue.json"
    if not issue_path.is_file():
        raise FileNotFoundError(f"Missing {issue_path}. Run `report` first.")
    issue = json.loads(issue_path.read_text(encoding="utf-8"))

    if not issue.get("has_findings"):
        print(f"Clean docs-site audit ({issue.get('week')}): 0 findings. Skipping issue creation.")
        return {"action": "clean", "url": None}

    target_repo = repo or os.getenv("GITHUB_REPOSITORY") or DEFAULT_REPO
    week_marker = str(issue["week_marker"])
    hash_marker = str(issue["hash_marker"])

    open_issues: list[dict[str, object]] = []
    try:
        open_issues = list_open_audit_issues(target_repo, primary_label)
    except (subprocess.CalledProcessError, FileNotFoundError) as exc:
        if dry_run:
            print(f"[dry-run] Skipping remote duplicate check ({exc}).")
        else:
            raise

    for existing in open_issues:
        existing_body = str(existing.get("body") or "")
        match_reason = None
        if week_marker in existing_body:
            match_reason = f"week marker {issue['week']}"
        elif hash_marker in existing_body:
            match_reason = f"content hash {issue['content_hash']}"
        if match_reason:
            url = existing.get("html_url")
            print(
                f"Duplicate skipped: open issue #{existing.get('number')} already matches "
                f"{match_reason}: {url}"
            )
            return {"action": "duplicate", "url": url, "number": existing.get("number")}

    requested_labels = list(issue.get("labels") or [primary_label, SECONDARY_LABEL])
    if primary_label not in requested_labels:
        requested_labels.insert(0, primary_label)

    if dry_run:
        print(
            f"[dry-run] Would create issue in {target_repo}: {issue['title']} "
            f"(labels={requested_labels}, findings={issue['counts']['total']})"
        )
        return {"action": "dry_run", "url": None}

    has_primary = ensure_label_exists(target_repo, primary_label)
    label_attempts: list[list[str]] = [requested_labels]
    if has_primary and requested_labels != [primary_label]:
        label_attempts.append([primary_label])
    label_attempts.append([])

    last_err: Exception | None = None
    for labels in label_attempts:
        payload: dict[str, object] = {
            "title": issue["title"],
            "body": issue["body"],
        }
        if labels:
            payload["labels"] = labels
        try:
            created = gh_api(target_repo, "issues", method="POST", payload=payload)
            url = created.get("html_url") if isinstance(created, dict) else None
            print(f"Created issue: {url}")
            return {"action": "created", "url": url, "labels": labels}
        except subprocess.CalledProcessError as exc:
            last_err = exc
            stderr_text = (exc.stderr or b"").decode("utf-8", errors="replace").lower()
            # Only fall back on label validation errors (e.g., 422 missing label); re-raise auth/network errors.
            if "label" not in stderr_text and "422" not in stderr_text:
                raise
    assert last_err is not None
    raise last_err


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)

    def add_common_out(p: argparse.ArgumentParser) -> None:
        p.add_argument("--out", type=Path, default=Path(".build/docs-site-audit"), help="Output directory")

    def add_scan_args(p: argparse.ArgumentParser) -> None:
        p.add_argument("--docs-site", type=Path, default=Path("docs-site"), help="Path to docs-site directory")
        p.add_argument("--long-sentence-chars", type=int, default=130, help="Chinese single-sentence length threshold")
        p.add_argument("--dense-paragraph-chars", type=int, default=280, help="Chinese dense paragraph length threshold")
        p.add_argument("--check-docs-log", type=Path, default=None, help="Optional captured output log from bun run check:docs")
        p.add_argument("--check-docs-exit", type=int, default=0, help="Exit code of bun run check:docs")

    p_scan = sub.add_parser("scan", help="Run deterministic mechanical scan")
    add_common_out(p_scan)
    add_scan_args(p_scan)

    p_review = sub.add_parser("review", help="Run optional LLM readability review")
    add_common_out(p_review)
    p_review.add_argument("--docs-site", type=Path, default=Path("docs-site"), help="Path to docs-site directory")
    p_review.add_argument("--rubric", type=Path, default=HERE / "rubric.md", help="Path to rubric.md")

    p_report = sub.add_parser("report", help="Render report.md and issue.json")
    add_common_out(p_report)
    p_report.add_argument("--week", type=str, default=None, help="Override ISO week (YYYY-Www)")

    p_publish = sub.add_parser("publish", help="Create deduplicated GitHub issue when findings exist")
    add_common_out(p_publish)
    p_publish.add_argument("--dry-run", action="store_true", help="Preview issue without creating it")
    p_publish.add_argument("--repo", type=str, default=None, help="GitHub repository (OWNER/REPO)")
    p_publish.add_argument("--label", type=str, default=DEFAULT_LABEL, help="Primary audit issue label")

    p_run = sub.add_parser("run", help="Run scan -> review -> report -> publish")
    add_common_out(p_run)
    add_scan_args(p_run)
    p_run.add_argument("--rubric", type=Path, default=HERE / "rubric.md", help="Path to rubric.md")
    p_run.add_argument("--week", type=str, default=None, help="Override ISO week (YYYY-Www)")
    p_run.add_argument("--dry-run", action="store_true", help="Preview issue without creating it")
    p_run.add_argument("--skip-llm", action="store_true", help="Skip optional LLM readability pass")
    p_run.add_argument("--repo", type=str, default=None, help="GitHub repository (OWNER/REPO)")
    p_run.add_argument("--label", type=str, default=DEFAULT_LABEL, help="Primary audit issue label")

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    out_dir: Path = args.out
    out_dir.mkdir(parents=True, exist_ok=True)

    if args.command == "scan":
        data = scan_docs_site(
            args.docs_site,
            long_sentence_chars=args.long_sentence_chars,
            dense_paragraph_chars=args.dense_paragraph_chars,
            check_docs_log=args.check_docs_log,
            check_docs_exit=args.check_docs_exit,
        )
        save_json(out_dir / "mechanical.json", data)
        print(
            f"Mechanical scan complete: {data['stats']['total_pages']} pages, "
            f"{data['stats']['finding_count']} finding(s)."
        )
        return 0

    if args.command == "review":
        run_llm_review(out_dir, args.docs_site, rubric_path=args.rubric)
        return 0

    if args.command == "report":
        generate_report(out_dir, week=args.week)
        return 0

    if args.command == "publish":
        publish_issue(out_dir, dry_run=args.dry_run, repo=args.repo, primary_label=args.label)
        return 0

    if args.command == "run":
        for stale in ("mechanical.json", "review.json", "report.md", "issue.json"):
            (out_dir / stale).unlink(missing_ok=True)
        mech = scan_docs_site(
            args.docs_site,
            long_sentence_chars=args.long_sentence_chars,
            dense_paragraph_chars=args.dense_paragraph_chars,
            check_docs_log=args.check_docs_log,
            check_docs_exit=args.check_docs_exit,
        )
        save_json(out_dir / "mechanical.json", mech)
        print(
            f"Mechanical scan complete: {mech['stats']['total_pages']} pages, "
            f"{mech['stats']['finding_count']} finding(s)."
        )
        if args.skip_llm:
            print("Skipping LLM review: --skip-llm requested.")
            save_json(
                out_dir / "review.json",
                {
                    "generated_at": utc_now_iso(),
                    "skipped": True,
                    "reason": "skipped via --skip-llm",
                    "model": None,
                    "reviewed_pages": [],
                    "summary": "",
                    "findings": [],
                },
            )
        else:
            run_llm_review(out_dir, args.docs_site, rubric_path=args.rubric)
        generate_report(out_dir, week=args.week)
        publish_issue(out_dir, dry_run=args.dry_run, repo=args.repo, primary_label=args.label)
        return 0

    parser.error(f"Unknown command: {args.command}")
    return 2


if __name__ == "__main__":
    sys.exit(main())
