#!/usr/bin/env bash
set -euo pipefail
source_recipe="$PWD/dist/aur-build"
mkdir -p "$source_recipe"
cp "$1" "$source_recipe/"
if [[ -n "$PREVIEW_SOURCE" ]]; then
  sed -i "s/#branch=main')/#commit=$PREVIEW_SOURCE')/" "$source_recipe/PKGBUILD"
  grep -Fq "#commit=$PREVIEW_SOURCE')" "$source_recipe/PKGBUILD"
fi
docker run --rm -v "$source_recipe:/work" archlinux:base-devel bash -ec '
  pacman -Syu --noconfirm git go python
  useradd -m builder
  uid=$(stat -c %u /work/PKGBUILD)
  gid=$(stat -c %g /work/PKGBUILD)
  chown -R builder:builder /work
  cd /work
  runuser -u builder -- makepkg --nodeps --noconfirm
  runuser -u builder -- makepkg --printsrcinfo > .SRCINFO
  chown -R "$uid:$gid" /work
'
