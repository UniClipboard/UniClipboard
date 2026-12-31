"""Capture the complete Expo scene inventory on a disposable HarmonyOS emulator."""
import argparse
from contextlib import nullcontext
import json
from pathlib import Path
import re
import time
import traceback
import zipfile

from PIL import Image

from harmony import APP, PROJECT, Phone, ROOT, digest, nearby_methods, source_digest, wait

BUNDLE = 'app.uniclipboard.harmony.demo.dev'
DEMO = PROJECT / "build/demo/entry/build/default/outputs/default/entry-default-emulator.hap"
SCENES = ROOT / "app/expo/src/engine/demoScenes.json"
# Independent UI observations, not another set of fixture data.
EXPECTED = {
    "lan-approval-new": ("核对配对指纹", "像素猫", "自动同步", "approve"),
    "lan-approval-trusted": ("已信任设备", "允许局域网直连"),
    "lan-approval-waiting": ("等待对方确认", "取消", "review-waiting", "完整指纹"),
    "pairing-approval": ("核对配对指纹", "Studio Mac Mini", "完整指纹"),
    "home": ("history-grid-0", "transfer-progress", "history-image-2"),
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
REVIEW_HEIGHT = {"nearby": 560, "lan-approval-new": 560, "pairing-approval": 560,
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
    closing = waiting and key in ("pairing-approval", "nearby")
    anchored["remove-peer"] = bounds("close-review" if closing else "remove-peer")
    if REVIEW_HEIGHT[key] == 560:
        anchored["identity"] = bounds("review-identity")
    if key in ("lan-approval-new", "pairing-approval", "nearby"):
        assert unique(nodes, "review-scope-label")["text"] == "自动同步"
    if key in ("lan-approval-new", "nearby"):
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


def open_search_suggestions(phone, keys):
    # During keyboard entrance a tap at the initial tile coordinates can
    # hit the input instead. Keep the original nodes for uniqueness checks.
    phone.tap("tool-搜索")
    previous = None

    def settled():
        nonlocal previous
        nodes = phone.nodes()
        by_id = {n["id"]: n for n in nodes if n.get("id")}
        dock = by_id.get("history-search-dock")
        tiles = [by_id.get("shortcut-" + key) for key in keys]
        if (not dock or not all(tiles) or "search-suggestions" not in by_id
                or by_id.get("history-search-input", {}).get("focused") != "true"):
            previous = None
            return None
        top = int(re.findall(r"\d+", dock["bounds"])[1])
        if top >= 1800 or any(int(re.findall(r"\d+", tile["bounds"])[3]) > top for tile in tiles):
            previous = None
            return None
        bounds = [dock["bounds"], *(tile["bounds"] for tile in tiles)]
        stable = previous == bounds
        previous = bounds
        return nodes if stable else None

    return wait(settled, "stable search shortcuts above the software keyboard")


def open_search_shortcut(phone, key):
    phone.click(unique(open_search_suggestions(phone, [key]), "shortcut-" + key))


def verify_search(phone):
    """Use the shared home seed, including two links and the work-tagged notes."""
    def results(count):
        def ready():
            nodes = phone.nodes()
            if not any(n.get("id") == "result-count" and n["text"] == f"{count} 项结果" for n in nodes):
                return None
            return nodes
        return wait(ready, "settled filtered result count", 8)

    def picker(field, option):
        phone.tap("filter-" + field)
        phone.tap("option-" + field + "-" + option)

    keys = ("text", "url", "image", "file", "group", "today", "yesterday", "week", "local", "remote")
    nodes = open_search_suggestions(phone, keys)
    dock = unique(nodes, "history-search-dock")
    top = int(re.findall(r"\d+", dock["bounds"])[1])
    assert top < 1800, "expected a visible software keyboard"
    for key in keys:
        tile = unique(nodes, "shortcut-" + key)
        assert int(re.findall(r"\d+", tile["bounds"])[3]) <= top
    assert not any(n.get("id") in ("add", "transfer-progress", "navigation-capsule", "filter-kind") for n in nodes)
    phone.screenshot("search-suggestions")

    phone.click(unique(nodes, "shortcut-url"))
    nodes = results(2)
    assert "uniclipboard.app" in unique(nodes, "result-row-0")["text"]
    assert "github.com" in unique(nodes, "result-row-1")["text"]
    phone.screenshot("search-links")
    phone.tap("filter-date")
    phone.element("option-date-week")
    phone.screenshot("search-date")
    phone.tap("option-date-week")
    picker("source", "local")
    phone.element("search-empty")
    assert not any(n.get("id") == "result-row-0" for n in results(0))
    phone.tap("empty-clear")
    phone.tap("history-search-input")
    phone.search_text("Review Meeting")
    nodes = results(1)
    assert "Meeting notes" in unique(nodes, "result-row-0")["text"]
    phone.screenshot("search-keyword")
    picker("kind", "text")
    picker("date", "week")
    picker("source", "local")
    phone.tap("filter-tag")
    option = next(n for n in phone.nodes() if n.get("id", "").startswith("option-tag-") and n["text"] == "work")
    phone.click(option)
    nodes = results(1)
    fields = ("kind", "date", "source", "tag")
    assert all(unique(nodes, "filter-" + key)["selected"] == "true" for key in fields)
    phone.screenshot("search-combined")
    phone.tap("result-row-0")
    assert "Meeting notes" in phone.element("record-text")["text"]
    phone.tap("detail-back")
    nodes = results(1)
    assert unique(nodes, "history-search-input")["text"] == "Review Meeting"
    assert all(unique(nodes, "filter-" + key)["selected"] == "true" for key in fields)
    phone.tap("history-search-clear")
    nodes = results(1)
    assert not unique(nodes, "history-search-input")["text"]
    assert all(unique(nodes, "filter-" + key)["selected"] == "true" for key in fields)
    phone.tap("history-search-input")
    phone.search_text("github")
    phone.element("empty-clear")
    assert not any(n.get("id") == "result-row-0" for n in results(0))
    phone.screenshot("search-no-match")
    phone.tap("empty-clear")
    nodes = results(1)
    assert all(unique(nodes, "filter-" + key)["selected"] == "false" for key in fields)
    assert "github.com" in unique(nodes, "result-row-0")["text"]
    phone.screenshot("search-retained")
    phone.shell("uitest uiInput swipe 540 538 540 610 310")
    results(1)
    phone.shell("uitest uiInput swipe 540 470 540 1250 1200")
    phone.element("add")
    phone.element("history-grid-0")
    open_search_shortcut(phone, "group")
    nodes = results(2)
    groups = [unique(nodes, f"result-row-{i}")["text"] for i in range(2)]
    assert "Project assets" in groups[0] and "CHANGELOG" in groups[1]
    assert all("Design notes" not in row for row in groups)
    picker("kind", "file")
    # The card splits the extension into a badge. Detail retains the full filename.
    file_row = unique(results(1), "result-row-0")
    assert "PDF" in file_row["text"] and "Design notes" in file_row["text"]
    phone.click(file_row)
    assert phone.element("record-filename")["text"] == "Design notes.pdf"
    phone.tap("detail-back")
    phone.tap("history-search-close")
    phone.element("add")


def verify_home_controls(phone, record):
    from harmony_record import record_interaction

    def bounds(nodes, name):
        return list(map(int, re.findall(r"\d+", unique(nodes, name)["bounds"])))

    def capture_home(name):
        phone.screenshot(name)
        check_system_bars(phone.output / (name + ".png"))

    def menu(layout):
        phone.tap("tool-更多")
        nodes = phone.nodes()
        for candidate in ("grid", "list", "compact"):
            assert (unique(nodes, "layout-" + candidate)["selected"] == "true") == (candidate == layout)
        unique(nodes, "history-transfers")
        return nodes

    nodes = phone.nodes()
    first = bounds(nodes, "history-grid-0")
    second = bounds(nodes, "history-grid-1")
    assert first[1] == second[1] and first[2] < second[0]
    assert first[2] - first[0] == first[3] - first[1]
    assert first[0] == 48 and second[0] - first[2] == 36
    with record_interaction(phone, "history-layouts") if record else nullcontext():
        nodes = menu("grid")
        phone.screenshot("history-menu")
        phone.click(unique(nodes, "layout-list"))
        regular = bounds(phone.nodes(), "history-list-0")
        capture_home("history-list")
        phone.click(unique(menu("list"), "layout-compact"))
        compact = bounds(phone.nodes(), "history-compact-0")
        assert regular[0::2] == compact[0::2]
        assert regular[3] - regular[1] > compact[3] - compact[1] >= 46 * 3
        capture_home("history-compact")
        phone.click(unique(menu("compact"), "layout-grid"))
        assert bounds(phone.nodes(), "history-grid-0") == first

    with record_interaction(phone, "history-navigation") if record else nullcontext():
        phone.shell("uitest uiInput swipe 486 1550 486 714 1550")
        minimized = phone.element("expand-tabs")
        phone.screenshot("history-minimized")
        phone.click(minimized)
        phone.element("tab-1")
        phone.shell("uitest uiInput swipe 193 2139 437 2139 525")
        phone.element("添加设备", 5)
        phone.tap("tab-0")
        phone.element("history-collection")
        phone.shell("uitest uiInput swipe 480 660 480 1770 2200")
        phone.element("history-grid-0")
        phone.tap("add")
        nodes = phone.nodes()
        for key in ("sync", "camera", "photo", "file", "clipboard"):
            unique(nodes, "quick-" + key)
        assert not any(n.get("id") in ("transfer-progress", "sheet-surface") for n in nodes)
        phone.screenshot("history-add")
        phone.shell("uitest uiInput keyEvent Back")
        phone.element("transfer-progress")

    phone.click(unique(menu("grid"), "history-select"))
    phone.tap("history-row-1")
    phone.tap("history-row-0")
    nodes = phone.nodes()
    assert unique(nodes, "history-count")["text"] == "已选择 2 项"
    assert unique(nodes, "selected-发送到")["enabled"] == "false"
    assert unique(nodes, "selected-复制")["enabled"] == "false"
    assert unique(nodes, "selected-分享")["enabled"] == "true"
    assert not any(n.get("id") in ("add", "tab-0", "sheet-surface") for n in nodes)
    phone.screenshot("history-selection")
    phone.tap("history-done")
    phone.click(unique(menu("grid"), "layout-list"))
    phone.element("history-list-0")
    phone.shell("aa force-stop", BUNDLE)
    wait(lambda: not phone.shell("pidof", BUNDLE).strip(), "layout persistence restart")
    phone.shell("aa start -a EntryAbility -b", BUNDLE, "--ps UNIC_DEMO_SCENE home")
    phone.element("history-list-0")
    return {"grid": first, "second": second, "list": regular, "compact": compact,
            "selection_scope": True, "persistent_layout": True, "navigation_drag": True}


def verify_record_surfaces(phone):
    def hold(index):
        item = phone.element("history-row-" + str(index))
        x, y, right, bottom = map(int, re.findall(r"\d+", item["bounds"]))
        phone.shell("uitest uiInput longClick", (x + right) // 2, (y + bottom) // 2)
        phone.element("record-preview")
        assert not any(n.get("id") in ("sheet-surface", "record-page", "add") for n in phone.nodes())

    def returned():
        def home_visible():
            nodes = phone.nodes()
            return (any(n.get("id") == "add" for n in nodes)
                    and not any(n.get("id") in ("record-preview", "record-page", "sheet-surface") for n in nodes))
        wait(home_visible, "unobstructed history after dismissal")

    def detail(kind):
        nodes = phone.nodes()
        assert unique(nodes, "detail-title")["text"] == kind
        assert not any(n.get("id") in ("record-preview", "sheet-surface", "add") for n in nodes)
        return nodes

    for i, (kind, marker, name) in enumerate((
        ("文本", "record-text", "text"), ("链接", "record-url", "link"), ("图片", "record-image", "image"),
        ("文件", "record-filename", "file"), ("归档", "record-directory", "folder"),
    )):
        phone.tap("history-row-" + str(i))
        phone.element(marker)
        nodes = detail(kind)
        if i == 2:
            assert any(n.get("text") == "预览尺寸" for n in nodes)
        if i == 4:
            assert not any(n.get("id") in ("detail-copy", "detail-share") for n in nodes)
            assert any(n.get("text") == "icons/app-icon.png" for n in nodes)
        phone.screenshot("detail-" + name)
        if i == 0:
            assert unique(nodes, "detail-star")["selected"] == "true"
            phone.tap("detail-star")
            assert unique(detail(kind), "detail-star")["selected"] == "false"
            phone.tap("detail-star")
            assert unique(detail(kind), "detail-star")["selected"] == "true"
            phone.screenshot("detail-starred")
            phone.tap("detail-more")
            phone.element("menu-tags")
            phone.screenshot("detail-menu")
            phone.tap("menu-tags")
            phone.element("tag-input")
            phone.screenshot("detail-tags")
            phone.tap("editor-done")
            phone.shell("uitest uiInput swipe 74 975 320 975 370")
            detail(kind)
            phone.shell("uitest uiInput swipe 72 972 835 972 1010")
        else:
            phone.tap("detail-back")
        returned()
        hold(i)
        phone.screenshot("preview-" + name)
        if i == 0:
            phone.tap("preview-pin")
            assert unique(phone.nodes(), "preview-pin")["selected"] == "false"
            phone.tap("preview-pin")
            assert unique(phone.nodes(), "preview-pin")["selected"] == "true"
            handle = unique(phone.nodes(), "preview-handle")
            x, y, right, bottom = map(int, re.findall(r"\d+", handle["bounds"]))
            mid, top = (x + right) // 2, (y + bottom) // 2
            phone.shell("uitest uiInput swipe", mid, top, mid, top + 122, 315)
            phone.element("preview-detail")
            phone.shell("uitest uiInput swipe", mid, top, mid, top + 505, 868)
        elif i == 2:
            phone.tap("preview-expand")
            phone.element("preview-expanded")
            phone.screenshot("preview-all")
            phone.tap("preview-delete")
            phone.element("delete-confirm")
            phone.screenshot("preview-confirm")
            phone.element("preview-delete", 7)
            unique(phone.nodes(), "record-image")
            phone.tap("preview-detail")
            phone.element("detail-back")
            detail(kind)
            phone.tap("detail-back")
        else:
            phone.tap("preview-close")
        returned()
    phone.tap("history-row-0")
    assert unique(detail("文本"), "detail-star")["selected"] == "true"
    phone.tap("detail-star")
    phone.tap("detail-back")
    returned()


def verify_history(phone):
    x, y, right, bottom = map(int, re.findall(r"\d+", phone.element("history-row-0")["bounds"]))
    mid = (y + bottom) // 2
    phone.shell("uitest uiInput swipe", right - 100, mid, x + 100, mid, 1300)
    phone.element("删除")
    assert not any(n.get("id") in ("record-page", "record-preview", "sheet-surface") for n in phone.nodes())
    phone.tap("row-more")
    phone.element("preview-detail")
    phone.tap("preview-close")
    phone.element("add")
    phone.shell("uitest uiInput swipe", right - 100, mid, x + 100, mid, 1300)
    phone.element("row-more")
    phone.shell("uitest uiInput swipe", x + 160, mid, right - 390, mid, 1200)
    phone.tap("history-row-0")
    phone.element("record-page")
    phone.tap("detail-send")
    phone.element("一键群发")
    phone.shell("uitest uiInput keyEvent Back")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "send dismissal")
    phone.element("detail-back")
    phone.shell("uitest uiInput keyEvent Back")
    wait(lambda: not any(n.get("id") in ("record-page", "sheet-surface") for n in phone.nodes()), "detail dismissal")
    # The shared home fixture fills one page. Add one synthetic record to cross that boundary.
    phone.tap("add")
    phone.tap("quick-clipboard")
    phone.tap("paste-local")
    phone.tap("save")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "save dismissal")
    for _ in range(7):
        if any(n.get("id") == "history-row-20" for n in phone.nodes()):
            break
        phone.shell("uitest uiInput swipe 540 1620 540 410 2300")
    phone.element("history-row-20")
    phone.element("still.bmp")
    phone.screenshot("appended")
    before = phone.element("history-row-20")["bounds"]
    open_search_shortcut(phone, "url")
    phone.element("result-list-0")
    phone.tap("history-search-close")
    phone.element("tool-搜索")
    assert phone.element("history-row-20")["bounds"] == before
    if any(n.get("id") == "expand-tabs" for n in phone.nodes()):
        phone.tap("expand-tabs")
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


def verify_picker(phone, record):
    from harmony_record import record_interaction

    phone.tap("history-row-0")
    original = phone.element("record-text")["text"]
    with record_interaction(phone, "word-selection") if record else nullcontext():
        phone.tap("detail-words")
        first = phone.element("word-0")
        assert first["text"] == "欢迎"
        assert phone.element("picker-copy")["enabled"] == "false"
        x, y, right, bottom = map(int, re.findall(r"\d+", first["bounds"]))
        end = list(map(int, re.findall(r"\d+", phone.element("word-3")["bounds"])))
        phone.shell("uitest uiInput swipe", (x+right)//2, (y+bottom)//2, (end[0]+end[2])//2, (y+bottom)//2, 510)
        assert phone.element("picker-output")["text"] == "欢迎使用 Unic。"
        phone.screenshot("words-range")
        phone.tap("picker-characters")
        assert phone.element("word-0")["text"] == "欢"
        phone.screenshot("words-characters")
        phone.tap("picker-words")
        phone.tap("word-11")
        phone.tap("picker-expand")
        phone.tap("join-newline")
        assert phone.element("picker-editor")["text"] == "欢迎使用 Unic。\nDemo"
        phone.screenshot("words-join")

    with record_interaction(phone, "edit-selection") if record else nullcontext():
        phone.tap("picker-editor")
        phone.shell("uitest uiInput text Studio")
        edited = phone.element("picker-editor")["text"]
        assert "Studio" in edited
        phone.screenshot("words-keyboard")
        phone.shell("uitest uiInput keyEvent Back")
        phone.element("picker-tokens")
        phone.screenshot("words-edited")
        phone.tap("picker-send")
        phone.element("send-target")
        phone.screenshot("words-send")
        phone.tap("dismiss")
        wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "picker send cancelled")
        assert phone.element("picker-editor")["text"] == edited
        phone.tap("picker-reset")
        assert phone.element("picker-editor")["text"] == "欢迎使用 Unic。\nDemo"
        phone.tap("picker-clear")
        assert phone.element("picker-share")["enabled"] == "false"
    phone.tap("picker-all")
    phone.element("取消全选")
    phone.tap("picker-back")
    assert phone.element("record-text")["text"] == original
    phone.tap("detail-back")
    phone.element("add")


def verify_shortcuts(phone, record):
    from harmony_record import record_interaction

    def scroll_to_actions_end():
        for _ in range(4):
            if any(n.get("id") == "actions-reset" for n in phone.nodes()):
                return
            phone.shell("uitest uiInput swipe 540 1890 540 560 1750")

    phone.tap("tab-2")
    with record_interaction(phone, "quick-actions") if record else nullcontext():
        phone.tap("settings-actions")
        phone.element("visible-add-sync")
        phone.screenshot("actions-default")
        phone.tap("down-add-sync")
        phone.tap("visible-add-photo")
        phone.tap("visible-preview-words")
        assert phone.element("visible-add-photo")["checked"] == "false"
        phone.screenshot("actions-edited")
        phone.tap("tool-返回")
        phone.tap("tab-0")
        phone.tap("add")
        phone.element("quick-camera")
        phone.screenshot("actions-applied")

    def check_menu():
        nodes = phone.nodes()
        assert not any(n.get("id") == "quick-photo" for n in nodes)

        def y(key):
            return int(re.findall(r"\d+", unique(nodes, "quick-" + key)["bounds"])[1])

        assert y("camera") < y("sync") < y("file") < y("clipboard")
        phone.shell("uitest uiInput keyEvent Back")

    check_menu()
    phone.shell("aa force-stop", BUNDLE)
    wait(lambda: not phone.shell("pidof", BUNDLE).strip(), "shortcut restart")
    phone.shell("aa start -a EntryAbility -b", BUNDLE, "--ps UNIC_DEMO_SCENE home")
    phone.tap("add")
    phone.element("quick-sync")
    check_menu()
    card = phone.element("history-grid-0")
    left_edge, top, right, bottom = map(int, re.findall(r"\d+", card["bounds"]))
    phone.shell("uitest uiInput longClick", (left_edge+right)//2, (top+bottom)//2)
    phone.element("record-preview")
    assert not any(n.get("id") == "preview-action-words" for n in phone.nodes())
    phone.tap("preview-expand")
    phone.tap("preview-action-words")
    phone.element("picker-tokens")
    phone.tap("picker-back")
    phone.tap("detail-back")
    phone.tap("tab-2")
    phone.tap("settings-actions")
    scroll_to_actions_end()
    phone.element("actions-reset")
    phone.screenshot("actions-picker")
    phone.tap("visible-picker-search")
    phone.tap("up-picker-copy")
    phone.tap("visible-detail-share")
    phone.tap("tool-返回")
    phone.tap("tab-0")
    phone.tap("history-row-0")
    phone.element("detail-words")
    assert not any(n.get("id") == "detail-share" for n in phone.nodes())
    phone.tap("detail-more")
    phone.element("menu-share")
    phone.shell("uitest uiInput keyEvent Back")
    phone.tap("detail-words")
    phone.element("word-0")
    nodes = phone.nodes()
    assert not any(n.get("id") == "picker-search" for n in nodes)

    def left(key):
        return int(re.findall(r"\d+", unique(nodes, key)["bounds"])[0])

    assert left("picker-share") < left("picker-copy") < left("picker-send")
    phone.screenshot("actions-result")
    phone.tap("picker-back")
    phone.tap("detail-back")
    phone.tap("tab-2")
    phone.tap("settings-actions")
    scroll_to_actions_end()
    phone.tap("actions-reset")
    phone.tap("tool-返回")
    phone.tap("tab-0")
    phone.tap("add")
    phone.element("quick-photo")
    phone.shell("uitest uiInput keyEvent Back")
    phone.element("history-grid-0")


def verify_file_draft(phone):
    """The only single file in the seed must disappear and return exactly once."""
    phone.tap("add")
    phone.tap("quick-file")
    phone.element("移除")
    phone.tap("dismiss")
    phone.tap("history-row-3")
    assert phone.element("record-filename")["text"] == "Design notes.pdf"
    phone.tap("detail-more")
    phone.tap("menu-delete")
    phone.element("add")
    open_search_shortcut(phone, "file")
    phone.element("search-empty")
    assert phone.element("result-count")["text"] == "0 项结果"
    assert not any(n.get("id") == "result-row-0" for n in phone.nodes())
    phone.tap("history-search-close")
    phone.tap("add")
    phone.tap("quick-clipboard")
    phone.element("移除")
    phone.tap("save")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "file saved")
    open_search_shortcut(phone, "file")
    phone.element("result-row-0")
    assert phone.element("result-count")["text"] == "1 项结果"
    phone.tap("result-row-0")
    assert phone.element("record-filename")["text"] == "Design notes.pdf"


def verify_nearby_devices(phone, record):
    from harmony_record import record_interaction

    phone.tap("添加设备")
    phone.element("nearby-connect-1")
    before = phone.nodes()
    sheet = unique(before, "sheet-surface")["bounds"]
    assert {"4821", "7352", "9263"} <= {n["text"] for n in before}
    phone.screenshot("nearby-ready")
    with record_interaction(phone, "nearby-review") if record else nullcontext():
        phone.tap("nearby-connect-0")
        phone.element("approve")
        nodes = phone.nodes()
        assert unique(nodes, "sheet-title")["text"] == "核对配对指纹"
        assert unique(nodes, "review-name")["text"] == "Mark 的 MacBook Pro"
        positions = geometry(nodes, "nearby", False)
        assert unique(nodes, "sheet-surface")["bounds"] == sheet
        phone.screenshot("nearby-confirm")
        phone.tap("完整指纹")
        identity = phone.element("peer-fingerprint")["text"]
        assert identity
        phone.tap("approve")
        waiting = phone.wait_for_vote()
        assert unique(waiting, "peer-fingerprint")["text"] == identity
        assert geometry(waiting, "nearby", True) == positions
        phone.screenshot("nearby-waiting")
    phone.tap("dismiss")
    wait(lambda: not any(n.get("id") in ("review-peer", "peer-card", "sheet-surface") for n in phone.nodes()),
         "nearby dismissal without stale approval")
    phone.element("已配对设备 · 5")
    phone.tap("添加设备")
    phone.tap("nearby-connect-1")
    assert phone.element("review-name")["text"] == "Mark 的 iPad"
    phone.tap("remove-peer")
    wait(lambda: not any(n.get("id") == "sheet-surface" for n in phone.nodes()), "one-tap rejection")
    phone.element("已配对设备 · 5")
    assert not any(n.get("id") in ("review-peer", "peer-card", "approve") for n in phone.nodes())


def verify_devices(phone, record):
    from harmony_record import record_interaction

    with record_interaction(phone, "device-management") if record else nullcontext():
        phone.tap("paired-0")
        assert phone.element("peer-title")["text"] == "MacBook Pro"
        phone.screenshot("device-detail")
        phone.tap("peer-show-fingerprint")
        assert phone.element("device-fingerprint")["text"]
        phone.screenshot("device-identity")
        phone.tap("peer-show-fingerprint")
        before = phone.element("peer-sync-0")["checked"]
        phone.tap("peer-sync-0")
        wait(lambda: phone.element("peer-sync-0")["checked"] != before, "pause one binding")
        phone.tap("peer-sync-0")
        wait(lambda: phone.element("peer-sync-0")["checked"] == before, "restore one binding")
        phone.tap("peer-name-input")
        phone.shell("uitest uiInput text Studio")
        phone.shell("uitest uiInput keyEvent Back")
        name = phone.element("peer-name-input")["text"]
        assert "Studio" in name
        phone.tap("peer-rename")
        wait(lambda: phone.element("peer-title")["text"] == name, "updated device header")
        phone.tap("dismiss")
        phone.element(name)
    phone.tap("paired-0")
    assert phone.element("peer-title")["text"] == name
    phone.tap("dismiss")


def verify_preferences(phone, record):
    from harmony_record import record_interaction

    def visit(key):
        phone.tap("settings-" + key)
        phone.element("preferences-" + key)
        phone.screenshot("preferences-" + key)
        phone.tap("tool-返回")

    with record_interaction(phone, "settings-navigation") if record else nullcontext():
        visit("sync")
        phone.tap("settings-history")
        phone.element("history-cleanup")
        assert phone.element("exclude-favorite")["checked"] == "true"
        phone.screenshot("preferences-history")
        phone.tap("retention-days")
        phone.element("retention-days-90")
        phone.screenshot("preferences-days")
        phone.tap("retention-days-90")
        wait(lambda: "90 天" in phone.element("retention-days")["text"], "updated history policy")
        phone.shell("uitest uiInput swipe 48 940 819 940 1250")
        phone.element("settings-actions")
        phone.shell("uitest uiInput swipe 540 1740 540 400 2400")
        phone.element("expand-tabs")
        # Reach the last row before tapping it. A partially visible accessibility
        # node can still be behind the floating controls.
        last = phone.element("settings-about")
        if int(re.findall(r"\d+", last["bounds"])[3]) > 2020:
            phone.shell("uitest uiInput swipe 540 1450 540 940 1020")
        assert int(re.findall(r"\d+", phone.element("settings-about")["bounds"])[3]) <= 2020
        phone.screenshot("preferences-lower")

    for key in ("network", "share", "diagnostics", "desktop", "privacy", "about"):
        visit(key)
        phone.element("expand-tabs")
    phone.tap("settings-storage")
    phone.tap("保留策略")
    assert "90 天" in phone.element("retention-days")["text"]
    phone.shell("uitest uiInput keyEvent Back")
    phone.element("保留策略")
    phone.tap("tool-返回")
    phone.shell("uitest uiInput swipe 540 550 540 1820 2100")
    phone.element("sync-switch")


def verify_paused_sync(phone):
    phone.tap("sync-switch")
    phone.element("同步已暂停")
    phone.tap("tab-0")
    phone.tap("history-row-0")
    phone.tap("detail-send")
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
    parser.add_argument("--record-history", action="store_true", help="record history layouts and navigation")
    parser.add_argument("--record-management", action="store_true", help="record word selection, actions, devices and settings")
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
               "registry": digest(SCENES), "cases": {}, "verdict": "NOT_RUN"}
    installed = False
    try:
        phone.install(BUNDLE, DEMO)
        installed = True
        receipt["verdict"] = "FAIL"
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
            start = time.monotonic()
            entry = {"status": "FAIL"}
            receipt["cases"][key] = entry
            try:
                phone.shell("aa force-stop", BUNDLE)
                # Process exit alone can precede removal of the previous UI mission.
                wait(lambda: not phone.shell("pidof", BUNDLE).strip() and BUNDLE not in phone.shell("aa dump -a"),
                     "previous demo mission exit")
                cmd = phone.shell("aa start -a EntryAbility -b", BUNDLE, "--ps UNIC_DEMO_SCENE", key)
                if "start ability successfully" not in cmd:
                    raise RuntimeError("could not launch " + key)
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
                    verify_picker(phone, args.record_management)
                    entry["selection_edit"] = True
                    verify_shortcuts(phone, args.record_management)
                    entry["action_preferences"] = True
                    verify_search(phone)
                    entry["history_search"] = True
                    verify_record_surfaces(phone)
                    entry["record_surfaces"] = True
                    entry["history"] = verify_home_controls(phone, args.record_history)
                    if args.record_history:
                        entry["recordings"] = {name: digest(out / (name + ".mp4"))
                                               for name in ("history-navigation", "history-layouts")}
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
                if entry["status"] == "PASS" and key == "devices-empty":
                    nearby_methods(phone, capture=True)
                    entry["nearby_methods"] = True
                    # This scene has no paired devices but retains the home records.
                    phone.tap("tab-0")
                    open_search_shortcut(phone, "remote")
                    phone.element("18 项结果")
                    assert "uniclipboard.app" in phone.element("result-row-0")["text"]
                    phone.screenshot("retained-remote")
                    entry["retained_remote"] = True
                    phone.tap("history-search-close")
                    verify_file_draft(phone)
                    entry["draft_survives_delete"] = True
                if entry["status"] == "PASS" and key == "devices":
                    verify_nearby_devices(phone, args.record_approvals)
                    entry["nearby_review"] = True
                    if args.record_approvals:
                        entry["recording_sha256"] = digest(out / "nearby-review.mp4")
                    verify_devices(phone, args.record_management)
                    entry["device_management"] = True
                if entry["status"] == "PASS" and key == "settings":
                    verify_preferences(phone, args.record_management)
                    entry["preferences"] = True
                    verify_paused_sync(phone)
                    entry["paused_sync"] = True
                entry["sha256"] = digest(out / (key + ".png"))
                print(key, entry["status"], flush=True)
            except Exception as error:
                entry["status"] = "FAIL"
                # Avoid selector values, exception messages and local paths.
                frame = traceback.extract_tb(error.__traceback__)[-1]
                entry["failure"] = {"type": type(error).__name__, "function": frame.name, "line": frame.lineno}
                raise
            finally:
                entry["elapsed_s"] = round(time.monotonic() - start, 2)
        if not all(v["status"] == "PASS" for v in receipt["cases"].values()):
            raise RuntimeError("at least one scene lacked its required observations")
        assert receipt["source"] == source_digest() and receipt["demo_hap"] == digest(DEMO)
        assert receipt["native_hap"] == digest(APP)
        if args.record_management:
            receipt["management_recordings"] = {name: digest(out / (name + ".mp4")) for name in
                ("word-selection", "edit-selection", "quick-actions", "device-management", "settings-navigation")}
        receipt["verdict"] = "PASS"
    finally:
        try:
            if installed:
                phone.remove_bundle(BUNDLE, receipt)
        finally:
            if installed and not (receipt.get("stopped") and receipt.get("removed")):
                receipt["verdict"] = "FAIL"
            (out / "result.json").write_text(json.dumps(receipt, indent=2) + "\n")


if __name__ == "__main__":
    main()
