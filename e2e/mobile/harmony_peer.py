"""Isolated host peer for the HarmonyOS mobile suite. Never uses the Mac clipboard."""

from concurrent.futures import ThreadPoolExecutor
import ctypes
import json
import os
import select
from pathlib import Path
import subprocess
import tempfile
import uuid

ROOT = Path(__file__).resolve().parents[2]


def build(directory):
    path = directory / "libunic-host.dylib"
    subprocess.run(["go", "build", "-mod=readonly", "-buildmode=c-shared", "-o", path, "./harmony"],
                   cwd=ROOT / "bindings", check=True, timeout=360)
    return path


class Peer:
    def __init__(self, library, directory):
        self.directory = directory
        self.library = ctypes.CDLL(str(library))
        self.request = self.library.UnicRequest
        self.request.argtypes = [ctypes.c_char_p, ctypes.c_char_p]
        self.request.restype = ctypes.c_void_p
        self.free = ctypes.CDLL(None).free
        self.free.argtypes = [ctypes.c_void_p]
        self.free.restype = None

    def __enter__(self):
        self.call("open", dict(data_dir=str(self.directory), cache_dir=str(self.directory / "cache"),
                               device_name="Unic Lab",
                               device_info=dict(kind="computer", os="macos"),
                               host_capabilities=dict(observe="unavailable", apply="available",
                                                      read_formats=["text/plain"], write_formats=["text/plain", "image/png"])))
        return self

    def __exit__(self, *_):
        self.call("close")

    def call(self, method, payload=""):
        body = payload if isinstance(payload, str) else json.dumps(payload)
        result = self.request(method.encode(), body.encode())
        try:
            reply = json.loads(ctypes.string_at(result))
        finally:
            self.free(result)
        if "error" in reply:
            raise ValueError(method + "/" + reply["error"])
        return reply["value"]

    def devices(self):
        return self.call("state").get("devices") or []

    def items(self):
        return self.call("history", {"limit": 32}).get("items") or []

    def commit(self, *, target=None, text="", file=None, image=False):
        request = dict(request_id=str(uuid.uuid4()), local_only=not target, device_ids=[target] if target else [])
        if file is None:
            return self.call("commit", dict(request, text=text))
        with file.open("rb") as src:
            return self.call("commit", dict(request, fd=src.fileno(), name=file.name,
                                           mime="image/png" if image else "application/octet-stream",
                                           image=image, size=file.stat().st_size))

    def export(self, item, target, image=False):
        part = "" if image else self.call("files", item)[0]["id"]
        with target.open("r+b" if target.exists() else "wb") as dst:
            self.call("saveFile", dict(id=item, fd=dst.fileno(), part=part))


def search_flow(peer):
    # A match beyond both the ordinary preview and the first history page.
    item_id = peer.commit(text="prefix " * 130 + "needle in the haystack")["history_id"]
    first = peer.items()[0]
    assert first["id"] == item_id
    peer.call("tags", dict(id=item_id, expected_revision=first["revision"], tags=["favorite", "proof"]))
    catalogue = peer.call("historyTags")
    assert "proof" in catalogue and "favorite" not in catalogue
    for i in range(51):
        peer.commit(text=f"needle filler {i}")
    timestamp = first["created_at_ms"]
    query = dict(text_terms=["HAYSTACK", "needle"], types=["text", "richtext"], tags=["proof"],
                 sources=[dict(kind="local")], created_from_ms=timestamp, created_before_ms=timestamp + 1)
    hits = peer.call("search", dict(query=query, limit=50))["hits"]
    assert len(hits) == 1 and hits[0]["item"]["id"] == item_id
    assert "needle" in hits[0]["preview"]["text"]
    assert "needle" not in peer.call("preview", item_id)["text"]
    for excluded in (dict(types=["image"]), dict(sources=[dict(kind="external")]),
                     dict(tags=["absent"]), dict(created_from_ms=timestamp - 1, created_before_ms=timestamp)):
        assert not peer.call("search", dict(query=dict(query, **excluded)))["hits"]
    broad = dict(text_terms=["needle"])
    head = peer.call("search", dict(query=broad, limit=50))
    tail = peer.call("search", dict(query=broad, limit=50, cursor=head["next_cursor"]))
    assert len(head["hits"]) == 50 and not tail.get("next_cursor")
    combined = head["hits"] + tail["hits"]
    assert len(combined) == len({hit["item"]["id"] for hit in combined}) == 52
    assert any(hit["item"]["id"] == item_id for hit in tail["hits"])


def stalled_destination(peer, item):
    """Keep a real export blocked on a full pipe while the host leaves the foreground."""
    part = peer.call("files", item)[0]["id"]
    reader, writer = os.pipe()
    with ThreadPoolExecutor(max_workers=2) as pool:
        try:
            export = pool.submit(peer.call, "saveFile", dict(id=item, part=part, fd=writer))
            assert select.select([reader], [], [], 10)[0] and not export.done()
            for method in ("cancelCode", "suspend", "close"):
                pool.submit(peer.call, method).result(timeout=5)
                assert not export.done(), "export was not blocked during " + method
            try:
                pool.submit(peer.call, "state").result(timeout=5)
            except ValueError as error:
                assert str(error) == "state/not_running"
            else:
                raise AssertionError("closed session still served requests during export")
            assert not export.done()
        finally:
            os.close(reader)
            os.close(writer)
        try:
            export.result(timeout=5)
        except ValueError as error:
            assert str(error).startswith("saveFile/")
        else:
            raise AssertionError("broken pipe reported successful delivery")


def local_flow(library, root):
    """Exercise the exact native boundary including a zero-element ArkTS target array."""
    profile = root / "profile"
    document = root / "fixture.bin"
    document.write_bytes(bytes(range(256)) * 2049)
    picture = ROOT / "app" / "harmonyos" / "AppScope" / "resources" / "base" / "media" / "app_icon.png"
    with Peer(library, profile) as peer:
        offers = dict(offers=[dict(token="image/jpeg")], supported=["image/png", "image/jpeg"],
                      owner_ordered=False, bitmap_available=True)
        decision = peer.call("capture", offers)
        assert decision["action"] == "read_encoded" and decision["mime"] == "image/jpeg"
        assert peer.call("capture", dict(offers, supported=["image/png"]))["action"] == "reject"
        assert peer.call("capture", dict(offers, offers=[]))["action"] == "derived_bitmap_png"
        try:
            peer.call("commit", dict(request_id="empty", text="invalid", device_ids=[], local_only=False))
        except ValueError as error:
            assert str(error) == "commit/invalid_argument"
        else:
            raise AssertionError("empty selection reached network admission")
        text = peer.commit(text="Unic HarmonyOS 本地文本")
        image = peer.commit(file=picture, image=True)
        binary = peer.commit(file=document)
        for result in (text, image, binary):
            assert result["history_id"] and result["sync_disposition"] == "not_requested"
            assert not result.get("operation_id")
        assert len(peer.items()) == 3
        item = next(row for row in peer.items() if row["id"] == text["history_id"])
        request = dict(id=item["id"], expected_revision=item["revision"], tags=["pinned", "favorite", "review"])
        updated = peer.call("tags", request)
        assert set(updated["tags"]) == set(request["tags"])
        try:
            peer.call("tags", dict(request, tags=[]))
        except ValueError as error:
            assert str(error) == "tags/conflict"
        else:
            raise AssertionError("stale detail replaced newer tags")
        for outcome in ("deferred", "failed", "applied"):
            response = peer.call("copy", dict(id=text["history_id"]))
            assert response["preview"]["text"] == "Unic HarmonyOS 本地文本"
            peer.call("finishCopy", dict(response["ticket"], outcome=outcome))
        png = root / "clipboard.png"
        response = peer.call("copy", dict(id=image["history_id"], image_path=str(png)))
        assert response["preview"]["image"] and png.read_bytes() == picture.read_bytes()
        peer.call("finishCopy", dict(response["ticket"], outcome="applied"))
        peer.call("suspend")
        assert peer.call("state")["runtime"] == "suspended"
        peer.call("resume")
        assert peer.call("state")["runtime"] == "active"
    with Peer(library, profile) as peer:
        assert len(peer.items()) == 3 and not peer.devices()
        hits = peer.call("search", {"query": {"text_terms": ["HarmonyOS"]}})["hits"]
        assert len(hits) == 1 and hits[0]["item"]["id"] == text["history_id"]
        assert set(hits[0]["item"]["tags"]) == {"pinned", "favorite", "review"}
        # A missing selection must not truncate an existing destination.
        existing = root / "existing"
        existing.write_bytes(b"keep")
        with existing.open("r+b") as dst:
            try:
                peer.call("saveFile", dict(id=binary["history_id"], fd=dst.fileno(), part="missing"))
            except ValueError as error:
                assert str(error) == "saveFile/invalid_argument"
            else:
                raise AssertionError("unknown part saved")
        assert existing.read_bytes() == b"keep"
        for result, src in ((image, picture), (binary, document)):
            staged = peer.call("stageShare", result["history_id"])
            assert len(staged["files"]) == 1
            assert Path(staged["files"][0]["path"]).read_bytes() == src.read_bytes()
            (root / "saved").write_bytes(b"x" * (src.stat().st_size + 1))
            peer.export(result["history_id"], root / "saved", result == image)
            assert src.read_bytes() == (root / "saved").read_bytes()
        assert not any(x["kind"] == "send" for x in (peer.call("state").get("operations") or []))
        for method in ("cancelCode", "suspend"):
            pending = peer.call("reserveInvitation")
            peer.call(method)
            try:
                peer.call("createCode", pending)
            except ValueError as error:
                assert str(error) == "createCode/cancelled"
            else:
                raise AssertionError("retired invitation started a new request")
            peer.call("resume")
        stalled_destination(peer, binary["history_id"])
    with Peer(library, root / "search-profile") as search_peer:
        search_flow(search_peer)
        assert not any(x["kind"] == "send" for x in (search_peer.call("state").get("operations") or []))
    return {"stalled_export_shutdown": True, "search_matches": 52, "combined_filters": True, "local_items": 3, "sent": 0, "apply_outcomes": 3, "png_copy": True, "exports_compared": 2, "staged_shares": 2, "tags_reopened": True, "reopened": True}


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions must be enabled")
    with tempfile.TemporaryDirectory() as directory:
        where = Path(directory)
        print(json.dumps(local_flow(build(where), where)))
