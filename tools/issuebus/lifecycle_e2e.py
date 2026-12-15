#!/usr/bin/env python3
"""Replay the real Issue Bus lifecycle script against GitHub event fixtures."""

from __future__ import annotations

import hashlib
import json
from pathlib import Path
import subprocess
import sys


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/issue-bus-resume.yml"
RECEIPT = ROOT / ".build/issue-bus-lifecycle-e2e/receipt.json"

HARNESS = r"""
const scripts = JSON.parse(process.argv[1]);
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
const linkedIssue = {
  number: 2878,
  repository: { nameWithOwner: 'UniClipboard/UniClipboard' },
};
const linked = {
  title: 'Fix issue #2878', body: 'Fixes #2878', merged: true, base: { ref: 'main' },
};
const cases = [
  {
    name: 'managed_verified_remains_open',
    pr: linked,
    state: 'open', labels: ['devloop', 'status:verified'],
    expectedState: 'open', expectedLabels: ['devloop', 'status:verified'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_open_ready_for_test',
    pr: linked,
    state: 'open', labels: ['status:ready-for-test'],
    expectedState: 'closed', expectedLabels: ['status:verified'], expectedCloseUpdates: 1,
  },
  {
    name: 'merged_already_closed',
    pr: linked,
    state: 'closed', labels: ['status:ready-for-test'],
    expectedState: 'closed', expectedLabels: ['status:verified'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_verified_retry',
    pr: linked,
    state: 'open', labels: ['status:verified'],
    expectedState: 'closed', expectedLabels: ['status:verified'], expectedCloseUpdates: 1,
  },
  {
    name: 'merged_unrelated_issue',
    pr: linked,
    state: 'open', labels: ['bug'],
    expectedState: 'open', expectedLabels: ['bug'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_blocked_issue',
    pr: linked,
    state: 'open', labels: ['status:ready-for-test', 'status:blocked'],
    expectedState: 'open',
    expectedLabels: ['status:ready-for-test', 'status:blocked'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_needs_decision_issue',
    pr: linked,
    state: 'open', labels: ['status:in-progress', 'status:needs-decision'],
    expectedState: 'open',
    expectedLabels: ['status:in-progress', 'status:needs-decision'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_wontfix_issue',
    pr: linked,
    state: 'open', labels: ['status:ready-for-test', 'wontfix'],
    expectedState: 'open',
    expectedLabels: ['status:ready-for-test', 'wontfix'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_duplicate_issue',
    pr: linked,
    state: 'open', labels: ['status:ready-for-test', 'duplicate'],
    expectedState: 'open',
    expectedLabels: ['status:ready-for-test', 'duplicate'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_into_non_default_branch',
    pr: { ...linked, base: { ref: 'release' } },
    state: 'open', labels: ['status:ready-for-test'],
    expectedState: 'open', expectedLabels: ['status:ready-for-test'], expectedCloseUpdates: 0,
  },
  {
    name: 'title_only_closing_keyword',
    pr: { ...linked, title: 'Fixes #2878', body: '' },
    closingIssues: [],
    state: 'open', labels: ['status:ready-for-test'],
    expectedState: 'open', expectedLabels: ['status:ready-for-test'], expectedCloseUpdates: 0,
  },
  {
    name: 'manually_linked_issue',
    pr: { ...linked, body: 'Related to #2878' },
    state: 'open', labels: ['status:ready-for-test'],
    expectedState: 'closed', expectedLabels: ['status:verified'], expectedCloseUpdates: 1,
  },
  {
    name: 'closed_without_merge',
    pr: { ...linked, merged: false },
    state: 'open', labels: ['status:ready-for-test'],
    expectedState: 'open', expectedLabels: ['status:triage'], expectedCloseUpdates: 0,
  },
  {
    name: 'merged_without_closing_keyword',
    pr: { ...linked, body: 'Related to #2878' },
    closingIssues: [],
    state: 'open', labels: ['status:ready-for-test'],
    expectedState: 'open', expectedLabels: ['status:ready-for-test'], expectedCloseUpdates: 0,
  },
];

for (const job of ['resume-on-command', 'resume-on-unlabel']) {
  const paused = job === 'resume-on-command' ? ['status:needs-decision'] : [];
  for (const [name, state, labels, resume] of [
    ['enrolled_after_event', 'open', ['devloop', ...paused], false],
    ['closed_after_event', 'closed', paused, false],
    ['legacy', 'open', paused, true],
    ...(job === 'resume-on-unlabel'
      ? [['hold_restored', 'open', ['status:needs-decision'], false]] : []),
  ]) {
    cases.push({
      job, name: job + '_' + name, state, labels, paused, resume,
      expectedState: state, expectedLabels: resume ? ['status:triage'] : labels,
      expectedCloseUpdates: 0,
    });
  }
}

async function runCase(fixture) {
  const issue = {
    number: 2878,
    state: fixture.state,
    labels: fixture.labels.map((name) => ({ name })),
  };
  const calls = [];
  const assertNumber = (issue_number) => {
    if (issue_number !== issue.number) throw new Error('Wrong issue number');
  };
  const github = {
    rest: {
      reactions: { createForIssueComment: async () => {} },
      pulls: { list: async () => [] },
      issues: {
        get: async ({ issue_number }) => {
          assertNumber(issue_number);
          return { data: issue };
        },
        removeLabel: async ({ issue_number, name }) => {
          assertNumber(issue_number);
          calls.push({ method: 'removeLabel', name });
          issue.labels = issue.labels.filter((label) => label.name !== name);
        },
        addLabels: async ({ issue_number, labels }) => {
          assertNumber(issue_number);
          calls.push({ method: 'addLabels', labels });
          issue.labels.push(...labels.map((name) => ({ name })));
        },
        update: async ({ issue_number, state, state_reason }) => {
          assertNumber(issue_number);
          calls.push({ method: 'update', state, state_reason });
          issue.state = state;
        },
        createComment: async ({ issue_number }) => {
          assertNumber(issue_number);
          calls.push({ method: 'createComment' });
        },
      },
    },
    paginate: async () => fixture.job
      ? [{ body: '<!-- unic-bus: {"state":"needs_decision"} -->' }] : [],
    graphql: async (_query, variables) => {
      if (variables.owner !== 'UniClipboard' || variables.repo !== 'UniClipboard'
          || variables.number !== 2885) throw new Error('Wrong PR query');
      return { repository: { pullRequest: { closingIssuesReferences: {
        nodes: fixture.closingIssues ?? [linkedIssue],
      } } } };
    },
  };
  const context = {
    repo: { owner: 'UniClipboard', repo: 'UniClipboard' },
    payload: {
      issue: { number: issue.number, state: 'open', labels: (fixture.paused || []).map(name => ({name})) },
      comment: { body: '/resume', id: 42, user: { login: 'operator' } },
      repository: { default_branch: 'main' },
      pull_request: { number: 2885, ...fixture.pr },
    },
  };
  const script = scripts[fixture.job || 'sync-on-pr-closed'];
  await new AsyncFunction('github', 'context', 'core', script)(
    github, context, { info: () => {} },
  );
  const closeCalls = calls.filter((call) => call.method === 'update' && call.state === 'closed');
  const actual = {
    state: issue.state,
    labels: issue.labels.map((label) => label.name).sort(),
    closeUpdates: closeCalls.length,
    closeReasons: closeCalls.map((call) => call.state_reason),
  };
  const expected = {
    state: fixture.expectedState,
    labels: [...fixture.expectedLabels].sort(),
    closeUpdates: fixture.expectedCloseUpdates,
    closeReasons: fixture.expectedCloseUpdates ? ['completed'] : [],
  };
  return {
    name: fixture.name,
    expected,
    actual,
    calls,
    passed: JSON.stringify(actual) === JSON.stringify(expected) &&
      (!fixture.job || (fixture.resume
        ? calls.filter(c => c.method === 'createComment').length === 1
        : calls.length === 0)),
  };
}

(async () => {
  const results = [];
  for (const fixture of cases) results.push(await runCase(fixture));
  process.stdout.write(JSON.stringify(results));
})().catch((error) => {
  console.error(error);
  process.exitCode = 2;
});
"""


def load_workflow() -> dict:
    try:
        import yaml  # type: ignore
    except ImportError:
        output = subprocess.check_output(
            [
                "ruby",
                "-ryaml",
                "-rjson",
                "-e",
                "puts JSON.generate(YAML.load_file(ARGV[0], aliases: true))",
                str(WORKFLOW),
            ],
            text=True,
        )
        return json.loads(output)
    return yaml.safe_load(WORKFLOW.read_text(encoding="utf-8"))


def main() -> int:
    workflow = load_workflow()
    scripts = {name: job["steps"][0]["with"]["script"] for name, job in workflow["jobs"].items()}
    result = subprocess.run(
        ["node", "-e", HARNESS, json.dumps(scripts)],
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode:
        sys.stderr.write(result.stderr or result.stdout)
        return result.returncode

    cases = json.loads(result.stdout)
    receipt = {
        "workflow": str(WORKFLOW.relative_to(ROOT)),
        "workflow_sha256": hashlib.sha256(WORKFLOW.read_bytes()).hexdigest(),
        "passed": all(case["passed"] for case in cases),
        "cases": cases,
    }
    RECEIPT.parent.mkdir(parents=True, exist_ok=True)
    RECEIPT.write_text(json.dumps(receipt, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    print(json.dumps({"passed": receipt["passed"], "receipt": str(RECEIPT.relative_to(ROOT)),
                      "cases": {case["name"]: case["passed"] for case in cases}}, indent=2))
    return 0 if receipt["passed"] else 1


if __name__ == "__main__":
    sys.exit(main())
