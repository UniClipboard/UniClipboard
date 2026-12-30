"""Capture the complete Expo scene inventory on a disposable HarmonyOS emulator."""
import argparse
from contextlib import nullcontext
import json
from pathlib import Path
import re
import time
import zipfile

from PIL import Image

from harmony import APP, PROJECT, Phone, ROOT, digest, source_digest, wait

BUNDLE = 'app.uniclipboard.harmony.demo.dev'
DEMO = PROJECT / "build/demo/entry/build/default/outputs/default/entry-default-emulator.hap"
SCENES = ROOT / "app/expo/src/engine/demoScenes.json"
# Independent UI observations, not another set of fixture data.
EXPECTED = {
    "lan-approval-new": ("核对配对指纹", "像素猫", "自动同步", "approve"),
    "lan-approval-trusted": ("已信任设备", "允许局域网直连"),
    "lan-approval-waiting": ("等待对方确认", "取消", "review-waiting", "完整指纹"),
    "pairing-approval": ("核对配对指纹", "Studio Mac Mini", "完整指纹"),
    "home": ("欢迎使用 Unic。", "transfer-progress", "history-image"),
    "home-empty": ("还没有记录", "add"),
    "devices": ("已配对设备 · 5", "连接中", "已暂停"),
    "devices-empty": ("还没有配对的设备", "添加设备"),
    "devices-pending": ("待核对 · 1", "核对", "Studio Mac Mini"),
    "settings": ("demo@uniclipboard.app", "设备同步", "存储与缓存"),
    "settings-permissions": ("剪贴板访问权限", "需要权限", "写入剪贴板"),
    "settings-storage": ("存储与缓存", "存储上限", "保留策略"),
    "settings-account": ("云账号", "demo@uniclipboard.app", "云中转用量", "删除云账号"),
    "send-sheet": ("发送到", "一键群发", "send-target"),
    "onboarding": ("欢迎使用 Unic", "跳过", "下一步"),
}
EXCLUDED = {"settings-storage": {"数据迁移", "从旧版本迁移"},
            "home-empty": {"transfer-progress", "history-row-0"},
            "devices-empty": {"review-peer", "peer-card", "MacBook Pro"},
            "devices-pending": {"approve", "sheet-title"},
            "lan-approval-trusted": {"完整指纹"}, "lan-approval-waiting": {"approve"}}


def check_packages(ids):
    with zipfile.ZipFile(DEMO) as demo, zipfile.ZipFile(APP) as native:
        assert not any(n.endswith(".so") for n in demo.namelist())
        assert "ohos.permission." not in demo.read("module.json").decode()
        assert not any("rawfile/" in n and n.endswith(".json") for n in native.namelist())
        assert all("libs/arm64-v8a/" + n in native.namelist() for n in ("libunic.so", "libunic_engine.so"))
        abc = native.read("ets/modules.abc")
        assert not any(s in abc for s in (b"UNIC_DEMO_SCENE", b"demo@uniclipboard.app", b"demo-device-mac"))
        raw = {Path(n).stem for n in demo.namelist() if "/rawfile/" in n and n.endswith(".json")}
        assert raw == set(ids) | {"catalog"}
        for package in (demo, native):
            code = package.read("ets/modules.abc")
            for marker in ("setup-migration", "发现旧版数据", "从旧版本迁移"):
                assert marker.encode() not in code, marker


def check_system_bars(screenshot):
    # These phone emulator profiles have a 39 vp status area. Take the modal
    # background color on either side, away from system glyphs and controls.
    with Image.open(screenshot) as image:
        rgb = image.convert("RGB")
        width, height = rgb.size

        def band(y):
            colors = rgb.crop((width * 2 // 5, y, width * 3 // 5, y + 1)).getcolors(width)
            return max(colors)[1]

        status, page = band(height // 40), band(height // 19)
        if status != page:
            raise RuntimeError(f"status color {status} differs from page {page}")
        return status


def observe(phone, key):
    def matches():
        nodes = phone.nodes()
        values = {s for n in nodes if n.get("visible") != "false" for s in (n.get("id"), n.get("text"))}
        if set(EXPECTED[key]) <= values and not values.intersection(EXCLUDED.get(key, set())):
            return True
        return False
    wait(matches, key, 10)


# Profile density is 480 dpi. The same controls must stay anchored through
# approval without a second confirmation surface.
REVIEW_HEIGHT = {"lan-approval-new": 560, "pairing-approval": 560,
                 "lan-approval-trusted": 352, "lan-approval-waiting": 560}


def unique(nodes, identifier):
    matches = [n for n in nodes if n.get("id") == identifier]
    if len(matches) != 1:
        raise AssertionError("expected exactly one " + identifier)
    return matches[0]


def geometry(nodes, key, waiting):
    def bounds(identifier):
        return list(map(int, re.findall(r"-?\d+", unique(nodes, identifier)["bounds"])))

    anchored = {name: bounds(name) for name in
                ("sheet-surface", "dismiss", "review-device", "review-name")}
    closing = waiting and key == "pairing-approval"
    anchored["remove-peer"] = bounds("close-review" if closing else "remove-peer")
    if REVIEW_HEIGHT[key] == 560:
        anchored["identity"] = bounds("review-identity")
    if key in ("lan-approval-new", "pairing-approval"):
        assert unique(nodes, "review-scope-label")["text"] == "自动同步"
    if key == "lan-approval-new":
        anchored["scope"] = bounds("review-scope")
    title = bounds("sheet-title")
    anchored["title_center"] = [(title[0]+title[2]) / 2, (title[1]+title[3]) / 2]
    anchored["title"] = title
    anchored["primary"] = bounds("review-waiting" if waiting else "approve")
    assert not any(n.get("id") == ("approve" if waiting else "review-waiting") for n in nodes)
    assert unique(nodes, "close-review" if closing else "remove-peer")["text"] == (
        "关闭" if closing else "取消" if waiting else "拒绝")
    left, top, right, bottom = anchored["sheet-surface"]
    assert bottom - top == REVIEW_HEIGHT[key] * 3
    assert top < anchored["primary"][1] < anchored["primary"][3] < anchored["remove-peer"][1] < bottom
    return anchored


def verify_vote(phone, key, before, record, seed):
    if record:
        from harmony_record import capture
    with capture(phone, key, before["sheet-surface"]) if record else nullcontext():
        phone.tap("approve")
        nodes = phone.wait_for_vote()
        expected = "Studio Mac Mini" if key == "pairing-approval" else "Mark 的 MacBook Pro"
        assert unique(nodes, "review-name")["text"] == expected
        after = geometry(nodes, key, True)
        assert after == before, (before, after)
    phone.screenshot(key + "-after")
    if "identity" in before:
        # The two detailed scenes render a cat by default. Inspect the full
        # fingerprint of the waiting peer without interrupting the recording.
        reviewed, = [d for d in seed["devices"] if d["trust"] == "pending"]
        phone.tap("完整指纹")
        assert phone.element("peer-fingerprint")["text"] == reviewed["fingerprint"]
    if key == "pairing-approval":
        phone.tap("close-review")
        phone.element("已配对设备 · 1")
        assert not any(n.get("id") in ("peer-card", "review-peer") for n in phone.nodes())
        return after
    verify_lan_end(phone, key, "cancel", record)
    return after


def verify_lan_end(phone, key, action, record):
    if record:
        from harmony_record import capture
    name = key + "-" + action
    control = phone.element("remove-peer")
    with capture(phone, name, None) if record else nullcontext():
        phone.end_review(control, "取消" if action == "cancel" else "拒绝")
    phone.screenshot(name)
    phone.tap("tab-1")
    trusted = key == "lan-approval-trusted"
    phone.element("已配对设备 · 2" if trusted else "已配对设备 · 3")
    nodes = phone.nodes()
    assert not any(n.get("id") in ("review-peer", "peer-card") for n in nodes)
    assert any(n.get("text") == "Mark 的 MacBook Pro" for n in nodes) == trusted
    if trusted:
        phone.tap("Mark 的 MacBook Pro")
        phone.element("跨网络同步")
        detail = phone.nodes()
        assert not any(n.get("text") == "局域网直连" for n in detail)
        switches = [n for n in detail if n["type"] == "Toggle"]
        assert len(switches) == 1 and switches[0]["checked"] == "true"
        phone.tap("dismiss")


def verify_history(phone):
    x, y, right, bottom = map(int, re.findall(r"\d+", phone.element("history-row-0")["bounds"]))
    mid = (y + bottom) // 2
    phone.shell("uitest uiInput swipe", right - 100, mid, x + 100, mid, 1300)
    phone.element("删除")
    assert not any(n.get("id") == "sheet-surface" for n in phone.nodes())
    phone.shell("uitest uiInput swipe", x + 160, mid, right - 390, mid, 1200)
    phone.tap("history-row-0")
    phone.element("记录详情")
    phone.tap("发送到")
    phone.element("一键群发")
    phone.shell("uitest uiInput keyEvent Back")
    phone.element("记录详情")
    phone.shell("uitest uiInput keyEvent Back")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "detail dismissal")
    # The shared home fixture fills one page. Add one synthetic record to cross that boundary.
    phone.tap("add")
    phone.tap("paste-local")
    phone.tap("save")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "save dismissal")
    for _ in range(6):
        if any(n.get("text") == "加载更多" and int(re.findall(r"\d+", n["bounds"])[3]) < 1800
               for n in phone.nodes()):
            break
        phone.shell("uitest uiInput swipe 540 1620 540 410 2300")
    phone.tap("加载更多")
    phone.shell("uitest uiInput swipe 540 1630 540 1040 1140")
    phone.element("history-row-20")
    phone.element("still.bmp")
    phone.screenshot("appended")
    phone.tap("tab-1")
    phone.element("添加设备")
    phone.tap("tab-0")
    phone.element("still.bmp")
    assert not any(n.get("id") == "history-row-0" for n in phone.nodes())


def verify_send_scope(phone):
    phone.tap("selection-mode")
    phone.tap("send-target")
    nodes = phone.nodes()
    assert unique(nodes, "send-selected")["text"] == "发送给已选的 1 台设备"
    assert not any(n.get("id") == "broadcast" for n in nodes)
    assert sum(n.get("id") == "send-target" and n.get("checked") == "true" for n in nodes) == 1
    phone.screenshot("selected-device")
    phone.tap("selection-mode")
    phone.element("broadcast")
    assert not any(n.get("id") == "send-selected" for n in phone.nodes())


def verify_paused_sync(phone):
    phone.tap("settings-storage")
    phone.tap("保留策略")
    phone.element("自动清理")
    phone.shell("uitest uiInput keyEvent Back")
    phone.element("保留策略")
    phone.tap("tool-返回")
    phone.element("settings-storage")
    phone.tap("sync-switch")
    phone.element("同步已暂停")
    phone.tap("tab-0")
    phone.tap("history-row-0")
    phone.tap("发送到")
    phone.element("设备同步已暂停")
    nodes = phone.nodes()
    assert not any(n.get("id") in ("broadcast", "send-target", "send-selected") for n in nodes)
    assert any(n.get("id") == "send-disabled" and n["enabled"] == "false" for n in nodes)
    phone.screenshot("paused-sync")
    phone.tap("前往设置开启同步")
    phone.element("同步已暂停")


def main():
    if not __debug__:
        raise RuntimeError("enable Python assertions")
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, required=True)
    parser.add_argument("--record-approvals", action="store_true", help="record approval, rejection and cancellation")
    args = parser.parse_args()
    scenes = [x for x in json.loads(SCENES.read_text())["scenes"] if x["id"] != "setup-migration"]
    ids = [x["id"] for x in scenes]
    if set(ids) != set(EXPECTED) or len(set(ids)) != len(ids):
        raise RuntimeError("check the Expo scene inventory and add matching observations")
    check_packages(ids)
    out = ROOT / ".artifacts/harmony-demo" / time.strftime("scenes-%Y%m%d-%H%M%S")
    out.mkdir(parents=True)
    print(out.relative_to(ROOT), flush=True)
    phone = Phone(args.port, out)
    receipt = {"source": source_digest(), "demo_hap": digest(DEMO), "native_hap": digest(APP),
               "registry": digest(SCENES), "cases": {}, "verdict": "FAIL"}
    phone.install(BUNDLE, DEMO)
    try:
        # Exercise the real launcher, return path and in-memory scene reset.
        phone.shell("aa start -a EntryAbility -b", BUNDLE)
        phone.element("演示场景")
        phone.screenshot("catalog")
        check_system_bars(out / "catalog.png")
        phone.tap("scene-lan-approval-trusted")
        observe(phone, "lan-approval-trusted")
        handle = unique(phone.nodes(), "sheet-handle")
        x, y, right, bottom = map(int, re.findall(r"\d+", handle["bounds"]))
        phone.shell("uitest uiInput swipe", (x+right)//2, (y+bottom)//2, (x+right)//2, bottom+740, 1450)
        wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "drag dismissal")
        phone.tap("tab-1")
        phone.element("review-peer")
        phone.tap("tab-0")
        phone.shell("uitest uiInput keyEvent Back")
        for key in ("lan-approval-new", "lan-approval-trusted"):
            phone.tap("scene-" + key)
            observe(phone, key)
            verify_lan_end(phone, key, "reject", args.record_approvals)
            receipt[key + "-reject"] = True
            phone.tap("tab-0")
            phone.shell("uitest uiInput keyEvent Back")
        phone.tap("scene-home-empty")
        observe(phone, "home-empty")
        receipt["catalog_reset"] = True
        for scene in scenes:
            key = scene["id"]
            assert re.fullmatch("[a-z0-9-]+", key)
            phone.shell("aa force-stop", BUNDLE)
            # Process exit alone can precede removal of the previous UI mission.
            wait(lambda: not phone.shell("pidof", BUNDLE).strip() and BUNDLE not in phone.shell("aa dump -a"),
                 "previous demo mission exit")
            start = time.monotonic()
            cmd = phone.shell("aa start -a EntryAbility -b", BUNDLE, "--ps UNIC_DEMO_SCENE", key)
            if "start ability successfully" not in cmd:
                raise RuntimeError("could not launch " + key)
            entry = {"status": "FAIL"}
            try:
                observe(phone, key)
                entry["status"] = "PASS"
            except RuntimeError as error:
                entry["reason"] = str(error)
            phone.screenshot(key)
            try:
                entry["status_rgb"] = check_system_bars(out / (key + ".png"))
            except RuntimeError as error:
                entry["status"] = "FAIL"
                entry["reason"] = str(error)
            if key in REVIEW_HEIGHT and entry["status"] == "PASS":
                entry["geometry"] = geometry(phone.nodes(), key, key == "lan-approval-waiting")
                if key in ("lan-approval-new", "lan-approval-trusted"):
                    entry["waiting"] = verify_vote(phone, key, entry["geometry"], args.record_approvals, scene["seed"])
                    entry["cancelled"] = True
                    if args.record_approvals:
                        entry["recording_sha256"] = digest(out / (key + ".mp4"))
            if key == "pairing-approval" and entry["status"] == "PASS":
                phone.tap("完整指纹")
                phone.element("peer-fingerprint")
                phone.screenshot("pairing-full")
                check_system_bars(out / "pairing-full.png")
                phone.tap("dismiss")
                phone.tap("tab-1")
                phone.element("review-peer")
                receipt["deferred_review"] = True
                phone.tap("review-peer")
                phone.element("approve")
                entry["waiting"] = verify_vote(phone, key, entry["geometry"], args.record_approvals, scene["seed"])
                if args.record_approvals:
                    entry["recording_sha256"] = digest(out / (key + ".mp4"))
            if entry["status"] == "PASS" and key == "home":
                verify_history(phone)
                entry["swipe_back_pagination_and_tab"] = True
            if entry["status"] == "PASS" and key == "onboarding":
                phone.shell("uitest uiInput swipe 910 1150 166 1150 960")
                phone.element("连接你的设备")
                phone.shell("uitest uiInput keyEvent Back")
                phone.element("欢迎使用 Unic")
                entry["intro_swipe_back"] = True
            if entry["status"] == "PASS" and key == "settings-permissions":
                assert not any(n.get("text") == "粘贴" for n in phone.nodes())
                phone.tap("前往剪贴板")
                phone.element("draft")
                entry["clipboard_entry"] = True
            if entry["status"] == "PASS" and key == "send-sheet":
                verify_send_scope(phone)
                entry["explicit_scope"] = True
            if entry["status"] == "PASS" and key == "settings":
                verify_paused_sync(phone)
                entry["paused_sync"] = True
            entry["sha256"] = digest(out / (key + ".png"))
            entry["elapsed_s"] = round(time.monotonic() - start, 2)
            receipt["cases"][key] = entry
            print(key, entry["status"], flush=True)
        if not all(v["status"] == "PASS" for v in receipt["cases"].values()):
            raise RuntimeError("at least one scene lacked its required observations")
        assert receipt["source"] == source_digest() and receipt["demo_hap"] == digest(DEMO)
        assert receipt["native_hap"] == digest(APP)
        receipt["verdict"] = "PASS"
    finally:
        try:
            phone.shell("aa force-stop", BUNDLE)
            receipt["removed"] = "uninstall bundle successfully" in phone.hdc("uninstall", BUNDLE)
            if not receipt["removed"]:
                raise RuntimeError("failed to remove demo")
        finally:
            if not receipt.get("removed"):
                receipt["verdict"] = "FAIL"
            (out / "result.json").write_text(json.dumps(receipt, indent=2) + "\n")


if __name__ == "__main__":
    main()
