"""Select a verbatim usage tip from the published build's documentation."""

import json
import os
from pathlib import Path
import re
import subprocess
from functools import cache


def terms(text):
    # Adjacent Han characters preserve useful matches without word segmentation.
    return set(re.findall(r"[a-z0-9]{3,}", text.lower())) | set(re.findall(r"(?=([\u3400-\u9fff]{2}))", text))


@cache
def passages(lang):
    root = Path("release-docs/docs-site/content/docs") / lang
    result = []
    for path in sorted(root.rglob("*.mdx")):
        slug = path.relative_to(root).with_suffix("").as_posix().removesuffix("/index")
        if slug == "index" or path.resolve() != path.absolute() or not re.fullmatch(r"[a-z0-9/-]+", slug):
            continue
        text = re.sub(r"\A---\n.*?\n---\n|```.*?```|<!--.*?-->", "", path.read_text(), flags=re.S)
        heading = ""
        for block in re.split(r"\n\s*\n", text.strip()):
            if block.startswith("#"):
                heading = block.lstrip("# ")
                continue
            # Keep prose and numbered steps. Do not repost MDX, links or mentions.
            if not 12 <= len(block) <= 650 or re.search(r"[<>@|\[\]]|https?://|#\d", block):
                continue
            result.append((terms(heading + " " + block), dict(page=slug, section=heading, steps=block)))
    return result


def guidance(release, issue, timeout):
    key = os.getenv("CODEX_API_KEY")
    endpoint = os.getenv("CODEX_API_ENDPOINT") or "https://api.openai.com/v1/responses"
    if not key or timeout < 1 or not endpoint.startswith("https://"):
        return ""
    chinese = re.search(r"[\u3400-\u9fff]", issue["title"])
    lang = "zh" if chinese else "en"
    # Only the public title and documentation leave the runner. The report body
    # helps rank local passages, but may contain logs and diagnostic details.
    title = terms(issue["title"])
    report = terms(issue.get("body", "")[:2000])
    ranked = [(3 * len(title & words) + len(report & words), doc) for words, doc in passages(lang)]
    options = [doc for score, doc in sorted(ranked, key=lambda row: -row[0])[:16] if score]
    if not options:
        return ""
    context = dict(release=release["tag_name"], title=issue["title"], passages=dict(enumerate(options, 1)))
    payload = dict(
        model=os.getenv("CODEX_MODEL") or "gpt-6-luna",
        store=False,
        instructions=Path(".github/prompts/release-issue-guidance.md").read_text(),
        input=json.dumps(context, ensure_ascii=False),
    )
    # curl expands the key from its environment. No shell, redirects or GitHub token.
    result = subprocess.run(
        [
            "curl",
            "-q",
            "--silent",
            "--fail",
            "--max-time",
            str(timeout),
            "--max-filesize",
            "1048576",
            "--variable",
            "%CODEX_API_KEY",
            "--expand-header",
            "Authorization: Bearer {{CODEX_API_KEY}}",
            "--json",
            "@-",
            endpoint,
        ],
        env={"PATH": os.environ["PATH"], "CODEX_API_KEY": key},
        input=json.dumps(payload),
        capture_output=True,
        text=True,
        timeout=timeout + 1,
        check=True,
    )
    response = json.loads(result.stdout)
    if response["status"] != "completed":
        return ""
    (answer,) = [
        part["text"].strip()
        for item in response["output"]
        if item["type"] == "message"
        for part in item["content"]
        if part["type"] == "output_text"
    ]
    if not re.fullmatch(r"[1-9][0-9]?", answer) or int(answer) > len(options):
        return ""
    doc = options[int(answer) - 1]
    host = "preview.docs.uniclipboard.app" if release["prerelease"] else "docs.uniclipboard.app"
    prefix = "zh/" if chinese else ""
    url = f"https://{host}/{prefix}{doc['page']}"
    caption = "使用说明（AI 选自文档）" if chinese else "How to use it (AI-selected documentation)"
    return f"\n\n**[{caption}]({url})**\n\n{doc['steps']}"
