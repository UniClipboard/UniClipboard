"""Render a Markdown coverage matrix from a frozen plan and optional scored answers."""

import argparse
import json
import re
import subprocess
from pathlib import Path


def changed_pages(base, scope):
    def paths(*args):
        output = subprocess.check_output(["git", *args, "-z", "--", *scope])
        return {name.decode() for name in output.split(b"\0") if name.endswith(b".md")}

    revision = subprocess.check_output(
        ["git", "rev-parse", "--verify", "--end-of-options", f"{base}^{{commit}}"], text=True
    ).strip()
    added = paths("diff", "--no-renames", "--name-only", "--diff-filter=A", revision)
    added.update(paths("ls-files", "--others", "--exclude-standard"))
    edited = paths("diff", "--no-renames", "--name-only", "--diff-filter=MT", revision)
    return added, edited


def cell(value):
    return value.replace("|", r"\|").replace("\n", " ")


def validate(plan, answers, added):
    if not isinstance(plan, dict) or not all(
        isinstance(plan.get(key, {}), dict) for key in ("pages", "reviewed", "rules")
    ):
        raise ValueError("Expected a plan with page and rule mappings")
    if answers is not None and not isinstance(answers, dict):
        raise ValueError("Expected an object keyed by question ID")
    pages = plan["pages"]
    reviewed = plan.get("reviewed", {})
    rules = plan["rules"]
    if pages.keys() & reviewed.keys():
        raise ValueError("A page cannot be both targeted and reviewed separately")
    for path, reason in reviewed.items():
        if path in added or not isinstance(reason, str) or not reason.strip():
            raise ValueError(f"Expected a minor edit with a reason: {path}")
    for path, ids in pages.items():
        if not isinstance(ids, list) or any(not re.fullmatch(r"[\w-]+", item) for item in ids):
            raise ValueError(f"Invalid question list for {path}")
    questions = {item for ids in pages.values() for item in ids}
    for name, ref in rules.items():
        if ref is None:
            continue
        match = re.fullmatch(r"([\w-]+)\.([1-5])", ref)
        if not match or match[1] not in questions:
            raise ValueError(f"Unknown question or assertion for {name}: {ref}")
    for question, answer in (answers or {}).items():
        if not isinstance(answer, dict) or question not in questions:
            raise ValueError(f"Unexpected answer for {question}")
        if not re.fullmatch(r"[01]{3,5}", answer["score"]):
            raise ValueError(f"Unexpected question or score: {question}")
        sources = answer["sources"]
        if not isinstance(sources, list) or not all(isinstance(path, str) for path in sources):
            raise ValueError(f"Expected cited paths for {question}")
    return questions


def render(plan, answers, added, edited):
    questions = validate(plan, answers, added)
    pages = plan["pages"]
    reviewed = plan.get("reviewed", {})
    rules = plan["rules"]
    targets = (added | edited | pages.keys()) - reviewed.keys()
    gaps = []
    cited = targeted = 0
    print("| Page | Change | Planned | Cited by planned questions | Other citations |")
    print("|---|---|---|---|---|")
    for path in sorted(targets):
        ids = pages.get(path, [])
        kind = "new" if path in added else "edited" if path in edited else "declared"
        sources = [key for key, answer in (answers or {}).items() if path in answer["sources"]]
        hits = [item for item in ids if item in sources]
        others = [item for item in sources if item not in ids]
        if not ids:
            gaps.append(f"No question for {path}")
        if answers is not None and not Path(path).is_file():
            gaps.append(f"Missing target {path}")
        cited += bool(sources)
        targeted += bool(hits)
        evidence = ", ".join(hits) or ("uncited" if answers is not None else "pending")
        print(
            f"| `{cell(path)}` | {kind} | {', '.join(ids) or 'unassigned'} "
            f"| {evidence} | {', '.join(others) or '—'} |"
        )
    if reviewed:
        print("\nMinor edits reviewed separately\n")
        for path, reason in sorted(reviewed.items()):
            print(f"- `{cell(path)}` — {cell(reason)}")

    print("\n| Rule | Assertion | Result |")
    print("|---|---|---|")
    for name, ref in rules.items():
        status = "pending"
        if ref is None:
            gaps.append(f"No assertion for {name}")
            status = "unassigned"
        elif answers is not None:
            question, number = ref.split(".")
            if question in answers:
                score = answers[question]["score"]
                if int(number) > len(score):
                    raise ValueError(f"Score lacks assertion {ref}")
                status = "hit" if score[int(number) - 1] == "1" else "miss"
            else:
                status = "unanswered"
        print(f"| {cell(name)} | {ref or '—'} | {status} |")

    print(f"\n{len(targets)} pages in scope, {len(questions)} questions, {len(rules)} rules.")
    if answers is not None:
        gaps.extend(f"Missing answer for {item}" for item in sorted(questions - answers.keys()))
        scores = "".join(answer["score"] for answer in answers.values())
        print(f"Pages cited {cited}/{len(targets)}, including {targeted} by planned questions.")
        print(f"Assertion hits {scores.count('1')}/{len(scores)}.")
    for gap in gaps:
        print(f"\n- {cell(gap)}")
    return int(bool(gaps))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True, help="Starting Git commit")
    parser.add_argument("--scope", action="append", help="Repository path to inspect, repeatable")
    parser.add_argument("--plan", type=Path, required=True)
    parser.add_argument("--results", type=Path, help="Scored answers from one run")
    args = parser.parse_args()
    scope = args.scope or ["docs/architecture", "docs/contracts"]
    try:
        plan = json.loads(args.plan.read_text(encoding="utf-8"))
        answers = json.loads(args.results.read_text(encoding="utf-8")) if args.results else None
        if args.results and answers is None:
            raise ValueError("Missing results")
        return render(plan, answers, *changed_pages(args.base, scope))
    except (KeyError, OSError, ValueError, TypeError, subprocess.CalledProcessError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    raise SystemExit(main())
