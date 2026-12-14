#!/usr/bin/env bash
# Install display and recording dependencies on GitHub's Ubuntu 24.04 runners.
set -euo pipefail

ubuntu_sources=/etc/apt/sources.list.d/ubuntu.sources
packages=(ffmpeg xvfb xauth dbus-x11 libgtk-4-1 libxext6 fonts-noto-cjk)
for mirror in https://azure.archive.ubuntu.com/ubuntu https://archive.ubuntu.com/ubuntu; do
  echo "Downloading Desktop E2E dependencies from $mirror"
  sudo sed -i -E "s@^URIs:.*@URIs: $mirror@" "$ubuntu_sources"
  # Bound network work per mirror so a stalled download cannot prevent failover.
  if sudo timeout --kill-after=5s 110s bash -ec '
    ubuntu_sources=$1
    shift
    # Runner-provided third-party sources can fail independently of the Ubuntu mirror.
    apt_options=(
      -o "Dir::Etc::sourcelist=$ubuntu_sources" -o Dir::Etc::sourceparts=-
      -o Acquire::Retries=0 -o Acquire::http::Timeout=12 -o Acquire::https::Timeout=12
    )
    apt-get "${apt_options[@]}" -o APT::Update::Error-Mode=any update
    apt-get "${apt_options[@]}" install -y --download-only --no-install-recommends "$@"
  ' apt-download "$ubuntu_sources" "${packages[@]}"; then
    sudo apt-get -o "Dir::Etc::sourcelist=$ubuntu_sources" -o Dir::Etc::sourceparts=- \
      install -y --no-download --no-install-recommends "${packages[@]}"
    exit 0
  fi
  echo "::warning::Could not download Desktop E2E dependencies from $mirror"
done
exit 1
