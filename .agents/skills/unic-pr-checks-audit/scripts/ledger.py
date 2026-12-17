"""Read one immutable ledger snapshot and append only against that exact tip."""
import base64
from datetime import datetime, timezone
import json
import subprocess

REPO = "UniClipboard/UniClipboard"
BRANCH = "ci-audit-state"


def now():
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def graphql(query, **variables):
    data = json.dumps(dict(query=query, variables=variables)).encode()
    response = json.loads(subprocess.check_output(["gh", "api", "graphql", "--input", "-"], input=data))
    if response.get("errors"):
        raise RuntimeError("Ledger request failed. Read the current branch before retrying.")
    return response["data"]


def read():
    ref = graphql("""
        query($name: String!) {
          repository(owner: "UniClipboard", name: "UniClipboard") {
            ref(qualifiedName: $name) {
              target { ... on Commit {
                oid
                file(path: "cursor.json") { object { ... on Blob { text } } }
              } }
            }
          }
        }""", name=f"refs/heads/{BRANCH}")["repository"]["ref"]
    if not ref:
        raise RuntimeError("Missing ci-audit-state. Restore it before scanning.")
    target = ref["target"]
    return target["oid"], json.loads(target["file"]["object"]["text"])


def commit(tip, state, message, record=None):
    files = {"cursor.json": state}
    if record:
        files[f'batches/{state["batches"]:06d}.json'] = record
    additions = [dict(path=path, contents=base64.b64encode(
        (json.dumps(data, indent=2, ensure_ascii=False) + "\n").encode()).decode())
                 for path, data in files.items()]
    change = dict(branch=dict(repositoryNameWithOwner=REPO, branchName=BRANCH),
                  expectedHeadOid=tip, message=dict(headline="ci(shared): " + message),
                  fileChanges=dict(additions=additions))
    return graphql("""
        mutation($change: CreateCommitOnBranchInput!) {
          createCommitOnBranch(input: $change) { commit { oid } }
        }""", change=change)["createCommitOnBranch"]["commit"]["oid"]
