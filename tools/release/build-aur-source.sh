#!/usr/bin/env bash
set -euo pipefail
source_recipe="$PWD/dist/aur-build"
mkdir -p "$source_recipe"
[[ "$BUILD_SOURCE" =~ ^[0-9a-f]{40}$ ]]
sed "s/#branch=main')/#commit=$BUILD_SOURCE')/" "$1" > "$source_recipe/PKGBUILD"
grep -Fq "#commit=$BUILD_SOURCE')" "$source_recipe/PKGBUILD"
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

# makepkg writes the computed pkgver into the working recipe. Preserve that
# version and restore rolling source selection in both public metadata files.
if [[ "${ROLLING:-false}" == true ]]; then
  for file in "$source_recipe/PKGBUILD" "$source_recipe/.SRCINFO"; do
    grep -Fq "#commit=$BUILD_SOURCE" "$file"
    sed "s/#commit=$BUILD_SOURCE/#branch=main/" "$file" > "$file.rolling"
    mv "$file.rolling" "$file"
  done
fi
