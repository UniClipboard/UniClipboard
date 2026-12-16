#!/usr/bin/env python3
"""Parse subagent transcript_full.jsonl files for Red-vs-Green doc-recall evaluation.

Usage:
  parse_eval.py [--base DIR] [--json OUT.json] [--compare RED.json] ID=CONV_ID ...

Metrics extracted per subagent (excluding final send_message):
  - Turns:     number of model turns (steps with input_tokens)
  - Tools:     total tool calls (read_file + run_command + other)
  - Reads:     read_file calls
  - Cmds:      run_command calls
  - RespLn:    total lines returned in tool responses
  - RespKB:    total KiB returned in tool responses
  - RdTr:      read_file truncations (800-line window or byte limit)
  - CmdTr:     run_command / other output truncations
  - TotInTok:  sum(input_tokens + cache_read_tokens) across all turns
  - OutTok:    sum(output_tokens) across all turns
"""

import argparse
import json
import os
import re
import sys


def default_brain_dir():
    return os.path.expanduser("~/.gemini/antigravity-cli/brain")


def analyze_run(cid, base):
    path = os.path.join(base, cid, ".system_generated", "logs", "transcript_full.jsonl")
    turns = tools = reads = cmds = 0
    resp_bytes = resp_lines = 0
    read_trunc = cmd_trunc = 0
    in_tok = cache_tok = out_tok = 0

    with open(path, encoding="utf-8") as f:
        objs = [json.loads(line) for line in f if line.strip()]

    for i, obj in enumerate(objs):
        if "input_tokens" in obj:
            turns += 1
            in_tok += obj.get("input_tokens") or 0
            cache_tok += obj.get("cache_read_tokens") or 0
            out_tok += obj.get("output_tokens") or 0

        if "tool_calls" in obj and isinstance(obj["tool_calls"], list):
            for tc in obj["tool_calls"]:
                fn = tc.get("name") or tc.get("function", {}).get("name", "")
                if fn == "send_message":
                    continue
                tools += 1
                if fn == "read_file":
                    reads += 1
                elif fn == "run_command":
                    cmds += 1

        if i > 0 and "content" in obj and "model" not in obj and "tool_calls" not in obj:
            prev_calls = objs[i - 1].get("tool_calls", [])
            prev_names = [
                tc.get("name") or tc.get("function", {}).get("name", "")
                for tc in prev_calls
                if isinstance(tc, dict)
            ]
            if prev_names and all(name == "send_message" for name in prev_names):
                continue

            content = obj.get("content", "")
            if not isinstance(content, str):
                content = json.dumps(content, ensure_ascii=False)
            resp_bytes += len(content.encode("utf-8"))
            resp_lines += content.count("\n") + (1 if content else 0)

            low = content.lower()
            is_read_resp = "showing lines " in low or (len(prev_names) == 1 and prev_names[0] == "read_file")
            m = re.search(r"Showing lines (\d+)-(\d+) of (\d+)", content)
            if m:
                a, b, c = int(m.group(1)), int(m.group(2)), int(m.group(3))
                if ((b - a + 1) >= 799 and b < c) or "byte limit" in low:
                    read_trunc += 1
            elif "byte limit" in low and is_read_resp:
                read_trunc += 1
            elif "output was truncated" in low or "truncated due to" in low:
                cmd_trunc += 1

    return {
        "cid": cid,
        "turns": turns,
        "tools": tools,
        "reads": reads,
        "cmds": cmds,
        "lines": resp_lines,
        "bytes": resp_bytes,
        "read_trunc": read_trunc,
        "cmd_trunc": cmd_trunc,
        "trunc": read_trunc + cmd_trunc,
        "tot_in": in_tok + cache_tok,
        "out_tok": out_tok,
    }


def pct(old, new):
    if old == 0:
        return "n/a"
    delta = (new - old) / old * 100.0
    return f"{delta:+.1f}%"


def main():
    parser = argparse.ArgumentParser(description="Parse subagent transcript metrics for unic-doc-recall-eval.")
    parser.add_argument("--base", default=default_brain_dir(), help="Brain directory containing <convId> folders")
    parser.add_argument("--json", dest="json_out", help="Write structured results to JSON file")
    parser.add_argument("--compare", help="Path to baseline Red JSON file to print A/B deltas")
    parser.add_argument("pairs", nargs="+", help="Question-to-conversation mappings in ID=CONV_ID form")
    args = parser.parse_args()

    results = {}
    keys = ("turns", "tools", "reads", "cmds", "lines", "bytes", "read_trunc", "cmd_trunc", "trunc", "tot_in", "out_tok")
    tot = {k: 0 for k in keys}

    print(
        f"{'ID':<4} {'Turns':>5} {'Tools':>5} {'Reads':>5} {'Cmds':>5} "
        f"{'RespLn':>7} {'RespKB':>8} {'RdTr':>4} {'CmdTr':>5} {'TotInTok':>10} {'OutTok':>7}"
    )
    for item in args.pairs:
        if "=" not in item:
            sys.exit(f"invalid mapping {item!r}; expected ID=CONV_ID")
        qid, cid = item.split("=", 1)
        r = analyze_run(cid, args.base)
        results[qid] = r
        for k in keys:
            tot[k] += r[k]
        print(
            f"{qid:<4} {r['turns']:>5} {r['tools']:>5} {r['reads']:>5} {r['cmds']:>5} "
            f"{r['lines']:>7} {r['bytes']/1024:>7.1f}K {r['read_trunc']:>4} {r['cmd_trunc']:>5} "
            f"{r['tot_in']:>10} {r['out_tok']:>7}"
        )

    n = len(results) or 1
    print("-" * 79)
    print(
        f"{'TOT':<4} {tot['turns']:>5} {tot['tools']:>5} {tot['reads']:>5} {tot['cmds']:>5} "
        f"{tot['lines']:>7} {tot['bytes']/1024:>7.1f}K {tot['read_trunc']:>4} {tot['cmd_trunc']:>5} "
        f"{tot['tot_in']:>10} {tot['out_tok']:>7}"
    )
    print(
        f"{'AVG':<4} {tot['turns']/n:>5.1f} {tot['tools']/n:>5.1f} {tot['reads']/n:>5.1f} {tot['cmds']/n:>5.1f} "
        f"{tot['lines']/n:>7.1f} {tot['bytes']/1024/n:>7.1f}K {tot['read_trunc']/n:>4.2f} {tot['cmd_trunc']/n:>5.2f} "
        f"{tot['tot_in']/n:>10.0f} {tot['out_tok']/n:>7.0f}"
    )

    payload = {"runs": results, "totals": tot}
    if args.json_out:
        with open(args.json_out, "w", encoding="utf-8") as f:
            json.dump(payload, f, indent=2, ensure_ascii=False)

    if args.compare:
        with open(args.compare, encoding="utf-8") as f:
            red = json.load(f)
        rt = red["totals"]
        print("\n=== Red vs Green Delta ===")
        for label, key in [
            ("TotInTok", "tot_in"),
            ("OutTok", "out_tok"),
            ("Turns", "turns"),
            ("Tools", "tools"),
            ("Cmds", "cmds"),
            ("RespLines", "lines"),
            ("RespBytes", "bytes"),
            ("ReadTrunc", "read_trunc"),
            ("CmdTrunc", "cmd_trunc"),
            ("TotalTrunc", "trunc"),
        ]:
            print(f"  {label:<11}: {rt.get(key, 0):>10} -> {tot[key]:>10} ({pct(rt.get(key, 0), tot[key])})")


if __name__ == "__main__":
    main()
