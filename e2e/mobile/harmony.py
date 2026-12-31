"""Live, disposable API 24 emulator + isolated real Engine peer. See README.md."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shlex
import subprocess
import tempfile
import time
import uuid

from harmony_peer import build, Peer, ROOT

BUNDLE = "app.uniclipboard.harmony.dev"
PROJECT = ROOT / "app/harmonyos"
APP = PROJECT / "entry/build/default/outputs/default/entry-default-emulator.hap"


def wait(check, label, seconds=15):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        value = check()
        if value:
            return value
        time.sleep(0.25)
    raise RuntimeError("timeout: " + label)


def digest(file):
    with file.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def source_digest():
    files = subprocess.check_output(
        ["git", "ls-files", "-zc", "--others", "--exclude-standard", "--", "bindings", "app/harmonyos",
         "app/expo/src/engine/demo*.ts", "app/expo/src/engine/demo*.json", "app/expo/assets/icon.png",
         "app/expo/src/utils/wordSelection.ts", "app/expo/src/utils/pullToDismiss.ts", "app/expo/src/utils/domainColor.ts", "app/expo/src/navigation/floatingBarScroll.ts",
         "app/expo/src/screens/pairing/catPixels.ts", "app/expo/src/screens/pairing/fingerprintCat.ts",
         "e2e/mobile/harmony*.py", "engine", "internal", "go.mod", "go.sum"],
        cwd=ROOT).decode().split("\0")
    value = hashlib.sha256()
    for file in sorted(filter(None, files)):
        value.update(file.encode() + b"\0")
        if (ROOT / file).is_file():
            value.update(digest(ROOT / file).encode())
    return value.hexdigest()


class Phone:
    def __init__(self, port, output):
        if not 10000 <= port <= 16555:
            raise ValueError("invalid emulator port")
        self.target = "127.0.0.1:" + str(port)
        self.output = output
        self.layout_path = "/data/local/tmp/unic-" + uuid.uuid4().hex + ".json"

    def hdc(self, *args):
        # Keep only command class, elapsed time and numeric status. Both the
        # layout body and the target selector can contain private information.
        started = time.monotonic()
        name = args[1].split()[0] if args[0] == "shell" else args[0]
        sample = {"command": name, "status": "timeout"}
        try:
            proc = subprocess.run(["hdc", "-t", self.target, *map(str, args)], capture_output=True,
                                  timeout=45, text=True)
            sample["status"] = proc.returncode
            status = re.search(r"(?:CODE:|errNum is:|error code[: ])\s*(-?[0-9]+)", proc.stdout, re.I)
            if status:
                sample["device_code"] = int(status.group(1))
            if proc.returncode or "[fail]" in proc.stdout.lower():
                raise RuntimeError("hdc failed in " + name)
            return proc.stdout
        except subprocess.TimeoutExpired:
            raise RuntimeError("hdc timed out in " + name) from None
        finally:
            sample["elapsed_ms"] = round((time.monotonic() - started) * 1000)
            with (self.output / "commands.jsonl").open("a") as stream:
                stream.write(json.dumps(sample) + "\n")

    def shell(self, *args):
        return self.hdc("shell", " ".join(map(str, args)))

    def install(self, bundle=BUNDLE, app=APP):
        subprocess.run(["hdc", "tconn", self.target], capture_output=True, timeout=10, check=True)
        if not self.shell("param get const.product.software.version").strip().startswith("emulator"):
            raise RuntimeError("target is not an emulator")
        if bundle in self.shell("bm dump -a"):
            raise RuntimeError("use a disposable emulator without the dev bundle")
        lock = self.shell('hidumper -s ScreenlockService -a "-all"')
        if not re.search(r"screenLocked\s+false", lock):
            raise RuntimeError("an unlocked disposable emulator is required")
        self.shell("power-shell wakeup")
        if "install bundle successfully" not in self.hdc("install", app):
            raise RuntimeError("HAP installation failed")

    def remove_bundle(self, bundle, receipt):
        receipt["stopped"] = False
        receipt["removed"] = False
        try:
            self.shell("aa force-stop", bundle)
            receipt["stopped"] = not self.shell("pidof", bundle).strip()
        finally:
            receipt["removed"] = "uninstall bundle successfully" in self.hdc("uninstall", bundle).lower()
        if not receipt["stopped"] or not receipt["removed"]:
            raise RuntimeError("test bundle cleanup failed")

    def launch(self):
        start = time.monotonic()
        reply = self.shell("aa start -a EntryAbility -b", BUNDLE)
        if "start ability successfully" not in reply:
            pid = self.shell("pidof", BUNDLE).strip()
            raise RuntimeError(f"missing ability start acknowledgement, process present={pid.isdecimal()}")
        self.element("page-title")
        return round((time.monotonic() - start) * 1000)

    def nodes(self):
        def flatten(node, card=None, dialog=None):
            attrs = node["attributes"]
            if attrs.get("id") == "peer-card":
                card = attrs["bounds"]
            if dialog is None and "dialog" in attrs.get("type", "").lower():
                dialog = attrs["hierarchy"]
            attrs["dialog"] = dialog
            attrs["card"] = card
            yield attrs
            for child in node.get("children", []):
                yield from flatten(child, card, dialog)
        try:
            receipt = self.shell("uitest dumpLayout -p", self.layout_path)
            if "DumpLayout saved to:" not in receipt or self.layout_path not in receipt:
                raise RuntimeError("UI driver did not confirm the layout dump")
            raw = self.shell("cat", self.layout_path)
            if not raw.lstrip().startswith("{"):
                raise RuntimeError("UI driver returned no layout after a successful dump")
            return list(flatten(json.loads(raw)))
        finally:
            self.shell("rm -f", self.layout_path)

    def element(self, selector, seconds=15):
        def find():
            return next((node for node in self.nodes() if selector in (node.get("id"), node.get("text"), node.get("type"))
                         and node.get("visible") != "false"), None)
        return wait(find, "UI observation", seconds)

    def tap(self, selector):
        self.click(self.element(selector))

    def search_text(self, value):
        self.element("history-search-input")
        if "No Error" not in self.shell("uitest uiInput text", shlex.quote(value)):
            raise RuntimeError("could not enter the synthetic query")

    def review(self, fingerprint, reject):
        nodes = self.nodes()
        cards = [n for n in nodes if n.get("id") == "peer-card"]
        if len(cards) != 1:
            raise RuntimeError("ambiguous peer list")
        card = [n for n in nodes if n["card"] == cards[0]["bounds"]]
        control = "remove-peer" if reject else "approve"
        matches = [n for n in card if n.get("id") == control]
        observed = [n.get("text") for n in card if n.get("id") == "peer-fingerprint"]
        names = [n.get("text") for n in card if n.get("id") == "review-name"]
        if len(matches) != 1 or observed != [fingerprint] or names != ["Unic Lab"]:
            raise RuntimeError("review identity mismatch")
        scope = [n.get("text") for n in card if n.get("id") == "review-scope-label"]
        if not reject and scope != ["自动同步"]:
            raise RuntimeError("expected the reviewed automatic sync scope")
        if reject:
            self.end_review(matches[0], "拒绝")
        else:
            self.click(matches[0])

    def end_review(self, action, label):
        assert action["id"] == "remove-peer" and action["text"] == label
        self.click(action)

        def closed():
            nodes = self.nodes()
            assert not any(n.get("dialog") is not None for n in nodes), "unexpected secondary dialog"
            return not any(n.get("id") in ("sheet-surface", "peer-card") for n in nodes)

        wait(closed, "one tap closes the reviewed request")

    def wait_for_vote(self):
        def waiting():
            nodes = self.nodes()
            assert not any(n.get("dialog") is not None for n in nodes), "unexpected secondary dialog"
            if not any(n.get("id") == "review-waiting" for n in nodes):
                return None
            assert not any(n.get("id") == "approve" for n in nodes)
            assert any(n.get("id") == "sheet-title" and n["text"] == "等待对方确认" for n in nodes)
            return nodes
        return wait(waiting, "one-tap approval stays in the sheet")

    def click(self, item):
        x, y, right, bottom = map(int, re.findall(r"\d+", item["bounds"]))
        if item.get("enabled") == "false":
            raise RuntimeError("control disabled")
        self.shell("uitest uiInput click", (x+right)//2, (y+bottom)//2)

    def screenshot(self, name):
        target = self.output / (name + ".png")
        # A concurrent display recording can leave a zero-byte capture despite
        # a successful hdc transfer. Keep the first artifact and recapture once.
        for attempt in range(2):
            path = "/data/local/tmp/unic-" + uuid.uuid4().hex + ".png"
            try:
                self.shell("uitest screenCap -p", path)
                self.hdc("file", "recv", path, target)
            finally:
                self.shell("rm -f", path)
            with target.open("rb") as stream:
                if stream.read(8) == b"\x89PNG\r\n\x1a\n":
                    stream.seek(-8, 2)
                    if stream.read() == b"IEND\xaeB\x60\x82":
                        return
            if not attempt:
                target.rename(target.with_suffix(".incomplete"))
        raise RuntimeError("incomplete screenshot: " + name)

    def memory(self):
        pid = self.shell("pidof", BUNDLE).strip()
        if not pid.isdecimal():
            raise RuntimeError("missing process")
        result = self.shell("hidumper --mem", pid)
        return int(re.search(r"^\s*Total\s+(\d+)", result, re.M)[1])


def nearby_methods(phone, capture=False):
    # Use the same transitions on the live build and the empty Demo. Never
    # record an actual discovery label, pairing code or system invitation.
    phone.tap("添加设备")
    phone.element("nearby-status")
    nodes = phone.nodes()
    ids = {node.get("id") for node in nodes}
    assert {"sheet-surface", "device-summary", "pair-scan", "pair-enter", "pair-show", "nearby-close"} <= ids
    bounds = phone.element("sheet-surface")["bounds"]
    if capture:
        phone.screenshot("nearby-search")
    phone.tap("nearby-close")
    phone.element("pair-resume")
    assert not any(n.get("id") in ("nearby-status", "nearby-label") for n in phone.nodes())
    if capture:
        phone.screenshot("nearby-stopped")
    phone.tap("pair-resume")
    phone.element("nearby-status")
    phone.tap("pair-enter")
    phone.element("pair-input")
    assert not any(n.get("id") == "nearby" for n in phone.nodes())
    if capture:
        phone.screenshot("nearby-enter")
    phone.shell("uitest uiInput keyEvent Back")
    phone.element("nearby-status")
    assert phone.element("sheet-surface")["bounds"] == bounds
    phone.tap("pair-show")
    phone.element("pair-generate")
    phone.element("pair-qr")
    phone.tap("pair-back")
    phone.element("nearby-status")
    phone.tap("dismiss")
    wait(lambda: not any(n.get("id") in ("nearby", "sheet-surface") for n in phone.nodes()), "sheet closed")
    phone.element("device-summary")


def review(phone, peer, reject):
    phone.tap("添加设备")
    phone.tap("pair-show")
    phone.tap("生成配对码")
    code = phone.element("pair-code", 30)["text"]
    op = peer.call("joinCode", dict(request_id=str(uuid.uuid4()), code=code))

    def done():
        entry = next((i for i in peer.call("state")["operations"] if i["id"] == op), None)
        if entry and entry["phase"] == "failed":
            raise RuntimeError("pairing failed")
        return entry and entry["phase"] == "succeeded"

    wait(done, "handshake", 45)
    devices = wait(peer.devices, "pending")
    assert len(devices) == 1
    device = devices[0]
    assert device["trust"] == "pending" and device["fingerprint"]
    phone.tap("完整指纹")
    phone.element(device["fingerprint"])
    assert not peer.items()
    if reject:
        phone.review(device["fingerprint"], True)
        phone.element("还没有配对的设备")
        wait(lambda: not any(n.get("id") in ("review-peer", "peer-card", "approve") or
                             n.get("text") == device["fingerprint"] for n in phone.nodes()),
             "pending review disappears after rejection")
        assert all(d["trust"] != "trusted" and not any(b["state"] == "authorized"
                   for b in d.get("bindings", [])) for d in peer.devices())
        assert not peer.items()
        return
    request = dict(id=device["id"], expected_revision=device["revision"],
                   expected_fingerprint=device["fingerprint"],
                   bindings=[dict(id=b["id"], expected_revision=b["revision"])
                             for b in device["bindings"] if b["state"] == "pending"])
    changed = peer.call("rename", dict(id=device["id"], expected_revision=device["revision"], name="Lab Phone"))
    assert changed["revision"] != device["revision"]
    try:
        peer.call("approve", request)
    except ValueError as error:
        assert str(error) == "approve/conflict"
        unchanged = peer.devices()[0]
        assert unchanged["trust"] == "pending"
        assert all(b["state"] == "pending" for b in unchanged["bindings"])
    else:
        raise AssertionError("stale approval succeeded")
    # Hold the other peer pending to exercise the actual one-sided grant.
    phone.review(device["fingerprint"], False)
    for resumed in (False, True):
        if resumed:
            phone.shell("uitest uiInput keyEvent Home")
            wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "background review")
            phone.launch()
        nodes = phone.wait_for_vote()
        assert [n["text"] for n in nodes if n.get("id") == "peer-fingerprint"] == [device["fingerprint"]]
        assert sum(n.get("id") == "review-waiting" for n in nodes) == 1
        assert not any(n.get("dialog") is not None or n.get("id") == "approve" for n in nodes)
    assert peer.devices()[0]["trust"] == "pending" and not peer.items()
    peer.call("approve", dict(request, expected_revision=changed["revision"], pairing_scope="both"))
    phone.element("已连接", 35)
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "connected review closes")
    wait(lambda: any(b["connection"] == "connected" for b in peer.devices()[0]["bindings"]), "connection", 30)
    return device["id"]


def return_attachment(phone, peer, target, fixture, image):
    sent = peer.commit(file=fixture, image=image, target=target)
    assert sent["sync_disposition"] == "queued"
    if not image:
        phone.tap("tool-更多")
        phone.tap("layout-list")
    phone.element("history-image-0" if image else fixture.name, 40)
    if image:
        phone.tap("history-row-0")
        phone.tap("detail-copy")
        phone.tap("authorize-image")
        phone.element("已复制")
        phone.tap("detail-back")
        phone.tap("add")
        phone.tap("quick-clipboard")
        phone.tap("paste")
        phone.element("剪贴板图片.png")
        phone.tap("移除")
        phone.tap("dismiss")
    phone.screenshot("image" if image else "file")
    phone.tap("history-row-0")
    phone.tap("detail-send")
    phone.tap("send-target")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "send closes to detail")
    phone.tap("detail-back")
    kind = "image" if image else "files"

    def returned():
        return [i for i in peer.items() if i["kind"] == kind and i["origin"]["kind"] == "remote_device"]

    matches = wait(returned, "return " + kind, 40)
    assert len(matches) == 1
    path = peer.directory.parent / ("received-" + kind)
    peer.export(matches[0]["id"], path, image=image)
    assert path.read_bytes() == fixture.read_bytes()


def verify_system_share(phone, result):
    # The three newest records are the returned document, PNG and text.
    # Only observe the system chooser. No share destination is selected.
    phone.tap("tool-更多")
    phone.tap("history-select")
    for index in range(3):
        phone.tap(f"history-row-{index}")
    assert phone.element("history-count")["text"] == "已选择 3 项"
    phone.screenshot("mixed-selection")
    phone.tap("selected-分享")
    phone.element("华为分享")
    phone.screenshot("mixed-share")
    summary = [re.sub(r"\s+", "", n["text"]) for n in phone.nodes() if n.get("text")]
    assert any("1张图片和2个文件" in text for text in summary), "expected a three-file batch"
    phone.shell("uitest uiInput keyEvent Back")
    wait(lambda: not any(n.get("text") == "华为分享" for n in phone.nodes()), "share chooser dismissed")
    assert phone.element("history-count")["text"] == "已选择 3 项"
    phone.tap("history-done")
    phone.element("history-row-2")
    result["mixed_share_cancelled"] = True
    phone.tap("history-row-2")
    source = phone.element("record-text")["text"]
    phone.tap("detail-words")
    phone.tap("word-0")
    phone.tap("picker-expand")
    phone.tap("picker-editor")
    phone.shell("uitest uiInput text Studio")
    phone.shell("uitest uiInput keyEvent Back")
    edited = phone.element("picker-editor")["text"]
    assert "Studio" in edited and edited != source
    phone.tap("picker-share")
    phone.element("华为分享")
    assert sum(n.get("text") == edited for n in phone.nodes()) >= 2
    phone.screenshot("edited-share")
    phone.shell("uitest uiInput keyEvent Back")
    wait(lambda: not any(n.get("text") == "华为分享" for n in phone.nodes()), "edited share cancelled")
    assert phone.element("picker-editor")["text"] == edited
    phone.tap("picker-copy")
    phone.tap("picker-back")
    assert phone.element("record-text")["text"] == source
    phone.tap("detail-back")
    phone.tap("add")
    phone.tap("quick-clipboard")
    phone.tap("paste")
    wait(lambda: phone.element("draft")["text"] == edited, "edited pasteboard readback")
    phone.tap("dismiss")
    result["edited_share_and_copy"] = True


def exchange(phone, peer, result):
    target = review(phone, peer, False)
    result["fingerprints_and_revisions"] = True
    result["one_tap_wait_before_peer_approval"] = True
    phone.tap("tab-0")
    fixture = "Hello from Unic"
    sent = peer.commit(text=fixture, target=target)
    assert sent["sync_disposition"] == "queued"
    phone.element(fixture, 45)
    phone.tap("history-row-0")
    phone.tap("detail-copy")
    phone.element("已写入剪贴板，未回读")
    phone.tap("detail-back")
    phone.tap("add")
    phone.tap("quick-clipboard")
    phone.tap("paste")
    wait(lambda: phone.element("draft")["text"] == fixture, "pasteboard readback")
    assert len(peer.items()) == 1
    result["text_paste"] = True
    phone.tap("save")
    phone.element("已保存到本机")
    assert len(peer.items()) == 1
    result["local_save_no_echo"] = True
    phone.tap("history-row-0")
    phone.tap("detail-send")
    phone.tap("send-target")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "send closes to detail")
    phone.tap("detail-back")
    phone.element("已发送", 30)

    def echoed():
        return [i for i in peer.items() if i["origin"]["kind"] == "remote_device"]

    received = wait(echoed, "explicit return", 30)
    assert peer.call("text", received[0]["id"])["text"] == fixture
    result["explicit_return"] = True
    phone.screenshot("text")
    phone.shell("aa force-stop", BUNDLE)
    wait(lambda: not phone.shell("pidof", BUNDLE).strip(), "native process exit")
    phone.launch()
    phone.element(fixture)
    result["history_reopened"] = True
    phone.tap("tool-搜索")
    phone.element("search-suggestions")
    phone.search_text("Unic Hello")
    phone.tap("result-row-0")
    assert phone.element("record-text")["text"] == fixture
    phone.tap("detail-back")
    assert phone.element("history-search-input")["text"] == "Unic Hello"
    phone.tap("history-search-close")
    phone.element("history-row-0")
    result["native_search_reopened"] = True
    assert len(echoed()) == 1
    # History is available from disk before the new process establishes a
    # session. A cached connection on the sender alone cannot prove recovery.
    phone.tap("tab-1")
    phone.element("已连接", 35)
    wait(lambda: any(b["connection"] == "connected" for b in peer.devices()[0]["bindings"]),
         "peer reconnected after app restart", 30)
    phone.tap("tab-0")
    phone.element(fixture)
    result["reconnected_after_restart"] = True
    picture = PROJECT / "AppScope/resources/base/media/app_icon.png"
    return_attachment(phone, peer, target, picture, True)
    result["image_paste_and_return"] = True
    document = peer.directory.parent / "Unic-document.bin"
    document.write_bytes(bytes(range(256)) * 2049)
    return_attachment(phone, peer, target, document, False)
    result["file_return"] = True
    result["stage"] = "system-share"
    verify_system_share(phone, result)
    assert len(echoed()) == 3
    phone.tap("tab-1")
    phone.tap("paired-0")
    phone.tap("peer-name-input")
    phone.shell("uitest uiInput text Studio")
    phone.shell("uitest uiInput keyEvent Back")
    name = phone.element("peer-name-input")["text"]
    assert "Studio" in name
    phone.tap("peer-rename")
    wait(lambda: phone.element("peer-title")["text"] == name, "renamed peer header")
    phone.tap("dismiss")
    phone.shell("aa force-stop", BUNDLE)
    wait(lambda: not phone.shell("pidof", BUNDLE).strip(), "exit after rename")
    phone.launch()
    phone.tap("tab-1")
    phone.tap("paired-0")
    assert phone.element("peer-title")["text"] == name
    result["peer_name_reopened"] = True


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, required=True)
    args = parser.parse_args()
    if not __debug__:
        raise RuntimeError("assertions must be enabled")
    output = ROOT / ".artifacts/harmonyos" / time.strftime("run-%Y%m%d-%H%M%S")
    output.mkdir(parents=True)
    print(output.relative_to(ROOT), flush=True)
    phone = Phone(args.port, output)
    result = {"verdict": "NOT_RUN", "base": subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip(), "hap_sha256": digest(APP),
        "source_sha256": source_digest(), "target": "HarmonyOS API 24 arm64 emulator", "case": "mobile.harmony"}
    start = time.monotonic()
    installed = False
    try:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            lib = build(root)
            result["host_sha256"] = digest(lib)
            phone.install()
            installed = True
            result["verdict"] = "FAIL"
            result["launch_to_header_ms"] = phone.launch()
            phone.element("还没有记录")
            phone.screenshot("home")
            result["pss_kib"] = phone.memory()
            result["stage"] = "settings"
            phone.tap("tab-2")
            phone.tap("sync-switch")
            phone.element("同步已暂停")
            phone.tap("settings-history")
            phone.tap("retention-days")
            phone.tap("retention-days-90")
            wait(lambda: "90 天" in phone.element("retention-days")["text"], "saved retention")
            phone.shell("aa force-stop", BUNDLE)
            phone.launch()
            phone.tap("tab-2")
            phone.element("同步已暂停")
            phone.tap("settings-history")
            assert "90 天" in phone.element("retention-days")["text"]
            result["retention_reopened"] = True
            phone.screenshot("retention")
            phone.tap("tool-返回")
            phone.tap("sync-switch")
            phone.element("同步已开启")
            result["settings_restart"] = True
            phone.screenshot("settings")
            phone.tap("tab-1")
            nearby_methods(phone)
            result["nearby_open_close"] = True
            phone.screenshot("devices")
            result["stage"] = "review"
            with Peer(lib, root / "reject") as rejected:
                review(phone, rejected, True)
            result["rejected"] = True
            with Peer(lib, root / "peer") as peer:
                exchange(phone, peer, result)
            if result["source_sha256"] != source_digest() or result["hap_sha256"] != digest(APP):
                raise RuntimeError("candidate changed during acceptance")
            result["stage"] = "complete"
            result["verdict"] = "PASS"
    finally:
        try:
            if installed:
                try:
                    if result["verdict"] == "FAIL" and (result.get("text_paste") or result.get("stage") == "settings"):
                        phone.screenshot("failure")
                finally:
                    phone.remove_bundle(BUNDLE, result)
        finally:
            if installed and not (result.get("stopped") and result.get("removed")):
                result["verdict"] = "FAIL"
            result["elapsed_s"] = round(time.monotonic() - start, 1)
            (output / "result.json").write_text(json.dumps(result, indent=2) + "\n")
            print(json.dumps(result), flush=True)


if __name__ == "__main__":
    main()
