"""Record an isolated HarmonyOS emulator display through hdc without host audio or desktop access."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
import json
from pathlib import Path
import re
from statistics import median
import subprocess
import tarfile
import tempfile
import time
import uuid

from PIL import Image


def verify_edges(directory, samples, bounds, screenshot):
    """Both sheet edges must remain visible throughout the single action."""
    with Image.open(screenshot) as still:
        screen_height = still.height
    for number, _ in samples:
        with Image.open(directory / f"{number}.jpeg") as image:
            frame = image.convert("L")
        top, bottom = [round(bounds[i] * frame.height / screen_height) for i in (1, 3)]

        def light(y):
            return median(frame.getpixel((x, y)) for x in range(frame.width // 2, frame.width * 5 // 6, 11))

        # Native sheet edges may land between compressed pixels after rescaling.
        if light(top+1) - light(top-2) < 15:
            raise AssertionError(f"upper sheet edge moved at sample {number}")
        if light(top+6) < 220:
            raise AssertionError(f"sheet dimmed by another dialog at sample {number}")
        # A bottom sheet touches the display edge including the navigation area.
        if bottom == frame.height:
            if abs(light(bottom-2) - light(top+6)) > 12:
                raise AssertionError(f"lower sheet edge uncovered at sample {number}")
        elif light(bottom-1) - light(bottom) < 15:
            raise AssertionError(f"lower sheet edge moved at sample {number}")
    return {"top_visible": len(samples), "bottom_visible": len(samples)}


def verify_dismissal(directory, samples):
    # The status area starts under the sheet scrim and ends on the page.
    # An alert over the sheet would darken it a second time.
    light = []
    for number, _ in samples:
        with Image.open(directory / f"{number}.jpeg") as image:
            y = image.height // 40
            band = image.crop((image.width // 3, y, 2 * image.width // 3, y + 1)).convert("L")
            light.append(median(band.getpixel((x, 0)) for x in range(band.width)))
    if min(light) < light[0] - 12 or light[-1] < light[0] + 30:
        raise AssertionError("expected a single sheet dismissal without another overlay")
    return {"initial": light[0], "minimum": min(light), "final": light[-1]}


def encode(archive, directory, output, verify):
    # Preserve the actual capture cadence. Never interpolate UI states.
    with tarfile.open(archive) as stream:
        for entry in stream:
            if not entry.isfile() or not re.fullmatch(r"(?:\d+\.jpeg|timing)", entry.name):
                raise RuntimeError("unexpected recording entry")
            stream.extract(entry, directory, filter="data")
    samples = [tuple(map(int, row.split())) for row in (directory / "timing").read_text().splitlines()]
    if len(samples) < 20 or samples[-1][1] - samples[0][1] < 3_000_000_000:
        raise RuntimeError("insufficient capture frames")
    observation = verify(directory, samples) if verify else {}
    sequence = []
    intervals = []
    for (frame, start), (_, end) in zip(samples, samples[1:]):
        interval = (end - start) / 1e9
        if interval <= 0:
            raise RuntimeError("non-monotonic capture")
        intervals.append(interval)
        sequence.append(f"file '{frame}.jpeg'\nduration {interval:.6f}\n")
    sequence.append(f"file '{samples[-1][0]}.jpeg'\n")
    (directory / "display.txt").write_text("".join(sequence))
    subprocess.run(["ffmpeg", "-v", "error", "-nostdin", "-f", "concat", "-i", "display.txt",
                    "-an", "-vf", "fps=30,format=yuv420p", "-c:v", "libx264", "-preset", "fast",
                    "-crf", "15", "-movflags", "+faststart", str(output)], cwd=directory,
                   check=True, timeout=90)
    output.with_suffix(".json").write_text(json.dumps({
        "source": "hdc snapshot_display", "samples": len(samples), "seconds": sum(intervals), **observation,
        "max_interval": max(intervals), "intervals": intervals
    }, indent=2) + "\n")


def capture(phone, key, bounds):
    def verify(directory, samples):
        if bounds:
            return {"edges": verify_edges(directory, samples, bounds, phone.output / (key + ".png"))}
        return {"dismissal": verify_dismissal(directory, samples)}
    return record_interaction(phone, key, verify)


@contextmanager
def record_interaction(phone, key, verify=None):
    # No screenrecord command on the API 24 emulator. Sample its actual
    # display independently of the gestures. Stop even if an assertion fails.
    remote = "/data/local/tmp/unic-record-" + uuid.uuid4().hex
    archive = phone.output / (key + ".tar")
    script = f"""cd {remote} || exit 1
i=0
stop=$(($(date +%s) + 30))
while [ $(date +%s) -lt $stop ]; do
    if [ -f done ] && [ $i -ge 20 ]; then
        tar -cf frames.tar timing *.jpeg && echo saved
        exit
    fi
    start=$(date +%s%N)
    snapshot_display -f {remote}/$i.jpeg -w 780 -h 1688 >/dev/null || exit 1
    echo "$i $start" >> timing
    i=$((i+1))
done
echo expired"""
    phone.shell("mkdir", remote)
    try:
        with ThreadPoolExecutor(max_workers=1) as pool:
            recorder = pool.submit(phone.shell, script)
            try:
                # Let the viewer see the untouched initial state.
                time.sleep(1.8)
                yield
                time.sleep(1.5)
            finally:
                phone.shell("touch", remote + "/done")
                result = recorder.result(timeout=40).splitlines()
                if "expired" in result:
                    raise RuntimeError("capture deadline elapsed before the interaction finished")
                if "saved" not in result:
                    raise RuntimeError("recording failed")
                phone.hdc("file", "recv", remote + "/frames.tar", archive)
    finally:
        phone.shell("rm -rf", remote)
    with tempfile.TemporaryDirectory() as local:
        encode(archive, Path(local), phone.output / (key + ".mp4"), verify)
