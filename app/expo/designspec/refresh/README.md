# Nearby refresh replay

Run from `app/expo` with the repository's Node version and npm dependencies.

```sh
npm run designspec -- --json
npm run verify
```

Both commands replay six grayscale PNG strips without FFmpeg or a simulator.
Inspect `refreshReport.cases` in the JSON or `dist/verification/designspec.log`.
Each `before` strip must produce three separate
`SPEC-MOB-PIX-REFRESH-NO-FLICKER` findings. Each `after` strip must produce
three complete turns and no findings. A missing strip, a merged event or an
unexpected failure fails the check. The default command also checks the current
controller and both render paths. Capture fresh footage for changes to native
appearance or timing.

## Inspect a new capture

Start at rest, tap the nearby refresh button three times about 2.5 seconds
apart and record until it settles. Use a fixed viewport. Find the glyph center
from the tap target and supply a tight square in native pixels. The four
numbers are the left edge, top edge, width and height. Use the encoded
orientation of the recording. The following example uses the Android demo.

```sh
npm run designspec -- --refresh-video "$VIDEO" --refresh-roi 956,1438,60,60 --refresh-taps 3 --json
npm run designspec -- --refresh-frames "$PNG_DIR" --refresh-roi 956,1438,60,60 --refresh-taps 3 --json
```

The movie command uses FFmpeg and ffprobe. Supply PNGs at 30 fps in filename
order. The six original movies can omit the region and tap count. Their
[SHA-256 entries](recordings.json) identify the crop and three-tap protocol.
The detector always measures the supplied pixels. Other recordings require
an explicit region. Use `--refresh-taps` to detect absent or extra interactions.

The detector samples at 30 fps. It compares button luminance against the
resting crop and matches the glyph at 30-degree increments about a fixed pivot.
The [laws](../laws.toml) require at least 400 ms and three distinct non-rest
orientations. A brief Android press tint can end before rotation begins.
That separate tint and gap contribute no time to the turn. The measurements
describe rendered feedback at the sampling rate. They do not measure the
controller clock, network latency or haptics.

## Recording sources

The demo used `devices-empty`, simplified Chinese and the light theme. The
baseline was `e72922b3f3069117916369810faae00d941d1a3b`. The second set used
the working tree with in-place rotation. Each strip stores three 60 × 60 crops
per frame. The first two retain the neighboring scan and label activity or
the static unavailable state. Only the third cell enters the detector.
The manifest records the movie's byte count and SHA-256. It also pins
the SHA-256 of the strip's decoded RGBA bytes to detect accidental replacement.

| Scene | Device | Button region | Expected before and after |
| --- | --- | --- | --- |
| ios-unavailable | iPhone 17 Pro, iOS 26.5 | 932,1394,60,60 | Three flashes, then three turns with the state unchanged |
| ios-ready | iPhone 17 Pro, iOS 26.5 | 1038,1216,60,60 | Three flashes, then three turns during scanning |
| android-ready | Pixel 8, API 34 | 956,1438,60,60 | Three flashes, then three turns despite press and scan animation |

To regenerate a strip from an original movie, verify its SHA-256 first.
Set `LEFT`, `MIDDLE`, `X`, `Y` and `FRAMES` from the matching scene and
revision in `recordings.json`. Use FFmpeg 8 and save to a fresh output path.

```sh
ffmpeg -v error -i "$VIDEO" -filter_complex \
  "fps=30,format=gray,split=3[a][b][c];[a]crop=60:60:$LEFT:$Y[l];[b]crop=60:60:$MIDDLE:$Y[m];[c]crop=60:60:$X:$Y[r];[l][m][r]hstack=inputs=3,tile=1x$FRAMES" \
  -frames:v 1 -pix_fmt gray -pred none -compression_level 9 "$OUTPUT.png"
```
