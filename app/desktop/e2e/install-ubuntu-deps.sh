#!/usr/bin/env bash
# Install display and recording dependencies on GitHub's Ubuntu 24.04 runners.
set -euo pipefail

ubuntu_sources=/etc/apt/sources.list.d/ubuntu.sources
case "${1:-desktop}" in
  desktop) packages=(ffmpeg xvfb xauth dbus-x11 libgtk-4-1 libxext6 fonts-noto-cjk) ;;
  fonts) packages=(fonts-noto-cjk) ;;
  *) echo "Unknown Ubuntu dependency profile" >&2; exit 2 ;;
esac
installed() {
  local package
  for package in "${packages[@]}"; do
    [[ $(dpkg-query -W -f='${Status}' "$package" 2>/dev/null) == 'install ok installed' ]] || return 1
  done
}
if installed; then exit 0; fi
if [[ -n ${PACKAGE_DIR:-} ]]; then
  mkdir -p "$PACKAGE_DIR"
  # A fresh hosted image has no matching apt indices. Install the complete
  # download from the same image directly, then verify the requested profile.
  if [[ -f "$PACKAGE_DIR/SHA256SUMS" ]] &&
      (cd "$PACKAGE_DIR" && sha256sum -- *.deb | cmp -s - SHA256SUMS) &&
      sudo dpkg --install "$PACKAGE_DIR"/*.deb && installed; then
    echo "Restored Ubuntu dependencies offline"
    exit 0
  fi
fi
archives=$(mktemp -d)
trap 'sudo rm -rf "$archives"' EXIT
for mirror in https://azure.archive.ubuntu.com/ubuntu https://archive.ubuntu.com/ubuntu; do
  echo "Downloading Desktop E2E dependencies from $mirror"
  sudo sed -i -E "s@^URIs:.*@URIs: $mirror@" "$ubuntu_sources"
  # Bound network work per mirror so a stalled download cannot prevent failover.
  if sudo timeout --kill-after=5s 110s bash -ec '
    ubuntu_sources=$1
    archives=$2
    shift 2
    # Runner-provided third-party sources can fail independently of the Ubuntu mirror.
    apt_options=(
      -o "Dir::Cache::archives=$archives"
      -o "Dir::Etc::sourcelist=$ubuntu_sources" -o Dir::Etc::sourceparts=-
      -o Acquire::Retries=0 -o Acquire::http::Timeout=12 -o Acquire::https::Timeout=12
    )
    apt-get "${apt_options[@]}" -o APT::Update::Error-Mode=any update
    apt-get "${apt_options[@]}" install -y --download-only --no-install-recommends "$@"
  ' apt-download "$ubuntu_sources" "$archives" "${packages[@]}"; then
    if [[ -n ${PACKAGE_DIR:-} ]] && compgen -G "$archives/*.deb" >/dev/null; then
      cp "$archives"/*.deb "$PACKAGE_DIR/"
      (cd "$PACKAGE_DIR" && sha256sum -- *.deb >SHA256SUMS)
    fi
    sudo apt-get -o "Dir::Cache::archives=$archives" -o "Dir::Etc::sourcelist=$ubuntu_sources" -o Dir::Etc::sourceparts=- \
      install -y --no-download --no-install-recommends "${packages[@]}"
    installed
    exit 0
  fi
  echo "::warning::Could not download Desktop E2E dependencies from $mirror"
done
exit 1
