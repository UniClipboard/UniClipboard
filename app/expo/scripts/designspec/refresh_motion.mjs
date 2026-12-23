// One grayscale crop per sample, at a constant frame rate. The same detector
// handles movie frames, PNG sequences and the checked-in recording strips.
function visiblyDifferent(frame, reference) {
  // The original 60x60 crop needed 48 changed pixels above the noise floor.
  const minimum = Math.max(6, Math.ceil(frame.length * 48 / (60 * 60)));
  let changed = 0;
  for (let i = 0; i < frame.length; ++i) {
    if (Math.abs(frame[i] - reference[i]) > 22 && ++changed >= minimum) return true;
  }
  return false;
}

// Tap coordinates can be rounded to whole points before conversion to pixels.
// Refine the pivot once from the resting ink. Never follow a moving glyph.
function glyphCenter(rest, size) {
  const middle = (size - 1) / 2;
  const background = Uint8Array.from(rest).sort()[Math.floor(rest.length / 2)];
  let left = size, right = -1, top = size, bottom = -1;
  for (let i = 0; i < rest.length; ++i) {
    if (Math.abs(rest[i] - background) < 40) continue;
    const x = i % size;
    const y = Math.floor(i / size);
    if (Math.hypot(x - middle, y - middle) > 0.45 * size) continue;
    left = Math.min(left, x);
    right = Math.max(right, x);
    top = Math.min(top, y);
    bottom = Math.max(bottom, y);
  }
  const x = (left + right) / 2;
  const y = (top + bottom) / 2;
  return Math.max(Math.abs(x - middle), Math.abs(y - middle)) <= 0.05 * size
    ? [x, y] : [middle, middle];
}

// Compare the resting glyph with rotated copies around the *same* center.
// Normalized correlation ignores press dimming and works with either theme.
// Only sample the inscribed disk to exclude the edge of the surrounding pill.
function turnMatcher(rest, size) {
  const [cx, cy] = glyphCenter(rest, size);
  const points = [];
  for (let i = 0; i < rest.length; ++i) {
    const x = i % size - cx;
    const y = Math.floor(i / size) - cy;
    if (x * x + y * y < (size * 0.45) ** 2) points.push({ i, x, y });
  }
  function normalize(values) {
    const mean = values.reduce((sum, v) => sum + v, 0) / values.length;
    let power = 0;
    for (let i = 0; i < values.length; i++) {
      values[i] -= mean;
      power += values[i] ** 2;
    }
    const norm = Math.sqrt(power) || 1;
    for (let i = 0; i < values.length; i++) values[i] /= norm;
    return values;
  }

  const templates = Array.from({ length: 12 }, (_, step) => {
    const cos = Math.cos(step * Math.PI / 6);
    const sin = Math.sin(step * Math.PI / 6);
    return normalize(points.map(({ x, y }) =>
      rest[Math.round(cy + y * cos - x * sin) * size + Math.round(cx + x * cos + y * sin)]));
  });
  return (frame) => {
    const observed = normalize(points.map(({ i }) => frame[i]));
    const scores = templates.map(template => {
      let score = 0;
      for (let i = 0; i < observed.length; i++) score += observed[i] * template[i];
      return score;
    });
    const best = Math.max(...scores);
    return {
      pose: best >= 0.6 && best - scores[0] >= 0.1 ? scores.indexOf(best) : 0,
      sameGlyph: scores[0] >= 0.9,
    };
  };
}

function findEpisodes(frames, fps, size, minPoses) {
  const ms = n => Math.round(n * 1000 / fps);
  const settle = Math.ceil(0.3 * fps);
  const episodes = [];
  let anchor = frames[0];
  let match;
  let start;
  let lastChange;
  const finish = (end, kind) => {
    // A single transition to another stable baseline is not a tap.
    if (end > start) {
      match ??= turnMatcher(anchor, size);
      const poses = new Set();
      let tintOnly = true;
      for (let i = start; i < end; ++i) {
        const { pose, sameGlyph } = match(frames[i]);
        if (pose) poses.add(pose);
        tintOnly &&= sameGlyph;
      }
      const previous = episodes.at(-1);
      // On Android the pressed tint can clear just before rotation starts.
      // Discard only that short, unchanged-glyph prelude. Never credit the
      // tint or the still gap towards the duration of the following turn.
      if (previous?.tintOnly && previous.durationMs < 200 && poses.size >= minPoses &&
          ms(start - previous.endFrame) <= 250) {
        episodes.pop();
      }
      episodes.push({
        startFrame: start, endFrame: end, startMs: ms(start), endMs: ms(end),
        durationMs: ms(end - start), poses: poses.size, tintOnly, kind,
      });
    }
    start = undefined;
  };

  for (let i = 1; i < frames.length; ++i) {
    const frame = frames[i];
    if (!visiblyDifferent(frame, anchor)) {
      if (start !== undefined) finish(i, "returned-to-rest");
    } else if (start === undefined) {
      start = lastChange = i;
    } else if (visiblyDifferent(frame, frames[i - 1])) {
      lastChange = i;
    } else if (i - lastChange >= settle) {
      finish(lastChange, "settled-new-state");
      anchor = frame;
      match = undefined;
    }
  }
  if (start !== undefined) finish(frames.length, "active-at-end");
  return episodes;
}

export function measureRefresh(frames, law, { roi, sourceLabel, expectedTaps, fps = 30 }) {
  const minPoses = law.min_rotated_poses ?? 3;
  const episodes = findEpisodes(frames, fps, roi[2], minPoses);
  const violations = [];
  const fail = (code, message, episode) => violations.push({
    ruleId: `SPEC-MOB-PIX-REFRESH-${code}`,
    location: episode ? `${sourceLabel}@${episode.startMs}ms..${episode.endMs}ms` : sourceLabel,
    message,
  });
  if (!episodes.length) fail("NO-EPISODE", "No refresh activity inside the button");
  if (expectedTaps != null && episodes.length !== expectedTaps) {
    fail("TAP-COUNT", `Expected ${expectedTaps} taps, observed ${episodes.length}`);
  }
  for (const episode of episodes) {
    if (episode.durationMs < law.min_video_episode_ms) {
      fail("NO-FLICKER", `Button feedback lasted ${episode.durationMs}ms, below ${law.min_video_episode_ms}ms`, episode);
    } else if (episode.poses < minPoses) {
      fail("NO-TURN", `Observed ${episode.poses} rotated glyph positions, expected at least ${minPoses}`, episode);
    }
    if (episode.kind === "active-at-end") {
      fail("INCOMPLETE", "Recording ended before the button settled", episode);
    }
  }
  return { frameCount: frames.length, fps, roi, expectedTaps, episodes, violations };
}
