#!/usr/bin/env python3
"""Generate a Go overlay for an audit-disabled benchmark daemon."""

import argparse
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="current daemon source root")
    parser.add_argument("output", type=Path, help="new directory for the Go overlay")
    args = parser.parse_args()

    source = args.source.resolve() / "app/service/internal/host/node.go"
    output = args.output.resolve()
    text = source.read_text(encoding="utf-8")
    anchor = "\topts := engine.Options{\n"
    if text.count(anchor) != 1:
        parser.error(f"expected one Engine options initializer in {source}")
    replacement = text.replace(
        anchor, anchor + "\t\tAudit: &engine.AuditOptions{Disabled: true},\n", 1
    )
    output.mkdir(parents=True)
    node = output / "node.go"
    node.write_text(replacement, encoding="utf-8")
    overlay = json.dumps({"Replace": {str(source): str(node)}}, indent=2)
    (output / "overlay.json").write_text(overlay + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
