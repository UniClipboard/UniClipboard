# 0053 step 7: native Linux clipboard acceptance

- Source: `16eb7ccab8a87e69a2a6123b4c788af1c5b9115e` on `inspect-issue-2738`.
- Scope: an isolated Linux X11 server and, if available, a Linux data-control compositor.

## Failure inventory before the fixture

1. The producer advertises one image MIME but the Board selects another target.
2. X11 `TARGETS` order changes the canonical MIME decision.
3. The selected image is truncated, converted, or imported as a file.
4. The selected invalid image falls through to another target or derived PNG.
5. The X11 owner exits before the Board reads the selected target.
6. An INCR transfer exceeds the selected bound or stalls without a terminal result.
7. The container lacks a real X11 or data-control compositor, while a synthetic protocol fixture is reported as native acceptance.
8. A native Board check is reported as a full daemon, UI, or cross-application paste result.

The fixture must record source and native-capture SHA-256 values, selected MIME,
the first failure, the exact server and binary identity, and any unrun route.

## Implementation and environment

The fixture is [e2e/linuximage/main.go](../../../../e2e/linuximage/main.go). It
publishes synthetic PNG and JPEG bytes, a minimal TIFF container, and the
checked-in GIF, WebP, HEIC, and HEIF files. X11 uses an external `xclip` owner
on an isolated Xvfb server. Wayland uses a clipboard-library owner on a
separate data-control connection to an isolated Sway headless compositor.
Both modes start an isolated production `unicd` with sync and telemetry
disabled, then read each offer through the production Linux `nativeboard`.
For each valid
image, the fixture compares source, Board, history content, and export hashes.
It checks image kind, exact MIME, and that the invalid selected WebP container
does not enter history. The final fixture also checks native host capabilities:
seven image read MIME values and PNG-only image write support.

- Host: macOS on Apple Silicon, Docker Linux arm64.
- X11 image: `unic-worktree-clipboard-e2e:local`, image ID `sha256:e9c6efda6c84bac5251168f248b0fb8e0ad928a1645e006ea61a211913d6156f`.
- Wayland image: `unic-worktree-clipboard-weston:local`, image ID `sha256:b5844ce7521219a4abf2661b67a9f28171bffbdc02f955fcf2293d0bed7e13dd`; Sway 1.10.1, headless pixman backend.
- Probe binary: Linux arm64, SHA-256 `0770d91fb7033d5ae066db1f8422cb1daeef00d725cfac9a3762f9fd64188a01`.
- Production `unicd`: Linux arm64, SHA-256 `2743d3329f732baf2d6dcb8186f2724004d8bf134aa7e3790d76f008f754c8b9`.

The first daemon attempt failed because the fixture killed the X11 owner
before the service's 400 ms observation interval. The raw first-failure stderr
is `/private/tmp/unic2738-linux-x11-daemon-first.err`, SHA-256
`117e664df03e0946e829acc8823b99f8008f6c899636`. The fixture then retained
the owner until history observation and passed. A new capability assertion
failed before the host change with `native image read capability missing:
image/jpeg`; `/private/tmp/unic2738-linux-cap-red.err` has SHA-256
`88bde0db94ec5d6dc72ed18353dbec9381495d9a22fab946d18213481738cc0b`.
Splitting read and write capability declarations made both native modes pass.

## Reproduction and result

Build from the repository root:

```sh
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o /private/tmp/unic2738-linuximage ./e2e/linuximage
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o /private/tmp/unic2738-unicd ./app/service/cmd/unicd
```

Use isolated containers and the exact commands below. The `docker run`
process creates its own display and private `UNIC_HOME`; it cleans them up at
exit. The fixture's standard output is the machine-readable receipt.

```sh
docker run --rm -v "$PWD:/src:ro" -v /private/tmp/unic2738-linuximage:/probe:ro -v /private/tmp/unic2738-unicd:/unicd:ro unic-worktree-clipboard-e2e:local sh -lc 'Xvfb :99 -screen 0 1280x800x24 -nolisten tcp >/tmp/xvfb.log 2>&1 & server=$!; trap "kill $server 2>/dev/null || true" EXIT; sleep 1; env -u WAYLAND_DISPLAY DISPLAY=:99 UNIC2738_DAEMON=/unicd /probe x11 /src/engine/testdata/original-image-v2' > docs/exec/archive/issue-2738/0053-step7-linux-x11.json
docker run --rm -v "$PWD:/src:ro" -v /private/tmp/unic2738-linuximage:/probe:ro -v /private/tmp/unic2738-unicd:/unicd:ro unic-worktree-clipboard-weston:local sh -lc 'mkdir -p /tmp/unic2738-runtime; chmod 700 /tmp/unic2738-runtime; printf "default_border pixel 1\n" >/tmp/unic2738-sway.conf; XDG_RUNTIME_DIR=/tmp/unic2738-runtime WLR_BACKENDS=headless WLR_RENDERER=pixman WLR_LIBINPUT_NO_DEVICES=1 sway -c /tmp/unic2738-sway.conf >/tmp/sway.log 2>&1 & server=$!; trap "kill $server 2>/dev/null || true" EXIT; sleep 2; env -u DISPLAY XDG_RUNTIME_DIR=/tmp/unic2738-runtime WAYLAND_DISPLAY=wayland-1 UNIC2738_DAEMON=/unicd /probe wayland /src/engine/testdata/original-image-v2' > docs/exec/archive/issue-2738/0053-step7-linux-wayland.json
```

Both modes passed eight scenarios: seven valid MIME values and one invalid
container. For every valid value, the source, Board, history, and export hashes
are equal. The invalid WebP body returned `invalid_argument` and did not add
history. `ReadFormats` contains seven images; `WriteFormats` contains PNG only.
The [X11 receipt](0053-step7-linux-x11.json) has SHA-256
`5fad722e81fd73e529725e18f01a8c722ad7afc22486fc3d7f8f1f03c581d225`.
The [Wayland receipt](0053-step7-linux-wayland.json) has SHA-256
`52f4cfdfd7c0097d5696ec3820f7965187e6ec785a90c3e3e2045a666b6c79ec`.

These runs use real X11 and Wayland compositor protocols in isolated headless
Linux containers. They do not prove physical desktop focus, third-party GUI
producer behavior, clipboard apply, X11 INCR at large sizes, 64/128 MiB memory
pressure, or a desktop-window workflow. Those cases remain `NOT_RUN`.
