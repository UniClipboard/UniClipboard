#!/usr/bin/env bash
set -euo pipefail

case "$SCOPE:$TARGET" in
  rpm:*) image=fedora:43 ;;
  archlinux:linux-amd64) image=archlinux:base ;;
  archlinux:linux-arm64) image=menci/archlinuxarm:base ;;
  *) exit 2 ;;
esac
docker pull "$image"
docker image inspect "$image" --format '{{.Id}} {{.Architecture}}' | tee .build21-evidence/container.txt
docker run --rm \
  --mount "type=bind,source=$PWD/.github/acceptance,target=/acceptance,readonly" \
  --mount "type=bind,source=$PWD/.build21-assets,target=/work/.build21-assets,readonly" \
  --mount "type=bind,source=$PWD/.build21-evidence,target=/work/.build21-evidence" \
  --workdir /work -e TARGET -e SCOPE -e GITHUB_ACTIONS=true -e RUNNER_TEMP=/tmp \
  "$image" bash -euc '
    if [[ "$SCOPE" == rpm ]]; then
      dnf -y install python3 xorg-x11-server-Xvfb xorg-x11-xauth dbus-daemon openbox xdotool ImageMagick
    else
      pacman -Syu --noconfirm --needed --disable-sandbox-filesystem python xorg-server-xvfb xorg-xauth dbus openbox xdotool imagemagick
    fi
    xvfb-run -a -s "-screen 0 1600x1000x24" dbus-run-session -- bash -euc "
      openbox >/tmp/unic-openbox.log 2>&1 &
      exec python3 /acceptance/build21.py test \"\$TARGET\" \"\$SCOPE\""
  '
