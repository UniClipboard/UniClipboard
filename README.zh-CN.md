<div align="center">

<img src="app/desktop/internal/appicons/unic-logo.svg" alt="Unic" width="112" height="112" />

# 让每一次复制更有用

<p>
  <strong>Unic</strong> 是一款原生、本地优先的剪贴板管理与跨设备同步工具，覆盖 Windows、macOS、Linux、iOS、Android 与终端命令行。<br />
  集本地历史搜索、快捷面板、智能预览、插件扩展与端到端直连同步于一体。开箱即用，免登录。<br />
  追踪复制的来路和去向，看清 Unic 进程与插件的资源消耗。
</p>

<p>
  <a href="https://uniclipboard.app"><img alt="官网" src="https://img.shields.io/badge/Website-0891B2?style=for-the-badge" /></a>
  <a href="https://docs.uniclipboard.app/zh"><img alt="文档" src="https://img.shields.io/badge/Docs-4F46E5?style=for-the-badge&logo=readthedocs&logoColor=white" /></a>
  <a href="#community"><img alt="微信群" src="https://img.shields.io/badge/WeChat-07C160?style=for-the-badge&logo=wechat&logoColor=white" /></a>
  <a href="#community"><img alt="QQ 群" src="https://img.shields.io/badge/QQ-1688D8?style=for-the-badge&logo=qq&logoColor=white" /></a>
  <a href="https://t.me/uniclipboard"><img alt="Telegram 群组" src="https://img.shields.io/badge/Telegram-26A5E4?style=for-the-badge&logo=telegram&logoColor=white" /></a>
</p>

<p>
  <a href="https://github.com/UniClipboard/UniClipboard/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/UniClipboard/UniClipboard?style=flat-square&color=E5B650&logo=github&label=Stars" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="GitHub Releases 下载次数" src="https://img.shields.io/github/downloads/UniClipboard/UniClipboard/total?style=flat-square&logo=github" /></a>
  <a href="LICENSE"><img alt="GPL-3.0 许可证" src="https://img.shields.io/badge/License-GPL--3.0-22c55e?style=flat-square" /></a>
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
    <a href="README.md">English</a> | <strong>简体中文</strong> | <a href="README.zh-TW.md">繁體中文</a> | <a href="README.ja.md">日本語</a> | <a href="README.pt-BR.md">Português (Brasil)</a> | <a href="README.ru.md">Русский</a> | <a href="README.tr.md">Türkçe</a>
  </small>
</p>

![Unic 跨设备界面展示（桌面、平板与手机）](docs/assets/product-overview.png)

</div>

---

## 为什么选择 Unic

- **横跨 6 端，全平台覆盖**：完整覆盖 Windows、macOS、Linux、iOS、Android 与 CLI，从桌面、手机到终端与无头服务器，一套工具打通所有常用设备。
- **单机好用，多机无缝**：单机自带历史搜索、快捷面板、自动分类与链接预览；连上更多设备即可在全平台同步文字、图片、文件与文件夹。
- **真正原生，不套壳 Electron**：Go 核心 + 原生桌面界面，主窗口关闭即退出，后台服务 `unicd` 可在无界面环境独立运行。
- **免登录使用**：无需登录即可使用本地历史和已配对设备之间的端到端加密直连同步。剪贴板历史只保存在你的设备上。你可以选择登录 Unic Cloud，启用官方混合中转，让离线设备重新上线后也能收到内容。官方中转通过账号验证防止滥用。在线或离线接收场景都可能使用中转；使用中转时，服务会暂存端到端加密内容。
- **不止复制粘贴，还可按需扩展**：内置 Action 与 Go / Lua 插件，搭配 CLI（`unic`）覆盖终端、SSH 与免配对 6 位码传输。

<a id="features"></a>

## 功能

<table>
  <tr>
    <td>⚡ <strong>快捷面板</strong></td>
    <td>在任何应用里按 <code>⌘ ⌃ V</code>（Windows / Linux 上是 <code>Ctrl Alt V</code>）呼出历史搜索，按 <code>Enter</code> 直接粘贴，或按 <code>Shift+Enter</code> 以纯文本粘贴。</td>
  </tr>
  <tr>
    <td>🔍 <strong>快速查找</strong></td>
    <td>输入关键词，或用 <code>#标签</code>、<code>@设备</code>、<code>/类型</code> 与收藏筛选。几个月前复制的内容也能找回，链接还支持按网页标题与简介检索。</td>
  </tr>
  <tr>
    <td>🏷️ <strong>自动分类与智能预览</strong></td>
    <td>自动给链接、颜色值、版本号、UUID、IP 地址等内容打标签（支持自定义正则规则），并为复制的链接自动生成预览卡片。邮箱地址打标签需安装并启用<a href="plugins/examples/texttools/README.md">可选的 Text Tools 插件</a>。</td>
  </tr>
  <tr>
    <td>🔄 <strong>跨设备同步与文件夹</strong></td>
    <td>在已配对设备间同步文字、富文本、图片、文件和完整保留目录结构的文件夹，可同步给所有设备或指定单台设备。</td>
  </tr>
  <tr>
    <td>📮 <strong>不配对也能传</strong></td>
    <td>运行 <code>unic send "内容"</code> 会输出传输链接。取件码可用时，也会输出 6 位取件码。接收方可以用其中一种方式接收，不会留下设备记录。</td>
  </tr>
  <tr>
    <td>🧩 <strong>Action 与插件扩展</strong></td>
    <td>运行不修改原条目的 Action（文本转换、去除格式、将图片或文件转为分享链接），并可在设置中一键安装 Go 或 Lua 插件。</td>
  </tr>
  <tr>
    <td>🧭 <strong>审计日志：每一次复制都有迹可循</strong></td>
    <td>在本机时间线中查看已记录的来源、处理步骤、插件、去向与结果。无法确认的结果和采集缺口会明确标出。审计日志不保存剪贴板内容。</td>
  </tr>
  <tr>
    <td>📊 <strong>性能统计：进程与插件的消耗看得见</strong></td>
    <td>查看受监测的 Unic 进程和独立插件进程的当前及历史 CPU、内存用量。Lua 与内置插件展示活动耗时。按运行类型和时间范围筛选，找出资源消耗来自哪里。</td>
  </tr>
  <tr>
    <td>⌨️ <strong>命令行</strong></td>
    <td>用 <code>unic</code> 在终端、SSH 和脚本中发送、接收、执行 Action 与筛选历史列表。</td>
  </tr>
  <tr>
    <td>🌍 <strong>多语言与主题</strong></td>
    <td>桌面端界面语言：简体中文、English、日本語、Português、Русский、Deutsch，支持浅色和深色模式。</td>
  </tr>
</table>

<a id="quick-start"></a>

## 三步开始

**1. 下载并安装**

- **桌面端**：从 [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases) 下载 Windows（`.exe`/`.zip`）、macOS（`.dmg`）或 Linux（`.deb`/`.rpm`/`.AppImage`）安装包。
- **iOS**：通过 [TestFlight](https://testflight.apple.com/join/nyNQ8dQe) 加入公开 Beta 测试。
- **Android**：从 [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases) 下载 APK。64 位 ARM 系统选择 `arm64-v8a`，32 位 ARM 系统选择 `armeabi-v7a`，64 位 x86 系统选择 `x86_64`。要求 Android 10（API 29）或更新版本。
  - [申请参加 Unic 的 Google Play 内测](https://docs.google.com/forms/d/e/1FAIpQLSfGJFrCWhScYAKbWqHHNG3_D6HvCf3Nf96vrYI5odf_7mdjKg/viewform)。请填写你在 Google Play 使用的 Google 账号邮箱。 (`arm64-v8a`, `x86_64`)
- **仅命令行**：运行 `npm install -g @uniclipboard/cli`、`brew install uniclipboard/tap/uniclipboard` 或 `nix profile install github:UniClipboard/UniClipboard#unic`。

| 平台 | 包管理器 | 安装命令 |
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

**2. 立即开始使用**

照常复制内容，在任意应用中按 `⌘ ⌃ V`（Windows / Linux 上按 `Ctrl Alt V`）呼出快捷面板，搜索历史并直接粘贴。

**3. 连接第二台设备（可选）**

在第一台设备上打开 **设备 → 添加设备**，记下 6 位配对码，然后在第二台设备上输入。两台设备显示的指纹一致后，在两边分别点击 **接受**，此后复制的内容就会自动同步。

<a id="cli"></a>

## 命令行

```sh
unic send --to all "Hello"        # 发送给所有设备
unic send --to all -f ./photos    # 发送文件或文件夹
unic send "临时内容"               # 无需配对，输出传输链接，并在可用时输出取件码
unic recv 482913                  # 用取件码接收
unic history list                 # 查看历史
```

完整命令见 [命令行文档](app/service/README.md)。

## 隐私

- 设备之间端到端加密传输，剪贴板历史保留在你的设备上。使用 Hybrid Relay 时，中转服务及其对象存储会暂存端到端加密的传输内容。在线和离线接收场景都可能使用中转，内容按消费确认、取消或到期规则清理。
- 新设备必须由你核对指纹并手动批准。设备移除后会立即失去访问权限。
- 剪贴板内容、文件路径和设备地址不会写入日志。
- 匿名诊断数据不包含剪贴板内容和设备身份。可以在 **设置 → 诊断与隐私** 中随时关闭。

如果发现安全问题，请按 [SECURITY.md](SECURITY.md) 私下报告。

## 从 Unic v1 升级

v2 可以导入 v1 的全部历史记录，包括文字、图片、文件和标签。首次打开 v2 时，按照引导操作即可。也可以稍后在 **设置 › 存储 › 从 v1 迁移** 中导入。

v2 设备不能和 v1 设备同步，所以请把所有设备都升级到 v2，然后重新配对。v1 的代码保留在 [`v1` 分支](https://github.com/UniClipboard/UniClipboard/tree/v1)。

<a id="community"></a>

## 社区交流

欢迎加入 Unic 社区，与其他用户和开发者交流使用心得、提出建议或反馈问题：

- <img src="docs/assets/community/qq.svg" alt="" width="18" /> QQ 群：`1080860954`
- <img src="docs/assets/community/wechat.svg" alt="" width="18" /> 微信群：扫描下方二维码添加好友，拉你进交流群
- <img src="docs/assets/community/telegram.svg" alt="" width="18" /> [Telegram 群组 (@uniclipboard)](https://t.me/uniclipboard)

<table>
  <tr>
    <td align="center"><strong><img src="docs/assets/community/qq.svg" alt="" width="18" /> QQ 群</strong></td>
    <td align="center"><strong><img src="docs/assets/community/wechat.svg" alt="" width="18" /> 微信群</strong></td>
    <td align="center"><strong><img src="docs/assets/community/telegram.svg" alt="" width="18" /> Telegram 群组</strong></td>
  </tr>
  <tr>
    <td align="center"><img src="docs/assets/community/qq-qr.png" alt="Unic QQ 群二维码" width="240" /></td>
    <td align="center"><img src="docs/assets/community/wechat-qr.png" alt="Unic 微信二维码" width="240" /></td>
    <td align="center"><a href="https://t.me/uniclipboard"><img src="docs/assets/community/telegram-qr.jpg" alt="Unic Telegram 群组二维码" width="240" /></a></td>
  </tr>
</table>

<a id="sponsors"></a>

## 赞助者

<p align="center">
  <a href="https://www.uniclipboard.app/sponsor" target="_blank" rel="noopener noreferrer">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=dark" />
      <source media="(prefers-color-scheme: light)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=light" />
      <img alt="Unic 赞助者" src="https://www.uniclipboard.app/api/sponsors.svg?theme=light" width="820" />
    </picture>
  </a>
</p>

## 贡献者

感谢每一位为 Unic 做出贡献的朋友！

### v2

<p align="center">
  <a href="https://github.com/UniClipboard/UniClipboard/graphs/contributors">
    <img src="https://contrib.rocks/image?repo=UniClipboard/UniClipboard" alt="贡献者" />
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

## 参与开发

```sh
make build            # dist/
go test -race ./...
```

开始之前，请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 和 [架构文档](docs/architecture/README.md)。编写插件请参考 [插件开发指南](plugins/README.md)。

## Star 趋势

<a href="https://star-history.com/#UniClipboard/UniClipboard&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=UniClipboard/UniClipboard&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=UniClipboard/UniClipboard&type=Date" />
    <img alt="GitHub 星标趋势图" src="https://api.star-history.com/svg?repos=UniClipboard/UniClipboard&type=Date" />
  </picture>
</a>

## 许可证

[GPL-3.0](LICENSE)
