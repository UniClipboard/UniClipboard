import { spawnSync } from "node:child_process";

const width = 48;
const height = 600;
const detailHandleLimit = height * 0.16;

function handleTop(frame) {
  const center = width / 2;
  function flat(row, left, right, color) {
    for (let column = left; column <= right; column++) {
      if (Math.abs(frame[row * width + center + column] - color) > 18) return false;
    }
    return true;
  }
  for (let row = 18; row < height - 4; row++) {
    const bar = frame[row * width + center];
    const surface = frame[(row - 4) * width + center];
    if (Math.abs(bar - surface) < 63) continue;
    if (flat(row, -7, 7, bar) && flat(row, -22, -17, surface) && flat(row, 16, 21, surface) &&
        flat(row - 4, -18, 18, surface) && flat(row + 4, -18, 18, surface)) return row;
  }
  return null;
}

function backdrop(frame) {
  const strip = frame.subarray(40 * width, 46 * width);
  return strip.reduce((sum, value) => sum + value, 0) / strip.length;
}

export function measureDeviceSheet(frames, law) {
  const positions = frames.map(handleTop);
  const openings = [];
  const violations = [];
  let start = 0;
  while (start < frames.length) {
    if (positions[start] === null) {
      start++;
      continue;
    }
    let end = start;
    while (end + 1 < frames.length && positions.slice(end + 1, end + 4).some(top => top !== null)) end++;
    const path = positions.slice(start, end + 1).map(top => top ?? height);
    const settled = Math.min(...path);
    if (settled < detailHandleLimit) {
      const preceding = frames.slice(Math.max(0, start - 3), start);
      const restingLight = preceding.length ? Math.max(...preceding.map(backdrop)) : backdrop(frames[start]);
      let highest = height;
      let reversal = 0;
      let exposed = false;
      const arrival = path.findLastIndex(top => top <= settled + law.max_reverse_px);
      for (let index = 0; index <= arrival; index++) {
        const top = path[index];
        highest = Math.min(highest, top);
        reversal = Math.max(reversal, top - highest);
        if (top < height / 2 && backdrop(frames[start + index]) >= restingLight * 0.9) exposed = true;
      }
      openings.push({ start, end, first: path[0], settled, reversal, exposed });
      if (exposed || reversal > law.max_reverse_px) {
        violations.push({
          ruleId: "SPEC-MOB-PIX-SHEET-FLASH", location: `opening ${openings.length}`,
          message: `Frames ${start}–${end}: exposed before dimming=${exposed}, reverse travel=${reversal}px`,
        });
      }
    }
    start = end + 1;
  }
  if (openings.length !== law.openings) {
    violations.push({
      ruleId: "SPEC-MOB-PIX-SHEET-COUNT", location: "Android paired devices",
      message: `Expected ${law.openings} detail sheets, found ${openings.length}`,
    });
  }
  return { frameCount: frames.length, openings, violations };
}

export function evaluateDeviceSheetVideo(video, law) {
  const decoded = spawnSync("ffmpeg", [
    "-v", "error", "-xerror", "-nostdin", "-i", video, "-map", "0:v:0",
    "-vf", `crop=iw/6:ih,scale=${width}:${height}:flags=area,format=gray,settb=1/60,setpts=N`,
    "-fps_mode", "passthrough", "-f", "rawvideo", "pipe:1",
  ], { maxBuffer: 128 * 1024 * 1024 });
  const size = width * height;
  if (decoded.status !== 0 || !decoded.stdout.length || decoded.stdout.length % size) {
    return { violations: [{
      ruleId: "SPEC-MOB-PIX-SHEET-VIDEO", location: video, message: "Could not decode complete frames with FFmpeg",
    }] };
  }
  const frames = [];
  for (let offset = 0; offset < decoded.stdout.length; offset += size) {
    frames.push(decoded.stdout.subarray(offset, offset + size));
  }
  return measureDeviceSheet(frames, law);
}
