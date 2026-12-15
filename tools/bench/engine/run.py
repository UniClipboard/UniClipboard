"""Compare immutable Engine revisions with one set of benchmark fixtures."""

import argparse
import hashlib
import json
import math
import os
import platform
import re
import statistics
import subprocess
import sys
import tempfile
from collections import defaultdict
from pathlib import Path

HERE = Path(__file__).resolve().parent
DATA = HERE / "testdata"
CONCURRENT = "TestConcurrentCommitsKeepTheLimitAndNeverDuplicate"


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def write(path, obj):
    path.write_text(json.dumps(obj, indent=2, sort_keys=True, allow_nan=False) + "\n")


def output(*cmd):
    return subprocess.check_output(cmd, text=True).strip()


def build(src, revision, out):
    src.mkdir()
    with subprocess.Popen(["git", "archive", revision], stdout=subprocess.PIPE) as git:
        subprocess.run(["tar", "-xf", "-", "-C", src], stdin=git.stdout, check=True)
    if git.returncode:
        raise RuntimeError("git archive failed")

    subprocess.run(
        ["go", "build", "-trimpath", "-o", src / "lifecycle", DATA / "lifecycle.go"], cwd=src, check=True
    )
    # Only the isolated history binary gets query counters.
    store = src / "internal/store/history.go"
    instrumented, count = re.subn(r"\bs\.db\.(Query(?:Row)?)\(", r"s.countedDB().\1(", store.read_text())
    if not count:
        raise ValueError("history query sites missing")
    (out / "history.go").write_text(instrumented)
    (out / "store.go").write_bytes((DATA / "store.go.tmpl").read_bytes())
    history = (DATA / "retention_test.go.tmpl").read_text()
    workload = (DATA / "workload_test.go.tmpl").read_text()
    # Match the pre-0068 call signatures without changing the measured code.
    if "plan(incoming *store.HistoryItem," in (src / "engine/internal/history/retention.go").read_text():
        history = history.replace(
            'Prepared{Item: store.HistoryItem{ID: "next", CreatedMs: 123}}',
            'store.HistoryItem{ID: "next", CreatedMs: 123}',
        )
        history = history.replace("Background(), &next,", "Background(), next,")
    if "func ContentParts(" not in (src / "engine/internal/delivery/send_set.go").read_text():
        workload = workload.replace(
            "delivery.ContentParts(c).Select(policy, true)",
            "delivery.BuildBackendSendSet(c, policy, true)",
        )
        workload = workload.replace(
            "FilterBinding(binding)", "FilterBinding(api.BackendTailcat, binding, false)"
        )
    (out / "retention_test.go").write_text(history)
    (out / "workload_test.go").write_text(workload)
    for name, pkg, overlay in [
        (
            "retention",
            "engine/internal/history",
            {
                store: out / "history.go",
                store.parent / "probe.go": out / "store.go",
                src / "engine/internal/history/probe_test.go": out / "retention_test.go",
            },
        ),
        ("engine", "engine", {src / "engine/probe_test.go": out / "workload_test.go"}),
    ]:
        spec = out / (name + ".json")
        write(spec, {"Replace": {str(k): str(v) for k, v in overlay.items()}})
        subprocess.run(
            [
                "go",
                "test",
                "-c",
                "-trimpath",
                "-overlay",
                spec,
                "-o",
                src / (name + ".test"),
                "./" + pkg,
            ],
            cwd=src,
            check=True,
        )


def run(src, out, i):
    def execute(name, test, *args, binary="engine", timed=False):
        log = out / f"{i}-{name}.log"
        cmd = [src / (binary + ".test"), "-test.v", "-test.timeout=150s", f"-test.run=^{test}$", *args]
        if timed:
            cmd = ["/usr/bin/time", "-l" if sys.platform == "darwin" else "-v", *cmd]
        with log.open("w") as f:
            subprocess.run(cmd, cwd=src / "engine", stdout=f, stderr=subprocess.STDOUT, check=True)
        text = log.read_text()
        if "--- SKIP:" in text or (test and f"--- PASS: {test} " not in text):
            raise ValueError(f"missing or skipped benchmark in {log}")
        return text

    metrics = defaultdict(list)
    text = execute("commit", "TestCommitProbe", timed=True)
    metrics["commit_ns"] = list(map(int, re.findall(r"commit_ns=(\d+)", text)))
    for key in ("idle_heap_bytes", "idle_rss_kib", "goroutines"):
        metrics[key].append(int(re.search(key + r"=(\d+)", text)[1]))
    if sys.platform == "darwin":
        peak = int(re.search(r"(\d+)\s+maximum resident set size", text)[1])
    else:
        peak = 1024 * int(re.search(r"Maximum resident set size \(kbytes\):\s+(\d+)", text)[1])
    metrics["peak_rss_bytes"].append(peak)
    text = execute("select", "TestSelectionProbe")
    for n, alloc in re.findall(r"bindings=(\d+) allocs=(\d+)", text):
        metrics[f"select_{n}_allocs"].append(int(alloc))
    text = execute("subscribe", "", "-test.bench=^BenchmarkSubscribeDevices$", "-test.benchtime=50x")
    for n, alloc in re.findall(r"BenchmarkSubscribeDevices/(\d+)-\d+\s+50\s+.*?\s(\d+) allocs/op", text):
        metrics[f"subscribe_{n}_allocs"].append(int(alloc))

    text = execute("plan", "TestRetentionProbe", binary="retention")
    for row in re.findall(
        r"rows=(\d+) need=(\d+) run=[123] victims=\d+ ns=(\d+) alloc=(\d+) sql=(\d+)", text
    ):
        n, need, elapsed, alloc, sql = map(int, row)
        if (need == 0) != (sql == 0):
            raise ValueError("unexpected query counter")
        for key, value in (("ns", elapsed), ("bytes", alloc), ("sql", sql)):
            metrics[f"plan_{n}_{need}_{key}"].append(value)
    expected = {
        "commit_ns": 100,
        "idle_heap_bytes": 1,
        "idle_rss_kib": 1,
        "goroutines": 1,
        "peak_rss_bytes": 1,
        "select_1_allocs": 1,
        "select_32_allocs": 1,
    }
    expected.update({f"subscribe_{n}_allocs": 1 for n in (0, 1, 10, 100)})
    expected.update(
        {
            f"plan_{n}_{need}_{key}": 3
            for n in (1, 256, 513)
            for need in range(3)
            for key in ("ns", "bytes", "sql")
        }
    )
    if {k: len(v) for k, v in metrics.items()} != expected:
        raise ValueError(f"incomplete samples: {list(metrics)}")

    with (out / f"{i}-reopen.log").open("w") as log:
        subprocess.run(
            [src / "lifecycle"], cwd=src, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=90
        )
    reopened = re.findall(
        r"reopen=(\S+) heap_bytes=(\d+) goroutines=(\d+)", (out / f"{i}-reopen.log").read_text()
    )
    if {r[0] for r in reopened} != {"inbox", "unic.db", "history", "identity", "plugin", "cache"}:
        raise ValueError("missing lifecycle stage")
    for stage, heap, goroutines in reopened:
        metrics[f"reopen_{stage}_heap_bytes"].append(int(heap))
        metrics[f"reopen_{stage}_goroutines"].append(int(goroutines))

    mutex = out / f"{i}.mutex"
    concurrent = execute(
        "contention",
        CONCURRENT,
        "-test.count=3",
        f"-test.mutexprofile={mutex}",
        f"-test.blockprofile={out / f'{i}.block'}",
    )
    if concurrent.count("--- PASS: " + CONCURRENT) != 3:
        raise ValueError("incomplete concurrent workload")
    profile = output(
        "go", "tool", "pprof", "-top", "-cum", "-nodefraction=0", "-nodecount=0", "-unit=ns", mutex
    )
    (out / f"{i}-mutex.txt").write_text(profile + "\n")
    for key, symbol in (
        ("runtime", "runtime.(*Lifetime).Unlock"),
        ("publication", "submission.(*Service).publishSubmission"),
    ):
        for line in profile.splitlines():
            fields = line.split()
            if len(fields) >= 6 and fields[5].endswith("/" + symbol):
                metrics[key + "_mutex_ns"].append(int(fields[3].removesuffix("ns")))
                break
    return metrics


def summarize(values):
    ordered = sorted(values)
    stats = dict(n=len(values), min=ordered[0], median=statistics.median(values), max=ordered[-1])
    for p in (50, 95, 99):
        if len(values) >= 100:
            stats[f"p{p}"] = ordered[math.ceil(len(values) * p / 100) - 1]
    return stats


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base")
    parser.add_argument("--candidate", default="HEAD")
    parser.add_argument("--rounds", type=int, default=3)
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    if args.rounds < 3 or sys.platform not in ("linux", "darwin"):
        parser.error("use at least three rounds on macOS or Linux")
    os.umask(0o077)
    os.chdir(HERE.parents[2])
    os.environ.update(GOMAXPROCS="4", GOFLAGS="", GOWORK="off", LC_ALL="C")
    refs = {"candidate": args.candidate}
    if args.base:
        refs = {"base": args.base, **refs}
    revisions = {
        k: output("git", "rev-parse", "--verify", "--end-of-options", v + "^{commit}")
        for k, v in refs.items()
    }
    root = Path(".cache/engine-bench")
    root.mkdir(exist_ok=True, parents=True)
    if args.out:
        dest = args.out.resolve()
        dest.mkdir(parents=True)
    else:
        dest = Path(tempfile.mkdtemp(dir=root)).resolve()
    print(dest, flush=True)
    fixtures = [Path(__file__), DATA / "lifecycle.go", *DATA.glob("*.go.tmpl")]
    manifest = dict(
        revisions=revisions,
        rounds=args.rounds,
        go=output("go", "version"),
        os=platform.system(),
        release=platform.release(),
        gomaxprocs=4,
        cgo=output("go", "env", "CGO_ENABLED"),
        real_devices="not run",
        harness={p.name: sha(p) for p in fixtures},
    )
    write(dest / "manifest.json", manifest)
    for fixture in fixtures:
        (dest / fixture.name).write_bytes(fixture.read_bytes())
    samples = {k: defaultdict(list) for k in refs}
    with tempfile.TemporaryDirectory() as tmp:
        for key, revision in revisions.items():
            print("building", key, revision, flush=True)
            (dest / key).mkdir()
            build(Path(tmp) / key, revision, dest / key)
        for i in range(args.rounds + 1):
            for key in reversed(refs) if i % 2 else refs:
                print("warmup" if not i else f"round {i}", key, flush=True)
                result = run(Path(tmp) / key, dest / key, i)
                write(dest / key / f"{i}.json", result)
                if i:
                    for metric, values in result.items():
                        samples[key][metric].extend(values)
    if any(
        sha(dest / name) != digest or sha(Path(__file__) if name == "run.py" else DATA / name) != digest
        for name, digest in manifest["harness"].items()
    ):
        raise RuntimeError("harness changed during run")
    summary = {}
    for metric in sorted(set().union(*samples.values())):
        summary[metric] = {
            k: summarize(data[metric]) for k, data in samples.items() if len(data[metric]) >= args.rounds
        }
        print(metric, *(f"{k}={v['median']}" for k, v in summary[metric].items()))
    write(dest / "summary.json", summary)
    if args.base:
        deltas = {}
        for name, stats in summary.items():
            if len(stats) == 2 and stats["base"]["median"]:
                deltas[name] = round(
                    100 * (stats["candidate"]["median"] / stats["base"]["median"] - 1), 2
                )
        write(dest / "median_change_percent.json", deltas)
    (dest / "SHA256SUMS").write_text(
        "".join(f"{sha(p)}  {p.relative_to(dest)}\n" for p in sorted(dest.rglob("*")) if p.is_file())
    )


if __name__ == "__main__":
    main()
