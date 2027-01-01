"""API 24 diagnostics. Build a separate development HAP with a loopback-only owner service."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import uuid
from zipfile import ZipFile

from harmony import APP, BUNDLE, ROOT, Phone, digest, source_digest, wait

REPORT_ID = "UR-TEST-0000-0000-0001"
ORIGIN = "https://reports.uniclipboard.app/v1/reports"


def build(stage, output):
    project = stage / "app/harmonyos"
    files = subprocess.check_output(["git", "ls-files", "-z", "app/harmonyos"], cwd=ROOT).decode()
    for file in filter(None, files.split("\0")):
        target = stage / file
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(ROOT / file, target)
    (stage / "bindings").symlink_to(ROOT / "bindings", target_is_directory=True)
    client = ROOT / "internal/supportreports/client.go"
    mock = Path(__file__).with_name("harmony_report_service.go.txt")
    source = client.read_text()
    marker = f'const endpoint = "{ORIGIN}"'
    if source.count(marker) != 1:
        raise RuntimeError("unknown report destination")
    replacement = stage / "client.go"
    replacement.write_text(source.replace(marker, "var endpoint = localReportService()"))
    overlay = stage / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(client): str(replacement),
                                              str(client.with_name("report_lab.go")): str(mock)}}))
    env = dict(os.environ, GOFLAGS=f"-overlay={overlay}")
    with (output / "build.log").open("w") as log:
        for command in (["./build-engine.sh"], ["ohpm", "install", "--all"],
                        ["hvigorw", "--mode", "module", "-p", "product=default", "-p", "module=entry@default",
                         "-p", "buildMode=debug", "assembleHap", "--no-daemon"], ["./sign-emulator.sh"]):
            subprocess.run(command, cwd=project, env=env, check=True, stdout=log, stderr=subprocess.STDOUT)
    hap = stage / APP.relative_to(ROOT)
    with ZipFile(hap) as archive:
        lib = archive.read("libs/arm64-v8a/libunic_engine.so")
        if REPORT_ID.encode() not in lib or ORIGIN.encode() in lib:
            raise RuntimeError("expected a loopback-only report client")
    return hap


def exercise(phone):
    def open_sheet():
        phone.tap("settings-reports")
        phone.element("support-report-summary")
        if phone.element("sheet-title")["text"] != "诊断报告":
            raise RuntimeError("expected the report bottom sheet")

    def dismiss():
        phone.shell("uitest uiInput keyEvent Back")
        wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "report sheet dismissed")
        phone.element("settings-reports")

    phone.launch()
    phone.tap("tab-2")
    phone.shell("uitest uiInput swipe 600 1860 600 530 900")
    phone.tap("settings-diagnostics")
    phone.element("settings-reports")
    phone.screenshot("diagnostics")
    open_sheet()
    if any(n.get("id") == "support-report-id" for n in phone.nodes()):
        raise RuntimeError("receipt before consent")
    phone.screenshot("preview")
    dismiss()
    open_sheet()
    phone.tap("确认上传")
    if phone.element("support-report-id")["text"] != REPORT_ID:
        raise RuntimeError("unexpected receipt")
    phone.screenshot("receipt")
    dismiss()
    open_sheet()
    phone.tap("以往报告")
    phone.element(REPORT_ID)
    phone.element("support-report-summary")
    phone.screenshot("history")
    phone.tap(REPORT_ID)
    phone.tap("删除报告")
    phone.screenshot("delete-confirmation")
    phone.tap("取消")
    phone.element("support-report-id")
    phone.tap("删除报告")
    phone.tap("确认删除")
    phone.element("已删除报告。")
    if any(n.get("text") == REPORT_ID for n in phone.nodes()):
        raise RuntimeError("deleted receipt still visible")
    phone.screenshot("deleted")
    dismiss()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", required=True, type=int)
    args = parser.parse_args()
    output = ROOT / ".artifacts/harmony-reports" / ("run-" + uuid.uuid4().hex[:8])
    output.mkdir(parents=True)
    print(output, flush=True)
    phone = Phone(args.port, output)
    result = {"verdict": "NOT_RUN", "transport": "loopback fixture", "source": source_digest(),
              "fixture": digest(Path(__file__).with_name("harmony_report_service.go.txt")),
              "head": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()}
    installed = False
    try:
        with tempfile.TemporaryDirectory() as temp:
            hap = build(Path(temp), output)
            result["hap_sha256"] = digest(hap)
            phone.install(BUNDLE, hap)
            installed = True
            result["verdict"] = "FAIL"
            exercise(phone)
            result["verdict"] = "PASS"
    finally:
        try:
            if installed:
                try:
                    if result["verdict"] == "FAIL":
                        phone.screenshot("failure")
                finally:
                    phone.remove_bundle(BUNDLE, result)
        except Exception:
            result["verdict"] = "FAIL"
            raise
        finally:
            (output / "result.json").write_text(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
