"""Compare the Twohost and Real transfer matrix. Other workloads need separate evidence."""
import argparse
import hashlib
import json
import math
from pathlib import Path
import re
import tomllib


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def sha(value):
    require(re.fullmatch("[0-9a-f]{64}", value), "invalid digest")
    return value


def matrix(report, real):
    rows, histories = {}, set()
    require(report["status"] == "passed" and not report.get("cleanup_errors"), "run or cleanup failed")
    for row in report["samples"]:
        if real:
            direction = row["sender"] + "_to_" + row["receiver"]
            kind = row["kind"]
            source, = row["parts"]
            received, = row["received_parts"]
            require(row["hash_verified"] and row["delivery_count"] == 1 and row["receipt_id"]
                    and source["size"] == received["size"] == row["bytes"]
                    and source["sha256"] == received["sha256"], "invalid Real delivery")
            sha(source["sha256"])
        else:
            direction, kind = row["direction"], row["type"]
            require(sha(row["sha256"]) == row["export_sha256"], "invalid Twohost export")
        key = (direction, kind, row["nominal_size"], row["round"])
        history = (direction, row["history_id"])
        require(key not in rows and history not in histories and row["history_id"], "repeated or missing item")
        require(row["bytes"] > 0 if kind == "png" else row["bytes"] == key[2], "wrong payload size")
        require(math.isfinite(row["verified_ms"]) and 0 <= row["submit_ms"] <= row["verified_ms"],
                "invalid submit-to-verification interval")
        histories.add(history)
        rows[key] = row["verified_ms"]
    return rows


def compare(old, new):
    suite = tomllib.loads((Path(__file__).resolve().parents[1] / "real/lab.twohost.example.toml").read_text())["suite"]
    expected = {(direction, kind, size, rep)
                for direction in ("mac_to_windows", "windows_to_mac")
                for kind, field in (("text", "text_bytes"), ("png", "png_pixels"), ("file", "file_bytes"))
                for size in suite[field] for rep in range(1, suite["repetitions"] + 1)}
    require(old["source_unchanged"] and new["snapshot_unchanged"]
            and old["source_head"] == new["source"]["head"], "source revision mismatch")
    require(new["distinct_machine_identities"] == 2 and not new["shared_host_control"]
            and new["controller_private_removed"], "missing independent hosts or private cleanup")
    nodes = {node["name"]: node for node in new["nodes"]}
    require(len(new["nodes"]) == 2, "wrong host count")
    for name, platform, transport, suffix in (("mac", "darwin", "local", ""), ("windows", "windows", "ssh", ".exe")):
        node = nodes[name]
        cleanup = node["cleanup"]
        require(node["os"] == platform and node["transport"] == transport, "wrong host role")
        require(cleanup["removed"] and not cleanup["forced_stop"] and not cleanup["contains_secret"],
                "incomplete worker cleanup")
        for binary in ("unic", "unicd"):
            program = binary + suffix
            require(sha(old["binary_sha256"][name + "/" + program]) == node["program_sha256"][program],
                    "binary mismatch")
    before, after = matrix(old, False), matrix(new, True)
    require(before.keys() == after.keys() == expected and len(expected) == new["planned_measurements"] == 72,
            "incomplete or unexpected matrix")
    return [{"direction": k[0], "kind": k[1], "size": k[2], "round": k[3],
             "twohost_verified_ms": before[k], "real_verified_ms": after[k]} for k in sorted(expected)]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("twohost", type=Path)
    parser.add_argument("real", type=Path)
    args = parser.parse_args()
    result = {"scope": "transfer matrix only", "status": "FAIL"}
    try:
        old, new = args.twohost.read_bytes(), args.real.read_bytes()
        result["inputs"] = [hashlib.sha256(data).hexdigest() for data in (old, new)]
        result["transfers"] = compare(json.loads(old), json.loads(new))
        result["status"] = "PASS"
    except FileNotFoundError:
        result["status"] = "NOT_RUN"
    except (KeyError, TypeError, ValueError, OSError) as error:
        result["failure"] = str(error) if type(error) is ValueError else type(error).__name__
    print(json.dumps(result, indent=2))
    return {"PASS": 0, "FAIL": 1, "NOT_RUN": 2}[result["status"]]


if __name__ == "__main__":
    raise SystemExit(main())
