#!/usr/bin/env bash
set -euo pipefail

# The font is in Ubuntu's archive. Ignore unrelated runner-provided sources.
apt_sources=(
  -o Dir::Etc::sourcelist=/etc/apt/sources.list.d/ubuntu.sources
  -o Dir::Etc::sourceparts=-
)
sudo apt-get "${apt_sources[@]}" update
sudo apt-get "${apt_sources[@]}" install -y --no-install-recommends fonts-noto-cjk
fc-cache -f
