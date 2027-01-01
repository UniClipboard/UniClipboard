"""Validate the evidence behind a paired documentation recall experiment."""

import argparse
import collections
import hashlib
import json
import re
import statistics
import subprocess
from pathlib import Path

from lookup import anchors, documents, linked_text, links

QUOTAS = {"core": 12, "topic": 10, "history": 6, "negative": 6, "holdout": 6}
PHASES = ("red", "green")


def digest(data):
    return hashlib.sha256(data).hexdigest()


def read(path):
    return json.loads(path.read_text())


def save(path, value):
    with path.open("x") as handle:
        json.dump(value, handle, ensure_ascii=False, indent=2, sort_keys=True)
        handle.write("\n")


def ensure(condition, message):
    if not condition:
        raise ValueError(message)


def evidence(pages, facts):
    failures = []
    for key, fact in facts.items():
        if not fact["text"].strip() or fact["text"] not in pages.get(fact["page"], ""):
            failures.append(f"missing or changed evidence {key} in {fact['page']}")
    return failures


def structure(pages):
    paths = subprocess.check_output(
        ["git", "ls-files", "-co", "--exclude-standard", "-z", "*.md"], text=True).split("\0")
    living = set(pages) | {"AGENTS.md", "LESSONS.md"} | {
        name for name in paths if name.endswith("/CASES.md") and Path(name).is_file()}
    sizes = {name: len(Path(name).read_text().splitlines()) for name in living}
    oversized = {name: count for name, count in sizes.items() if count > 800}
    ensure(not oversized, f"oversized pages {oversized}")
    checked = 0
    sections = {}
    for name in paths:
        path = Path(name)
        if not path.is_file() or "archive" in path.parts or name.startswith(("node_modules/", "docs-site/")):
            continue
        for target, anchor in links(name, path.read_text().splitlines()):
            if name not in living and target not in pages:
                continue
            checked += 1
            ensure(Path(target).exists(), f"broken link {name} → {target}")
            if anchor and target.endswith(".md"):
                if target not in sections:
                    sections[target] = anchors(Path(target).read_text().splitlines())
                ensure(anchor in sections[target], f"broken anchor {name} → {target}#{anchor}")
    return {"living": len(living), "longest": max(sizes.values()), "links": checked}


def without_targets(text):
    return re.sub(r"\]\([^)\s]+\)", "]()", text)


def validate_answer_key(key, value, relative_path=False):
    ensure(isinstance(value, str) and re.fullmatch(r"[\w.\[\]{}/:-]+", value)
           and not re.fullmatch(r"\d+(?:\.\d+)?(?:[KMGT]?i?B|bytes?|ms|s|seconds?|分钟|秒|字节)", value)
           and not re.fullmatch(r"\d+(?:\.\.|-)\d+", value)
           and ("/" not in value or value.startswith("/") or relative_path),
           f"expected one short value without units, lists or ranges for {key}")


def literal_pattern(value):
    return rf"(?<![A-Za-z0-9_/]){re.escape(value)}(?![A-Za-z0-9_/])"


def check_literal(key, fact):
    pattern = literal_pattern(fact["value"])
    ensure(all(re.search(pattern, excerpt) for excerpt in (fact["text"], fact["proof"][1])),
           f"literal value missing from the document or independent source {key}")


def check_question(task):
    identifier, prompt = task["id"], task["prompt"]
    values = [fact["value"] for fact in task["facts"]]
    ensure(len(values) == len(set(values)), f"duplicate literal values in {identifier}")
    ensure(not any(re.search(literal_pattern(value), prompt) for fact in task["facts"]
                   for value in [fact["value"], *fact.get("aliases", [])]),
           f"literal answer in question {identifier}")
    position = 0
    labels = set()
    for field in task["fields"]:
        start = prompt.find(field, position)
        ensure(start >= 0, f"missing or reordered field in {identifier}")
        position = start + len(field)
        label = re.sub(r"\b(?:first|second|third|fourth|fifth|sixth|one|two|three|four|five|six)\b"
                       r"|第[一二三四五六七八九十\d]+[个项种]?|[0-9]+$", "", field.casefold())
        label = " ".join(label.split())
        ensure(label and label not in labels, f"indistinguishable or ordinal fields in {identifier}")
        labels.add(label)


def check_literal_holdouts(tasks):
    for task in tasks:
        if task["group"] != "holdout":
            continue
        check_question(task)
        for index, fact in enumerate(task["facts"], 1):
            check_literal(f"{task['id']}.{index}", fact)


def coverage(plan, before, after):
    questions = plan["questions"]
    identifiers = {question["id"] for question in questions}
    facts = {f"{question['id']}.{index}": fact for question in questions
             for index, fact in enumerate(question["facts"], 1)}
    ensure(len(identifiers) == len(questions) == len({task["prompt"] for task in questions}),
           "duplicate questions")
    ensure(collections.Counter(task["group"] for task in questions) == QUOTAS, "wrong quota")
    ensure(len(facts) >= 160, "insufficient assertions")
    ensure(set(plan["critical"]) <= identifiers and len(set(plan["critical"])) >= 12
           and len(set(plan["critical"])) == len(plan["critical"]),
           "insufficient high-risk tasks")
    ensure(all(re.fullmatch("[A-Za-z0-9_-]+", task["id"]) and task["prompt"].strip()
               and len(task["facts"]) == len(task["fields"]) >= 3
               and all(field.strip() for field in task["fields"]) for task in questions), "invalid question")
    ensure(plan["rules"] and set(plan["rules"]) == set(plan["corrections"])
           and all(key.strip() and target in facts for key, target in plan["rules"].items()),
           "missing correction assignment")
    for key, fact in facts.items():
        validate_answer_key(key, fact["value"], fact.get("format") == "path")
        values = [fact["value"]] + fact.get("aliases", [])
        ensure(all(value.strip() and not re.search(r"[@|\n]", value) for value in values)
               and fact["proof"] and fact["page"] in after, f"missing fact source or invalid answer {key}")
        ensure(all(page in before and text.strip() and text in before[page]
                   for page, text in fact.get("before", [])), f"missing baseline text {key}")
        ensure(all(text.strip() and text in after[fact["page"]] for text in fact.get("equivalent", [])),
               f"invalid alternate evidence {key}")
    changed = {path for path in before.keys() | after.keys() if before.get(path) != after.get(path)}
    reviewed = plan.get("reviewed", {})
    ensure(all(reason.strip() and name in before and name in after and name in changed
               and without_targets(before[name]) == without_targets(after[name])
               for name, reason in reviewed.items()), "only link target edits may be exempted")
    mapped = {fact["page"] for fact in facts.values()}
    ensure(plan["routes"] and plan["shared"], "missing routes or cross-page checks")
    for route in plan["routes"]:
        page, target, anchor, task = route
        excerpts = [fact["text"] for item in questions if item["id"] == task
                    for fact in item["facts"] if fact["page"] == target]
        ensure(excerpts, f"unrelated route {task}")
        ensure((target, anchor) in set(links(page, after[page].splitlines())), f"missing route {page} → {target}")
        section = linked_text(after[target], anchor)
        ensure(section is not None, f"missing section {target}#{anchor}")
        ensure(any(text.strip() and text in section for text in excerpts),
               f"route misses evidence for {task} at {target}#{anchor}")
        mapped.add(page)
    missing = changed - reviewed.keys() - mapped
    ensure(not missing, f"unassigned changes {sorted(missing)}")
    failures = evidence(after, facts)
    for name, linked in plan["shared"].items():
        ensure(name in facts and facts[name]["page"] in {item["page"] for item in linked}
               and len({item["page"] for item in linked}) >= 2, f"invalid shared rule {name}")
        failures.extend(evidence(after, {f"{name}.{index}": item for index, item in enumerate(linked)}))
    ensure(not failures, "\n".join(failures))
    if plan.get("literal_holdouts"):
        check_literal_holdouts(questions)
    return facts


def check_proofs(facts):
    files = {}
    sources = {}
    for key, fact in facts.items():
        path, excerpt = fact["proof"]
        source = Path(path)
        ensure(not re.fullmatch(r"(?:func Test\w+\(.*\)|type \w+ struct)\s*\{", excerpt.strip()),
               f"declaration without supporting behavior {key}")
        ensure(source.is_file() and not source.is_symlink() and not source.is_absolute()
               and source.resolve() == Path.cwd() / source and str(source) == path
               and ".." not in source.parts and not path.startswith("docs/")
               and (not path.startswith(".") or path.startswith(".github/workflows/"))
               and (source.suffix != ".md" or path == "AGENTS.md")
               and len(excerpt.strip()) >= 5, f"invalid independent reference {key}")
        if path not in files:
            files[path] = source.read_text()
        contents = files[path]
        ensure(excerpt in contents, f"missing proof {key} in {path}")
        sources[key] = [path, contents.count("\n", 0, contents.index(excerpt)) + 1,
                        digest(contents.encode())]
    return sources


def review_holdout(tasks, pages, literal):
    ensure(len(tasks) == len({task["id"] for task in tasks}) == QUOTAS["holdout"]
           and len({task["prompt"] for task in tasks}) == len(tasks), "missing or duplicate holdout tasks")
    errors = []
    count = 0
    for task in tasks:
        identifier = task["id"]
        facts = task["facts"]
        if (task["group"] != "holdout" or not task["prompt"].strip()
                or not re.fullmatch("[A-Za-z0-9_-]+", identifier)
                or len(task["fields"]) != len(facts) or len(facts) < 3
                or not all(field.strip() for field in task["fields"])):
            errors.append(f"invalid task or fields {identifier}")
        if literal:
            try:
                check_question(task)
            except ValueError as error:
                errors.append(str(error))
        for index, fact in enumerate(facts, 1):
            key = f"{identifier}.{index}"
            count += 1
            try:
                validate_answer_key(key, fact["value"], fact.get("format") == "path")
                ensure(not evidence(pages, {key: fact}), "missing document excerpt")
                check_proofs({key: fact})
                if literal:
                    check_literal(key, fact)
            except (ValueError, KeyError, IndexError, TypeError, OSError) as error:
                errors.append(str(error) if key in str(error) else f"{key} {error}")
    ensure(not errors, "\n".join(errors))
    return count


def reviewer_copy(tasks):
    return [{"id": task["id"], "prompt": task["prompt"], "fields": task["fields"],
             "documents": sorted({fact["page"] for fact in task["facts"]}),
             "sources": sorted({fact["proof"][0] for fact in task["facts"]})}
            for task in tasks]


def schedule(plan):
    return {f"{task['id']}-{sample}": task for task in plan["questions"]
            for sample in range(1, 3 if task["id"] in plan["critical"] else 2)}


def normalize(value):
    return value.strip().strip("`").strip()


def classify(value, fact):
    expected = [fact["value"]] + fact.get("aliases", [])
    if not value:
        return "MISSING"
    if value in expected:
        return "HIT"
    if fact["value"] in ("yes", "no") and {
            "yes": "yes", "true": "yes", "no": "no", "false": "no"}.get(value.lower()) == fact["value"]:
        return "HIT"
    if value.lower() in {"unknown", "conflict"}:
        return value.upper()
    return "WRONG"


def support(fact, passages, phase):
    quotes = [fact["text"]] + fact.get("equivalent", [])
    candidates = [(fact["page"], quote) for quote in quotes]
    if phase == "red":
        candidates = [(None, quote) for quote in quotes] + fact.get("before", [])
    relevant = [hit for hit in passages if any(not page or hit["page"] == page for page, _ in candidates)]
    present = any(text in hit["text"] for hit in relevant for page, text in candidates
                  if not page or hit["page"] == page)
    return bool(relevant) if phase == "green" else present, present


def score(task, answer, hits, phase):
    body, _, refs = answer.strip().partition("@")
    values = [normalize(value) for value in body.split("|")]
    citations = {int(number) for number in re.findall(r"[0-9]+", refs)}
    seen = {hit["number"] for hit in hits}
    extra = (len(values) > len(task["facts"]) or not citations <= seen or
             not re.fullmatch(r"[\d,\s\[\]，]*", refs))
    cited = [hit for hit in hits if hit["number"] in citations]
    states = []
    for index, fact in enumerate(task["facts"]):
        value = values[index] if index < len(values) else ""
        state = classify(value, fact)
        located, present = support(fact, cited, phase)
        states.append({"value": value, "state": state, "located": located, "evidence": present})
    complete = not extra and all(item["state"] == "HIT" and item["evidence"] for item in states)
    return {"complete": complete, "extra": extra, "facts": states,
            "located": all(item["located"] for item in states)}


def audit(record, expected, phase, sample):
    ensure(record["phase"] == phase and record["sample"] == sample, "mismatched run")
    ensure(record["model"] == expected["model"] and record["effort"] == expected["effort"]
           and record["sandbox"] == "read-only", "reader configuration mismatch")
    ensure(record["violations"] == [], f"invalid reader {sample}: {record['violations']}")
    ensure(record["thread"] and record["answer"].strip() and 1 <= len(record["commands"]) <= 4
           and all(command.strip() for command in record["commands"])
           and len(record["commands"]) == len(record["outputs"])
           and all(output.strip() for output in record["outputs"]), "missing retrieval record")
    usage = record["usage"]
    ensure(all(isinstance(usage.get(name), int) and usage[name] >= 0 for name in
               ("input_tokens", "cached_input_tokens", "output_tokens"))
           and usage["input_tokens"] >= usage["cached_input_tokens"]
           and min(usage["input_tokens"], usage["output_tokens"]) > 0, "missing token evidence")


def summarize(plan, rows):
    groups = collections.defaultdict(list)
    for sample, task in schedule(plan).items():
        groups[task["id"]].append(rows[sample])
    completed = {key for key, group in groups.items() if all(row["complete"] for row in group)}
    inputs = [row["usage"]["input_tokens"] for row in rows.values()]
    atoms = [item for row in rows.values() for item in row["facts"]]
    worst = max(rows, key=lambda key: rows[key]["usage"]["input_tokens"])
    missed = [key for key, group in groups.items() if key not in completed]
    return {
        "tasks": len(groups), "complete": len(completed), "missed": missed,
        "samples": len(rows), "located": sum(row["located"] for row in rows.values()),
        "assertions": len(atoms), "evidence": sum(item["evidence"] for item in atoms),
        "hits": sum(item["state"] == "HIT" for item in atoms),
        "critical_failed": sorted(set(plan["critical"]) - completed),
        "negative_failed": [item["id"] for item in plan["questions"]
                            if item["group"] == "negative" and item["id"] in missed],
        "holdout_complete": sum(item["group"] == "holdout" and item["id"] in completed
                                for item in plan["questions"]),
        "wrong_or_extra": [key for key, row in rows.items() if row["extra"]
                           or any(item["state"] == "WRONG" for item in row["facts"])],
        "median_input": statistics.median(inputs), "total_input": sum(inputs),
        "cached": sum(row["usage"]["cached_input_tokens"] for row in rows.values()),
        "output": sum(row["usage"]["output_tokens"] for row in rows.values()),
        "worst": [worst, max(inputs)],
        "median_commands": statistics.median(len(row["commands"]) for row in rows.values()),
    }


def minimum_counts(summary):
    def minimum(percent, total):
        return (percent * total + 99) // 100

    return {
        "complete": minimum(95, summary["tasks"]),
        "located": minimum(98, summary["samples"]),
        "evidence": minimum(98, summary["assertions"]),
        "hits": minimum(97, summary["assertions"]),
    }


def evidence_gates(green):
    required = minimum_counts(green)
    return {
        "complete": green["complete"] >= required["complete"],
        "location": green["located"] >= required["located"],
        "evidence": green["evidence"] >= required["evidence"],
        "critical": not green["critical_failed"],
        "negative": not green["negative_failed"],
    }


def retrieval_ceiling(plan, library):
    """Return aggregate evidence counts without disclosing any private examples."""
    totals = collections.Counter()
    holdout = collections.Counter()
    for task in plan["questions"]:
        passages = library.search(task["prompt"])
        critical = task["id"] in plan["critical"]
        repeats = 2 if critical else 1
        located, present = zip(*(support(fact, passages, "green") for fact in task["facts"]))
        counts = {"tasks": 1, "complete": int(all(present)), "samples": repeats, "located": repeats * all(located),
                      "assertions": repeats * len(present), "evidence": repeats * sum(present)}
        totals.update(counts)
        if task["group"] == "holdout":
            holdout.update(counts)
        totals["critical_failed"] += int(critical and not all(present))
        totals["negative_failed"] += int(task["group"] == "negative" and not all(present))
    required = minimum_counts(totals)
    shortfall = {key: max(0, required[key] - totals[key]) for key in ("complete", "located", "evidence")}
    shortfall.update(critical=totals["critical_failed"], negative=totals["negative_failed"])
    failed = [name for name, attainable in evidence_gates(totals).items() if not attainable]
    return {"totals": totals, "holdout": holdout, "required": required, "shortfall": shortfall,
            "unreachable": failed}


def check_retrieval(plan, library):
    failed = retrieval_ceiling(plan, library)["unreachable"]
    ensure(not failed, f"frozen retrieval cannot meet {failed} even with perfect answers")


def gates(red, green):
    return {
        **evidence_gates(green),
        "recall": green["hits"] >= minimum_counts(green)["hits"],
        "no_errors": not green["wrong_or_extra"],
        "median_input": 10 * green["median_input"] <= 7 * red["median_input"],
        "total_input": green["total_input"] <= red["total_input"],
        "median_commands": green["median_commands"] <= 4,
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Check a private question set without retrieval or model calls.")
    parser.add_argument("holdout", type=Path)
    parser.add_argument("--literal", action="store_true")
    parser.add_argument("--review-copy", type=Path, help="Write only questions and source paths for review")
    args = parser.parse_args()
    try:
        raw = args.holdout.read_bytes()
        tasks = json.loads(raw)
        assertions = review_holdout(tasks, documents(), args.literal)
        if args.review_copy:
            save(args.review_copy, reviewer_copy(tasks))
    except (ValueError, KeyError, IndexError, TypeError, OSError) as error:
        parser.error(str(error))
    print(f"{QUOTAS['holdout']} questions, {assertions} assertions, SHA256 {digest(raw)}")
