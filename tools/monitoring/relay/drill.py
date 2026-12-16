"""Replay the node outage and verify local webhook grouping and recovery."""

import datetime as dt
import http.server
import json
import pathlib
import queue
import re
import subprocess
import tempfile
import threading
import time
import urllib.request


HERE = pathlib.Path(__file__).resolve().parent
events = queue.Queue()


class Receiver(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        notification = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        events.put((notification["status"], notification["groupLabels"]["node"],
                    len(notification["alerts"])))
        self.send_response(204)
        self.end_headers()

    def log_message(self, *args):
        pass


def replay(base):
    for _ in range(100):
        try:
            with urllib.request.urlopen(base + "/-/ready", timeout=1):
                break
        except OSError:
            time.sleep(0.1)
    else:
        raise RuntimeError("local Alertmanager did not start")

    origin = dt.datetime.now(dt.timezone.utc) - dt.timedelta(minutes=1)
    alert = {"labels": {"alertname": "RelayStoreZero", "node": "cn", "severity": "critical"},
             "startsAt": origin.isoformat()}
    actual = []
    for index, minutes in enumerate([10, 10, 1]):
        alert["endsAt"] = (origin + dt.timedelta(minutes=minutes)).isoformat()
        req = urllib.request.Request(base + "/api/v2/alerts", json.dumps([alert]).encode(),
                                     {"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=3):
            pass
        if index == 1:
            try:
                duplicate = events.get(timeout=2)
            except queue.Empty:
                continue
            raise RuntimeError(f"unexpected duplicate: {duplicate}")
        actual.append(events.get(timeout=10))
    if actual != [("firing", "cn", 1), ("resolved", "cn", 1)]:
        raise RuntimeError(actual)
    print(json.dumps({"notifications": actual, "duplicate_suppressed": True}))


def main():
    subprocess.run(["promtool", "check", "config", "prometheus.yml"], cwd=HERE, check=True)
    subprocess.run(["promtool", "test", "rules", "rules.test.yml"], cwd=HERE, check=True)
    subprocess.run(["amtool", "check-config", "alertmanager.yml"], cwd=HERE, check=True)
    with tempfile.TemporaryDirectory() as tmp, http.server.HTTPServer(("127.0.0.1", 0), Receiver) as sink:
        board = json.loads((HERE / "dashboard.json").read_text())
        targets = [target for panel in board["panels"] for target in panel["targets"]]
        queries = [{"record": f"relay:panel_{i}",
                    "expr": re.sub(r"\$(node|platform|size_class)", ".*", target["expr"])}
                   for i, target in enumerate(targets)]
        rules = pathlib.Path(tmp) / "queries.yml"
        rules.write_text(json.dumps({"groups": [{"name": "dashboard", "rules": queries}]}))
        subprocess.run(["promtool", "check", "rules", rules], check=True)
        threading.Thread(target=sink.serve_forever, daemon=True).start()
        config = (HERE / "alertmanager.yml").read_text().replace("19094", str(sink.server_port))
        config = config.replace("30s", "1s").replace("5m", "1s")
        path = pathlib.Path(tmp) / "alertmanager.yml"
        path.write_text(config)
        with http.server.HTTPServer(("127.0.0.1", 0), Receiver) as port:
            address = f"127.0.0.1:{port.server_port}"
        worker = subprocess.Popen(["alertmanager", "--config.file=" + str(path),
                                   "--storage.path=" + tmp, "--cluster.listen-address=",
                                   "--web.listen-address=" + address, "--log.level=error"])
        try:
            replay("http://" + address)
        finally:
            worker.terminate()
            worker.wait(timeout=10)
            sink.shutdown()


if __name__ == "__main__":
    main()
