# 0054 original image import benchmark

- Date: 2026-12-07.
- Baseline: `6948a305261535417410b8317eee822daa11f7a1` (`origin/main` merge base).
- Candidate: `ac759f4b9256286e6bc4d2b17c92f5b6bb64b039` plus the two benchmark files listed below.
- Engine benchmark source SHA-256: `f34cc58a0cc3b4f687a4f350c5629404204b7a858c2eb2669fd317474dedcfc3`.
- macOS Board benchmark source SHA-256: `5a79052488683453c2d673c13fd8a434de2d657181549517a7157d83e245da35`.
- Host: Apple M4 (`Mac16,10`), 24 GiB RAM, macOS 27.0, Go 1.27.4, darwin/arm64.
- Isolation: detached worktrees at both exact commits, `GOMAXPROCS=1`, `-cpu=1`, `TMPDIR=/private/tmp`. One Engine profile per benchmark process. The benchmark creates encoded bytes and the profile before starting its timer. Concurrent work in the shared source worktree was excluded from both builds.

## Result

The shared import paths showed no repeatable slowdown in three alternating runs. Each measured operation includes `Engine.ImportContent` and `Engine.ReleaseContent`. It excludes Engine startup, history commit, native clipboard reads, peer transfer, UI work, and disk durability after `Close`.

| Format | Encoded input | Baseline median (range) | Candidate median (range) | Median change | Candidate heap bytes / allocations per operation |
| --- | ---: | ---: | ---: | ---: | ---: |
| PNG | Deterministic 1024 × 1024 image | 224.6 µs (210.9–227.1) | 223.0 µs (216.8–226.8) | −0.7% | 3,156,172 B / 20 |
| JPEG | Same pixels, quality 90 | 966.2 µs (892.5–1,175.2) | 886.9 µs (885.7–930.1) | −8.2% | 50,750 B / 56 |
| TIFF | Synthetic valid 8 MiB container | 5.851 ms (5.837–6.701) | 6.109 ms (5.905–6.355) | +4.4% | 37,613 B / 56 |

The paired changes were PNG `−1.8%, +2.8%, +1.0%`, JPEG `−20.9%, −0.8%, −8.2%`, and TIFF `−5.2%, +1.2%, +4.4%`. The PNG and TIFF signs change; the JPEG baseline range is wider than the observed median difference. These measurements do not establish either a speedup or a regression.

The baseline cannot import the four new image formats. On the candidate, the valid 8 MiB HEIC container took 6.331 ms median (6.282–10.711 ms), with 42,301 heap bytes and 90 allocations per operation. Its median was 3.6% slower than the candidate's equally sized TIFF fixture. HEIC performs full container validation; TIFF checks its header. The fixtures differ in structure, so this is a workload comparison, not a before/after result. The 10.711 ms HEIC sample and small-format samples show substantial run variation. The small GIF, WebP, HEIC, and HEIF fixtures (225–496 bytes) took 0.231, 0.467, 0.794, and 0.443 ms median, respectively. Their throughput figures are dominated by fixed file creation and removal costs and should not be extrapolated to large images.

## Memory result

`B/op` is Go heap allocation during the timed operation. `maximum resident set size` from `/usr/bin/time -l` is the peak RSS of one benchmark process. These are different measurements. Each RSS sample uses a fresh process and one capture or import. The 128 MiB input buffer is populated before the operation and remains live in the process. The macOS named-pasteboard setup also creates native `NSData` and may use memory in the pasteboard service outside the measured process.

| Path and fixture | Baseline peak RSS median | Candidate peak RSS median | Candidate Go heap allocation for first operation |
| --- | ---: | ---: | ---: |
| Engine PNG import | 52.7 MiB | 52.8 MiB | 3,156,576 B |
| Engine TIFF 128 MiB import | 163.0 MiB | 162.9 MiB | 121,920 B |
| Engine HEIC 128 MiB import | Unsupported | 163.3 MiB | 134,832 B |
| macOS named-pasteboard TIFF 128 MiB capture | 282.2 MiB | 282.5 MiB | 78,880 B |
| macOS named-pasteboard HEIC 128 MiB capture | Unsupported | 282.6 MiB | 79,008 B |

The matched TIFF Engine peak differs by less than 0.1 MiB. The matched macOS capture peak differs by about 0.2 MiB. Candidate HEIC peaks are about 0.4 MiB above candidate TIFF for Engine import and 0.1 MiB above it for named-pasteboard capture. This run does not show a material peak-RSS increase on the shared paths. The roughly 283 MiB named-pasteboard process peak includes the 128 MiB producer buffer and native pasteboard data; it is not a measurement of an ordinary Desktop consumer process. The macOS test uses an isolated named pasteboard and does not touch the general clipboard or launch the GUI.

The earlier repeated 8 MiB import runs provide a steadier per-operation heap allocation comparison: PNG uses about 3.156 MiB on both revisions, TIFF uses about 37.6 KiB on both, and candidate HEIC uses about 42.3 KiB. Native Cocoa allocations do not appear in Go `B/op`.

### Raw peak RSS samples

Values are bytes from `/usr/bin/time -l`; one process and one operation per sample.

| Path | Round 1 | Round 2 | Round 3 |
| --- | ---: | ---: | ---: |
| Baseline Engine PNG | 55,296,000 | 55,181,312 | 55,312,384 |
| Candidate Engine PNG | 55,197,696 | 55,394,304 | 55,312,384 |
| Baseline Engine TIFF 128 MiB | 170,557,440 | 170,885,120 | 170,868,736 |
| Candidate Engine TIFF 128 MiB | 170,852,352 | 170,786,816 | 170,737,664 |
| Candidate Engine HEIC 128 MiB | 171,360,256 | 171,245,568 | 171,229,184 |
| Baseline named-pasteboard TIFF 128 MiB | 295,976,960 | 295,862,272 | 295,960,576 |
| Candidate named-pasteboard TIFF 128 MiB | 296,173,568 | 296,157,184 | 296,189,952 |
| Candidate named-pasteboard HEIC 128 MiB | 296,288,256 | 296,321,024 | 296,206,336 |

## Raw samples

Values are `ns/op`; the benchmark timer excludes fixture construction and Engine startup. `go test -benchmem` also reported the heap values above.

| Round | Baseline PNG | Candidate PNG | Baseline JPEG | Candidate JPEG | Baseline TIFF 8 MiB | Candidate TIFF 8 MiB | Candidate HEIC 8 MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 227,108 | 222,979 | 1,175,183 | 930,124 | 6,700,631 | 6,354,751 | 6,330,694 |
| 2 | 210,946 | 216,820 | 892,466 | 885,665 | 5,837,235 | 5,904,530 | 10,710,753 |
| 3 | 224,565 | 226,778 | 966,151 | 886,933 | 5,850,830 | 6,108,622 | 6,282,481 |

| Sample | GIF | WebP | HEIC | HEIF |
| --- | ---: | ---: | ---: | ---: |
| 1 | 213,864 | 219,237 | 794,236 | 442,698 |
| 2 | 280,343 | 467,225 | 875,830 | 492,701 |
| 3 | 230,770 | 939,602 | 579,163 | 314,429 |

## Reproduce

Run from the shared repository root. The benchmark source is copied into both detached worktrees because both source revisions predate it. Run baseline and candidate in alternating order for each round. Run V2 cases only on the candidate.

```sh
mkdir -p .build/original-image-bench
git worktree add --detach .build/original-image-bench/base 6948a305261535417410b8317eee822daa11f7a1
git worktree add --detach .build/original-image-bench/candidate ac759f4b9256286e6bc4d2b17c92f5b6bb64b039
cp engine/original_image_bench_test.go .build/original-image-bench/base/engine/
cp engine/original_image_bench_test.go .build/original-image-bench/candidate/engine/
for round in 1 2 3; do
  (cd .build/original-image-bench/base && TMPDIR=/private/tmp GOMAXPROCS=1 go test ./engine -run '^$' -bench '^BenchmarkOriginalImageImport(PNG|JPEG|TIFF8MiB)$' -benchtime=1s -count=1 -benchmem -cpu=1) > ".build/original-image-bench/base-$round.txt"
  (cd .build/original-image-bench/candidate && TMPDIR=/private/tmp GOMAXPROCS=1 go test ./engine -run '^$' -bench '^BenchmarkOriginalImageImport(PNG|JPEG|TIFF8MiB|HEIC8MiB)$' -benchtime=1s -count=1 -benchmem -cpu=1) > ".build/original-image-bench/candidate-$round.txt"
done
(cd .build/original-image-bench/candidate && TMPDIR=/private/tmp GOMAXPROCS=1 go test ./engine -run '^$' -bench '^BenchmarkOriginalImageImportV2$' -benchtime=1s -count=3 -benchmem -cpu=1) > .build/original-image-bench/v2.txt
```

For the memory run, use the same detached revisions and copy both benchmark sources to their corresponding packages. Compile each test binary in its own worktree. Run the binary from the package directory so its relative fixture path resolves. Repeat each command in three fresh processes and capture standard error, which contains `/usr/bin/time -l`.

```sh
cp internal/nativeboard/board_darwin_bench_test.go .build/original-image-bench/base/internal/nativeboard/
cp internal/nativeboard/board_darwin_bench_test.go .build/original-image-bench/candidate/internal/nativeboard/
(cd .build/original-image-bench/base && TMPDIR=/private/tmp go test -c -o ../base-engine-bench ./engine && TMPDIR=/private/tmp go test -c -o ../base-native-bench ./internal/nativeboard)
(cd .build/original-image-bench/candidate && TMPDIR=/private/tmp go test -c -o ../candidate-engine-bench ./engine && TMPDIR=/private/tmp go test -c -o ../candidate-native-bench ./internal/nativeboard)
for round in 1 2 3; do
  for revision in base candidate; do
    (cd ".build/original-image-bench/$revision/engine" && TMPDIR=/private/tmp GOMAXPROCS=1 /usr/bin/time -l "../../$revision-engine-bench" -test.run '^$' -test.bench '^BenchmarkOriginalImageImportPNG$' -test.benchtime=1x -test.cpu=1 -test.benchmem) > ".build/original-image-bench/$revision-engine-PNG-$round.txt" 2>&1
    (cd ".build/original-image-bench/$revision/engine" && TMPDIR=/private/tmp GOMAXPROCS=1 /usr/bin/time -l "../../$revision-engine-bench" -test.run '^$' -test.bench '^BenchmarkOriginalImageImportTIFF128MiB$' -test.benchtime=1x -test.cpu=1 -test.benchmem) > ".build/original-image-bench/$revision-engine-TIFF-$round.txt" 2>&1
    (cd ".build/original-image-bench/$revision/internal/nativeboard" && TMPDIR=/private/tmp GOMAXPROCS=1 /usr/bin/time -l "../../../$revision-native-bench" -test.run '^$' -test.bench '^BenchmarkNamedPasteboardCaptureTIFF128MiB$' -test.benchtime=1x -test.cpu=1 -test.benchmem) > ".build/original-image-bench/$revision-native-TIFF-$round.txt" 2>&1
  done
  (cd .build/original-image-bench/candidate/engine && TMPDIR=/private/tmp GOMAXPROCS=1 /usr/bin/time -l ../../candidate-engine-bench -test.run '^$' -test.bench '^BenchmarkOriginalImageImportHEIC128MiB$' -test.benchtime=1x -test.cpu=1 -test.benchmem) > ".build/original-image-bench/candidate-engine-HEIC-$round.txt" 2>&1
  (cd .build/original-image-bench/candidate/internal/nativeboard && TMPDIR=/private/tmp GOMAXPROCS=1 /usr/bin/time -l ../../../candidate-native-bench -test.run '^$' -test.bench '^BenchmarkNamedPasteboardCaptureHEIC128MiB$' -test.benchtime=1x -test.cpu=1 -test.benchmem) > ".build/original-image-bench/candidate-native-HEIC-$round.txt" 2>&1
done
```

The 8 MiB TIFF has a valid header and zero-filled payload. The 8 MiB HEIC uses the checked-in valid fixture followed by a structurally valid ISO BMFF `free` box with zero-filled payload. The 128 MiB fixtures populate the full buffer before setting the TIFF header or HEIC `free` box. These synthetic workloads do not measure decoding or realistic compression ratios. The Engine memory run does not cover the native host. The named-pasteboard run does not cover the complete Desktop process or other platforms. Repeat complete native workflows with real images before making platform-wide resource claims.
