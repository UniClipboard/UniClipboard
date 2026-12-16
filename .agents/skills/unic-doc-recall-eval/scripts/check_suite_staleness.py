#!/usr/bin/env python3
"""Check unic-doc-recall-eval suites for stale assertions and scan for oversized living docs.

Usage:
  check_suite_staleness.py [--suite PATH] [--max-lines 800] [--strict]

Checks:
  1. Parses each suite under .agents/skills/unic-doc-recall-eval/suites/*.md:
     - Validates every question's `Source docs` exist in the repository.
     - Diffs `<Verified>..HEAD` (plus uncommitted working-tree edits) on those paths
       to report the exact question IDs whose assertions need re-verification.
  2. Scans living project Markdown docs (`docs/architecture/`, `docs/contracts/`,
     `AGENTS.md`, `LESSONS.md`, `**/CASES.md`) exceeding `--max-lines` (default 800)
     as split candidates for `unic-maintain-docs` + `unic-doc-recall-eval`.
"""

import argparse
import glob
import os
import re
import subprocess
import sys


def git_root():
    return subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True).strip()


def git_changed_files(verified_sha, root):
    changed = set()
    if verified_sha:
        out = subprocess.check_output(
            ["git", "diff", "--name-only", f"{verified_sha}..HEAD"],
            cwd=root,
            text=True,
        )
        changed.update(line.strip() for line in out.splitlines() if line.strip())
    # Also include uncommitted working-tree modifications/untracked files
    wt = subprocess.check_output(["git", "status", "--porcelain"], cwd=root, text=True)
    for line in wt.splitlines():
        if len(line) > 3:
            p = line[3:].strip()
            if " -> " in p:
                p = p.split(" -> ", 1)[1]
            changed.add(p)
    return changed


def parse_suite(path):
    with open(path, encoding="utf-8") as f:
        lines = f.readlines()

    verified = None
    questions = []
    cur_id = None
    cur_title = None

    for line in lines:
        m_ver = re.match(r"^- \*\*Verified\*\*:\s*`([0-9a-fA-F]+)`", line.strip())
        if m_ver:
            verified = m_ver.group(1)
            continue
        m_q = re.match(r"^###\s+([A-Za-z0-9_-]+):\s*(.+)$", line.strip())
        if m_q:
            cur_id = m_q.group(1)
            cur_title = m_q.group(2).strip()
            continue
        m_src = re.match(r"^- \*\*Source docs\*\*:\s*(.+)$", line.strip())
        if m_src and cur_id:
            docs = re.findall(r"`([^`]+)`", m_src.group(1))
            questions.append({"id": cur_id, "title": cur_title, "docs": docs})
            cur_id = None

    return verified, questions


def scan_long_living_docs(root, max_lines):
    tracked = subprocess.check_output(["git", "ls-files", "*.md"], cwd=root, text=True).splitlines()
    long_docs = []
    for rel in tracked:
        if not (
            rel.startswith("docs/architecture/")
            or rel.startswith("docs/contracts/")
            or rel in ("AGENTS.md", "LESSONS.md")
            or rel.endswith("/CASES.md")
        ):
            continue
        full = os.path.join(root, rel)
        if not os.path.isfile(full):
            continue
        with open(full, encoding="utf-8") as f:
            count = sum(1 for _ in f)
        if count > max_lines:
            long_docs.append((count, rel))
    long_docs.sort(reverse=True)
    return long_docs


def main():
    parser = argparse.ArgumentParser(description="Check unic-doc-recall-eval suite staleness and oversized living docs.")
    parser.add_argument("--suite", help="Specific suite markdown file (default: all suites/*.md)")
    parser.add_argument("--max-lines", type=int, default=800, help="Line threshold for long-doc warnings (default: 800)")
    parser.add_argument("--strict", action="store_true", help="Exit 1 if any stale question, missing source doc, or >max-lines doc is found")
    args = parser.parse_args()

    root = git_root()
    if args.suite:
        suites = [os.path.abspath(args.suite)]
    else:
        suites = sorted(glob.glob(os.path.join(root, ".agents/skills/unic-doc-recall-eval/suites/*.md")))

    if not suites:
        print("No suite files found under .agents/skills/unic-doc-recall-eval/suites/", file=sys.stderr)
        sys.exit(2)

    stale_count = 0
    missing_count = 0

    for sp in suites:
        rel_suite = os.path.relpath(sp, root)
        verified, questions = parse_suite(sp)
        if not verified:
            print(f"WARN  {rel_suite}: missing `- **Verified**: \\`<sha>\\`` baseline")
            stale_count += 1
            changed = set()
        else:
            changed = git_changed_files(verified, root)

        suite_stale = 0
        for q in questions:
            missing = [d for d in q["docs"] if not os.path.isfile(os.path.join(root, d))]
            if missing:
                missing_count += len(missing)
                print(f"ERROR {rel_suite} :: {q['id']} missing Source docs: {', '.join(missing)}")
            touched = [d for d in q["docs"] if d in changed]
            if touched:
                suite_stale += 1
                stale_count += 1
                print(f"STALE {rel_suite} :: {q['id']} ({q['title']}) — changed: {', '.join(touched)}")

        if suite_stale == 0 and verified:
            print(f"OK    {rel_suite}: all {len(questions)} questions fresh (verified @ {verified})")

    long_docs = scan_long_living_docs(root, args.max_lines)
    if long_docs:
        print(f"\nLONG LIVING DOCS (> {args.max_lines} lines — split + unic-doc-recall-eval candidates):")
        for count, rel in long_docs:
            print(f"  {count:>5} lines  {rel}")
    else:
        print(f"\nOK    no living docs exceed {args.max_lines} lines")

    if missing_count > 0:
        sys.exit(1)
    if args.strict and (stale_count > 0 or len(long_docs) > 0):
        sys.exit(1)


if __name__ == "__main__":
    main()
