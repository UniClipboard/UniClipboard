<div align="center">

<img src="app/desktop/internal/appicons/unic-logo.svg" alt="Unic" width="112" height="112" />

# Make every copy more useful.

<p>
  <strong>Unic</strong> is a native, local-first clipboard workspace and cross-device sync tool for Windows, macOS, Linux, iOS, Android, and the terminal.<br />
  Fast history search, Quick Panel, smart previews, plugins, and encrypted P2P sync. Ready to use without signing in.<br />
  Trace where copies go and see what Unic's processes and plugins use.
</p>

<p>
  <a href="https://uniclipboard.app"><img alt="Website" src="https://img.shields.io/badge/Website-0891B2?style=for-the-badge" /></a>
  <a href="https://docs.uniclipboard.app"><img alt="Docs" src="https://img.shields.io/badge/Docs-4F46E5?style=for-the-badge&logo=readthedocs&logoColor=white" /></a>
  <a href="#community"><img alt="WeChat Group" src="https://img.shields.io/badge/WeChat-07C160?style=for-the-badge&logo=wechat&logoColor=white" /></a>
  <a href="#community"><img alt="QQ Group" src="https://img.shields.io/badge/QQ-1688D8?style=for-the-badge&logo=qq&logoColor=white" /></a>
  <a href="https://t.me/uniclipboard"><img alt="Telegram Group" src="https://img.shields.io/badge/Telegram-26A5E4?style=for-the-badge&logo=telegram&logoColor=white" /></a>
</p>

<p>
  <a href="https://github.com/UniClipboard/UniClipboard/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/UniClipboard/UniClipboard?style=flat-square&color=E5B650&logo=github&label=Stars" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="GitHub release downloads" src="https://img.shields.io/github/downloads/UniClipboard/UniClipboard/total?style=flat-square&logo=github" /></a>
  <a href="LICENSE"><img alt="GPL-3.0 License" src="https://img.shields.io/badge/License-GPL--3.0-22c55e?style=flat-square" /></a>
  <a href="https://awesomemygo.dev/apps/uniclipboard"><img alt="Listed on Awesome MyGo" src="https://awesomemygo.dev/badge.svg" /></a>
</p>

<p>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="Windows" src="https://img.shields.io/badge/Windows-1f2937?style=flat-square&logo=data:image/svg+xml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHZpZXdCb3g9IjAgMCAxNiAxNiIgZmlsbD0iIzM4YmRmOCI+PHBhdGggZD0iTTAgMGg3LjR2Ny40SDB6bTguNiAwSDE2djcuNEg4LjZ6TTAgOC42aDcuNFYxNkgwem04LjYgMEgxNlYxNkg4LjZ6Ii8+PC9zdmc+" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="macOS" src="https://img.shields.io/badge/macOS-1f2937?style=flat-square&logo=apple&logoColor=white" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="Linux" src="https://img.shields.io/badge/Linux-1f2937?style=flat-square&logo=linux&logoColor=facc15" /></a>
  <a href="https://testflight.apple.com/join/nyNQ8dQe"><img alt="iOS Beta" src="https://img.shields.io/badge/iOS-Beta-2563eb?style=flat-square&logo=apple&logoColor=white&labelColor=1f2937" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="Android" src="https://img.shields.io/badge/Android-1f2937?style=flat-square&logo=android&logoColor=3ddc84" /></a>
  <a href="#cli"><img alt="CLI" src="https://img.shields.io/badge/CLI-1f2937?style=flat-square&logo=gnubash&logoColor=white" /></a>
</p>

<p>
  <small>
    <strong>English</strong> | <a href="README.zh-CN.md">简体中文</a> | <a href="README.zh-TW.md">繁體中文</a> | <a href="README.ja.md">日本語</a> | <a href="README.pt-BR.md">Português (Brasil)</a> | <a href="README.ru.md">Русский</a> | <a href="README.tr.md">Türkçe</a>
  </small>
</p>

![Unic across desktop, tablet, and phone](docs/assets/product-overview.png)

</div>

---

## Why Unic

- **Across 6 platforms, all covered**: Covers Windows, macOS, Linux, iOS, Android, and CLI — connecting your desktops, phones, terminals, and headless servers with one tool.
- **Great on one machine, seamless across all**: Local history search, Quick Panel, auto-tags, and link previews out of the box — plus cross-platform sync for text, images, files, and folders when you add more devices.
- **Truly native, no Electron**: Built with a Go core and native desktop UI. Closing the main window exits its process, and `unicd` also runs standalone on headless machines.
- **No sign-in required**: Use local history and end-to-end encrypted sync between paired devices without signing in. Clipboard history stays on your devices. You can sign in to Unic Cloud to enable official Hybrid Relay for offline delivery. The official relay uses account authentication to prevent abuse. When Hybrid Relay is used for online or offline delivery, it temporarily stores end-to-end encrypted content.
- **Extensible beyond copy-paste**: Built-in Actions, one-click Go & Lua plugins, and a full CLI (`unic`) for terminals, SSH, scripts, and no-pairing 6-digit transfers.

<a id="features"></a>

## Features

<table>
  <tr>
    <td>⚡ <strong>Quick Panel</strong></td>
    <td>Press <code>⌘ ⌃ V</code> (<code>Ctrl Alt V</code> on Windows / Linux) in any app to search history, press <code>Enter</code> to paste, or <code>Shift+Enter</code> for plain text.</td>
  </tr>
  <tr>
    <td>🔍 <strong>Instant local search</strong></td>
    <td>Search by keyword or filter with <code>#tag</code>, <code>@device</code>, <code>/type</code>, and favorites. Find what you copied months ago — including links matched by webpage title or description.</td>
  </tr>
  <tr>
    <td>🏷️ <strong>Auto-tagging &amp; smart previews</strong></td>
    <td>Links, colors, version numbers, UUIDs, and IP addresses are tagged automatically (plus custom regex rules), and copied links render rich preview cards. Email tagging requires installing and enabling the <a href="plugins/examples/texttools/README.md">optional Text Tools plugin</a>.</td>
  </tr>
  <tr>
    <td>🔄 <strong>Cross-device sync &amp; folders</strong></td>
    <td>Sync text, rich text, images, files, and whole folders with directory structure intact — to every paired device or just one.</td>
  </tr>
  <tr>
    <td>📮 <strong>Send without pairing</strong></td>
    <td><code>unic send "text"</code> prints a transfer link and a 6-digit pickup code when available. The receiver can use either. No device record is kept.</td>
  </tr>
  <tr>
    <td>🧩 <strong>Actions &amp; plugins</strong></td>
    <td>Run non-destructive Actions (transform text, strip styling, turn images or files into share links) and install Go or Lua plugins in one click from Settings.</td>
  </tr>
  <tr>
    <td>🧭 <strong>Audit Log: every copy has a trail</strong></td>
    <td>See the recorded source, processing steps, plugins, destination, and outcome of a copy in one local timeline. Unknown outcomes and collection gaps are shown clearly. Clipboard content is never stored in the audit log.</td>
  </tr>
  <tr>
    <td>📊 <strong>Performance: see where resources go</strong></td>
    <td>See current and historical CPU and memory usage for tracked Unic processes and independent plugin processes. See activity time for Lua and built-in plugins. Filter by runtime and time range to find where resources are used.</td>
  </tr>
  <tr>
    <td>⌨️ <strong>Command line</strong></td>
    <td>Use <code>unic</code> to send, receive, run Actions, and filter history from a terminal, over SSH, or in scripts.</td>
  </tr>
  <tr>
    <td>🌍 <strong>Languages &amp; themes</strong></td>
    <td>Desktop UI: English, 简体中文, 日本語, Português, Русский, Deutsch. Light and dark themes.</td>
  </tr>
</table>

<a id="quick-start"></a>

## Get started in 3 steps

**1. Download and install**

- **Desktop**: Download the installer for Windows (`.exe`/`.zip`), macOS (`.dmg`), or Linux (`.deb`/`.rpm`/`.AppImage`) from [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases).
- **iOS**: Join the public beta via [TestFlight](https://testflight.apple.com/join/nyNQ8dQe).
- **Android**: Download the APK for your Android system from [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases). Use `arm64-v8a` for 64-bit ARM, `armeabi-v7a` for 32-bit ARM, or `x86_64` for 64-bit x86. Requires Android 10 (API 29) or newer.
  - [Apply to test Unic on Google Play](https://docs.google.com/forms/d/e/1FAIpQLSfGJFrCWhScYAKbWqHHNG3_D6HvCf3Nf96vrYI5odf_7mdjKg/viewform) with the email address you use for Google Play. (`arm64-v8a`, `x86_64`)
- **CLI only**: Run `npm install -g @uniclipboard/cli`, `brew install uniclipboard/tap/uniclipboard`, or `nix profile install github:UniClipboard/UniClipboard#unic`.

| Platform | Package manager | Install |
|---|---|---|
| macOS | [![Homebrew](https://img.shields.io/homebrew/cask/v/uniclipboard?style=flat-square&logo=homebrew&logoColor=white&label=Homebrew&color=FBB040)](https://formulae.brew.sh/cask/uniclipboard) | `brew install --cask uniclipboard` |
| Windows | [![WinGet](https://img.shields.io/winget/v/UniClipboard.UniClipboard?style=flat-square&label=WinGet&color=0078D4)](https://github.com/microsoft/winget-pkgs/tree/master/manifests/u/UniClipboard/UniClipboard) | `winget install UniClipboard.UniClipboard` |
| Windows | [![Scoop](https://img.shields.io/scoop/v/uniclipboard?bucket=extras&style=flat-square&label=Scoop&color=2563eb)](https://github.com/ScoopInstaller/Extras/blob/master/bucket/uniclipboard.json) | `scoop bucket add extras && scoop install uniclipboard` |
| Windows | [![Chocolatey](https://img.shields.io/chocolatey/v/uniclipboard?style=flat-square&logo=chocolatey&logoColor=white&label=Chocolatey&color=80B5E3)](https://community.chocolatey.org/packages/uniclipboard) | `choco install uniclipboard` |
| Linux | [![Snap](https://img.shields.io/badge/Snap-uniclipboard-82BEA0?style=flat-square&logo=snapcraft&logoColor=white)](https://snapcraft.io/uniclipboard) | `sudo snap install uniclipboard` |
| Arch Linux | [![AUR](https://img.shields.io/aur/version/uniclipboard-official-bin?style=flat-square&logo=archlinux&logoColor=white&label=AUR&color=1793D1)](https://aur.archlinux.org/packages/uniclipboard-official-bin) | `yay -S uniclipboard-official-bin` |
| Fedora / RHEL | [![COPR](https://img.shields.io/badge/COPR-mkdir700%2Funiclipboard-51A2DA?style=flat-square&logo=fedora&logoColor=white)](https://copr.fedorainfracloud.org/coprs/mkdir700/uniclipboard/) | `sudo dnf copr enable mkdir700/uniclipboard && sudo dnf install uniclipboard` |
| Nix / NixOS | [![Nix Flake](https://img.shields.io/badge/Nix-Flake-5277C3?style=flat-square&logo=nixos&logoColor=white)](nix/README.md) | `nix profile install github:UniClipboard/UniClipboard` |
| CLI | [![npm](https://img.shields.io/npm/v/%40uniclipboard%2Fcli?style=flat-square&logo=npm&logoColor=white&label=npm&color=CB3837)](https://www.npmjs.com/package/@uniclipboard/cli) | `npm install -g @uniclipboard/cli` |
| CLI | [![Homebrew Tap](https://img.shields.io/badge/Homebrew%20Tap-CLI-FBB040?style=flat-square&logo=homebrew&logoColor=white)](https://github.com/UniClipboard/homebrew-tap) | `brew install uniclipboard/tap/uniclipboard` |

**2. Use it right away**

Copy as usual, then press `⌘ ⌃ V` (`Ctrl Alt V` on Windows / Linux) in any app to open the Quick Panel, search your history, and paste.

**3. Connect a second device (optional)**

On the first device, open **Devices → Add device** and note the 6-digit code. Enter it on the second device. When both devices show the same fingerprint, click **Accept** on each — everything you copy now syncs automatically.

<a id="cli"></a>

## Command line

```sh
unic send --to all "Hello"        # send to all devices
unic send --to all -f ./photos    # send files or a folder
unic send "temporary"             # no pairing: get a transfer link and, when available, a pickup code
unic recv 482913                  # receive with a code
unic history list                 # browse history
```

See the [CLI guide](app/service/README.md) for all commands.

## Privacy

- Content is end-to-end encrypted between devices, and clipboard history stays on your devices. When Hybrid Relay is used, the relay service and its object storage temporarily store end-to-end encrypted transfer content. Relay may be used for both online and offline recipients; content is cleaned up on consumption acknowledgement, cancellation or expiry.
- You verify a fingerprint and approve every new device. A removed device loses access immediately.
- Clipboard content, file paths and device addresses never go into logs.
- Anonymous diagnostics contain no clipboard content or device identity. Turn them off anytime in **Settings → Diagnostics & Privacy**.

Report security issues privately as described in [SECURITY.md](SECURITY.md).

## Upgrading from Unic v1

v2 imports your full v1 history: text, images, files and tags. Follow the prompt the first time you open v2, or import later from **Settings › Storage › Migrate from v1**.

v2 devices cannot sync with v1 devices. Upgrade every device to v2 and pair them again. The v1 code lives on the [`v1` branch](https://github.com/UniClipboard/UniClipboard/tree/v1).

<a id="community"></a>

## Community

Join the Unic community to share feedback, ask questions, report issues, and chat with other users and developers:

- <img src="docs/assets/community/qq.svg" alt="" width="18" /> QQ Group: `1080860954`
- <img src="docs/assets/community/wechat.svg" alt="" width="18" /> WeChat: scan the QR code below to add the maintainer and join the WeChat group
- <img src="docs/assets/community/telegram.svg" alt="" width="18" /> [Telegram (@uniclipboard)](https://t.me/uniclipboard)

<table>
  <tr>
    <td align="center"><strong><img src="docs/assets/community/qq.svg" alt="" width="18" /> QQ Group</strong></td>
    <td align="center"><strong><img src="docs/assets/community/wechat.svg" alt="" width="18" /> WeChat Group</strong></td>
    <td align="center"><strong><img src="docs/assets/community/telegram.svg" alt="" width="18" /> Telegram</strong></td>
  </tr>
  <tr>
    <td align="center"><img src="docs/assets/community/qq-qr.png" alt="Unic QQ Group QR Code" width="240" /></td>
    <td align="center"><img src="docs/assets/community/wechat-qr.png" alt="Unic WeChat QR Code" width="240" /></td>
    <td align="center"><a href="https://t.me/uniclipboard"><img src="docs/assets/community/telegram-qr.jpg" alt="Unic Telegram Group QR Code" width="240" /></a></td>
  </tr>
</table>

<a id="sponsors"></a>

## Contributing

```sh
make build            # dist/
go test -race ./...
```

Read [CONTRIBUTING.md](CONTRIBUTING.md) and the [architecture docs](docs/architecture/README.md) first. To write a plugin, see the [plugin guide](plugins/README.md).

## Sponsors

<p align="center">
  <a href="https://www.uniclipboard.app/sponsor" target="_blank" rel="noopener noreferrer">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=dark" />
      <source media="(prefers-color-scheme: light)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=light" />
      <img alt="Unic Sponsors" src="https://www.uniclipboard.app/api/sponsors.svg?theme=light" width="820" />
    </picture>
  </a>
</p>

## Contributors

Thank you to everyone who helps improve Unic!

### v2

<p align="center">
  <a href="https://github.com/UniClipboard/UniClipboard/graphs/contributors">
    <img src="https://contrib.rocks/image?repo=UniClipboard/UniClipboard" alt="Contributors" />
  </a>
</p>

### [v1](https://github.com/UniClipboard/UniClipboard/commits/v1/)

<p align="center">
  <a href="https://github.com/mkdir700"><img src="https://avatars.githubusercontent.com/u/56359329?s=96" width="48" height="48" alt="@mkdir700" title="@mkdir700" /></a>
  <a href="https://github.com/tars623"><img src="https://avatars.githubusercontent.com/u/337245497?s=96" width="48" height="48" alt="@tars623" title="@tars623" /></a>
  <a href="https://github.com/jimmy54"><img src="https://avatars.githubusercontent.com/u/1673958?s=96" width="48" height="48" alt="@jimmy54" title="@jimmy54" /></a>
  <a href="https://github.com/cwxsss"><img src="https://avatars.githubusercontent.com/u/15844340?s=96" width="48" height="48" alt="@cwxsss" title="@cwxsss" /></a>
  <a href="https://github.com/FLY2ED"><img src="https://avatars.githubusercontent.com/u/102470834?s=96" width="48" height="48" alt="@FLY2ED" title="@FLY2ED" /></a>
  <a href="https://github.com/kittizz"><img src="https://avatars.githubusercontent.com/u/62899732?s=96" width="48" height="48" alt="@kittizz" title="@kittizz" /></a>
  <a href="https://github.com/lixiaolong19890207"><img src="https://avatars.githubusercontent.com/u/31951207?s=96" width="48" height="48" alt="@lixiaolong19890207" title="@lixiaolong19890207" /></a>
  <a href="https://github.com/luojiyin1987"><img src="https://avatars.githubusercontent.com/u/6524977?s=96" width="48" height="48" alt="@luojiyin1987" title="@luojiyin1987" /></a>
  <a href="https://github.com/thanhtrung5763"><img src="https://avatars.githubusercontent.com/u/69342146?s=96" width="48" height="48" alt="@thanhtrung5763" title="@thanhtrung5763" /></a>
</p>

## Star Trends

<a href="https://star-history.com/#UniClipboard/UniClipboard&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=UniClipboard/UniClipboard&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=UniClipboard/UniClipboard&type=Date" />
    <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=UniClipboard/UniClipboard&type=Date" />
  </picture>
</a>

## License

[GPL-3.0](LICENSE)
