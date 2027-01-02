<div align="center">

<img src="app/desktop/internal/appicons/unic-logo.svg" alt="Unic" width="112" height="112" />

# コピーをもっと便利に

<p>
  <strong>Unic</strong> は、Windows・macOS・Linux・iOS・Android・ターミナルに対応したネイティブかつローカルファーストのクリップボード管理＆クロスデバイス同期ツールです。<br />
  履歴検索、クイックパネル、スマートプレビュー、プラグイン拡張、エンドツーエンド暗号化 P2P 同期をひとつに —— アカウント不要、クラウド不要。
</p>

<p>
  <a href="https://uniclipboard.app"><img alt="公式サイト" src="https://img.shields.io/badge/Website-0891B2?style=for-the-badge" /></a>
  <a href="https://docs.uniclipboard.app"><img alt="ドキュメント" src="https://img.shields.io/badge/Docs-4F46E5?style=for-the-badge&logo=readthedocs&logoColor=white" /></a>
  <a href="#community"><img alt="WeChat グループ" src="https://img.shields.io/badge/WeChat-07C160?style=for-the-badge&logo=wechat&logoColor=white" /></a>
  <a href="#community"><img alt="QQ グループ" src="https://img.shields.io/badge/QQ-1688D8?style=for-the-badge&logo=qq&logoColor=white" /></a>
  <a href="https://t.me/uniclipboard"><img alt="Telegram グループ" src="https://img.shields.io/badge/Telegram-26A5E4?style=for-the-badge&logo=telegram&logoColor=white" /></a>
</p>

<p>
  <a href="https://github.com/UniClipboard/UniClipboard/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/UniClipboard/UniClipboard?style=flat-square&color=E5B650&logo=github&label=Stars" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="GitHub リリースのダウンロード数" src="https://img.shields.io/github/downloads/UniClipboard/UniClipboard/total?style=flat-square&logo=github" /></a>
  <a href="LICENSE"><img alt="GPL-3.0 ライセンス" src="https://img.shields.io/badge/License-GPL--3.0-22c55e?style=flat-square" /></a>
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
    <a href="README.md">English</a> | <a href="README.zh-CN.md">简体中文</a> | <a href="README.zh-TW.md">繁體中文</a> | <strong>日本語</strong> | <a href="README.pt-BR.md">Português (Brasil)</a> | <a href="README.ru.md">Русский</a> | <a href="README.tr.md">Türkçe</a>
  </small>
</p>

![デスクトップ・タブレット・スマートフォンでの Unic](docs/assets/product-overview.png)

</div>

---

## Unic を選ぶ理由

- **6 プラットフォームを完全カバー**：Windows、macOS、Linux、iOS、Android、そして CLI まで幅広く対応。デスクトップからスマートフォン、ターミナルやヘッドレスサーバーまで 1 つのツールでつながります。
- **1 台でも便利、複数台ならシームレス**：履歴検索、クイックパネル、自動タグ、リンクプレビューを単体で備え、端末を追加すれば全プラットフォームでテキスト・画像・ファイル・フォルダを同期できます。
- **Electron を使わないネイティブ設計**：Go コア＋ネイティブ UI。メインウィンドウは閉じると終了し、`unicd` はヘッドレス環境でも単体動作します。
- **アカウント不要・クラウド不要**：フィンガープリント確認後に端末同士がエンドツーエンド暗号化で直結。削除した端末は即座に遮断され、履歴は自分の端末だけに残ります。
- **コピー＆ペーストを超えて拡張**：Action、Go / Lua プラグイン、さらにターミナル・SSH・ペアリング不要の 6 桁コード転送に使える CLI（`unic`）を搭載。

<a id="features"></a>

## 機能

<table>
  <tr>
    <td>⚡ <strong>クイックパネル</strong></td>
    <td>どのアプリでも <code>⌘ ⌃ V</code>（Windows / Linux は <code>Ctrl Alt V</code>）で履歴を検索し、<code>Enter</code> で直接貼り付け、<code>Shift+Enter</code> でプレーンテキストとして貼り付け。</td>
  </tr>
  <tr>
    <td>🔍 <strong>すぐ見つかるローカル検索</strong></td>
    <td>キーワード入力、または <code>#タグ</code>・<code>@デバイス</code>・<code>/種類</code>・お気に入りで絞り込み。数か月前のコピーや、リンクのページタイトル・説明文からも見つかります。</td>
  </tr>
  <tr>
    <td>🏷️ <strong>自動タグ付け＆スマートプレビュー</strong></td>
    <td>リンク、カラーコード、バージョン番号、UUID、IP アドレスを自動でタグ付け（正規表現の独自ルールも追加可能）。コピーしたリンクはプレビューカードで表示されます。メールアドレスのタグ付けには、<a href="plugins/examples/texttools/README.md">オプションの Text Tools プラグイン</a>をインストールして有効にしてください。</td>
  </tr>
  <tr>
    <td>🔄 <strong>クロスデバイス同期＆フォルダ転送</strong></td>
    <td>テキスト、リッチテキスト、画像、ファイル、構造を保ったフォルダごと、ペアリング済みの全デバイスまたは特定の 1 台へ同期。</td>
  </tr>
  <tr>
    <td>📮 <strong>ペアリングなしで送信</strong></td>
    <td><code>unic send "テキスト"</code> は転送リンクを表示します。利用できる場合は 6 桁の受け取りコードも表示。どちらでも受け取れ、デバイス記録は残りません。</td>
  </tr>
  <tr>
    <td>🧩 <strong>Action とプラグイン</strong></td>
    <td>元の項目を変えない Action（テキスト変換、書式除去、画像やファイルの共有リンク化）を実行でき、設定から Go / Lua プラグインをワンクリックで追加できます。</td>
  </tr>
  <tr>
    <td>⌨️ <strong>コマンドライン</strong></td>
    <td><code>unic</code> でターミナル、SSH、スクリプトから送受信、Action の実行、履歴一覧の絞り込みができます。</td>
  </tr>
  <tr>
    <td>🌍 <strong>多言語＆テーマ</strong></td>
    <td>デスクトップの表示言語：English、简体中文、日本語、Português、Русский、Deutsch。ライト／ダークテーマ対応。</td>
  </tr>
</table>

<a id="quick-start"></a>

## 3 ステップで開始

**1. ダウンロードしてインストール**

- **デスクトップ**：[GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases) から Windows（`.exe`/`.zip`）、macOS（`.dmg`）、Linux（`.deb`/`.rpm`/`.AppImage`）向けインストーラーをダウンロードします。
- **iOS**：[TestFlight](https://testflight.apple.com/join/nyNQ8dQe) からパブリックベータに参加できます。
- **Android**：[GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases) から APK をダウンロードしてください。64 ビット ARM 版には `arm64-v8a`、32 ビット ARM 版には `armeabi-v7a`、64 ビット x86 版には `x86_64` を使用してください。Android 10（API 29）以降が必要です。
  - [Google Play で Unic のベータテストに申し込む](https://docs.google.com/forms/d/e/1FAIpQLSfGJFrCWhScYAKbWqHHNG3_D6HvCf3Nf96vrYI5odf_7mdjKg/viewform)。Google Play で使用しているメールアドレスを入力してください。 (`arm64-v8a`, `x86_64`)
- **CLI のみ**：`npm install -g @uniclipboard/cli`、`brew install uniclipboard/tap/uniclipboard`、または `nix profile install github:UniClipboard/UniClipboard#unic` を実行します。

| プラットフォーム | パッケージマネージャー | インストール |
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

**2. そのまま使い始める**

普段どおりコピーして、どのアプリからでも `⌘ ⌃ V`（Windows / Linux は `Ctrl Alt V`）でクイックパネルを開き、履歴を検索して貼り付けられます。

**3. 2 台目のデバイスを接続（任意）**

1 台目で **デバイス → デバイスを追加** を開き、6 桁のコードを控えて 2 台目に入力します。両方に同じフィンガープリントが表示されたら、それぞれで **承認** をクリックすると自動同期が始まります。

<a id="cli"></a>

## コマンドライン

```sh
unic send --to all "Hello"        # 全デバイスへ送信
unic send --to all -f ./photos    # ファイルやフォルダを送信
unic send "一時的な内容"            # ペアリング不要：転送リンクと、利用可能な場合は受け取りコードを表示
unic recv 482913                  # コードで受信
unic history list                 # 履歴を表示
```

すべてのコマンドは [CLI ガイド](app/service/README.md) を参照してください。

## プライバシー

- デバイス間はエンドツーエンドで暗号化され、クリップボード履歴はデバイス上に保存されます。Hybrid Relay を使う場合、中継サービスとそのオブジェクトストレージは、エンドツーエンドで暗号化された転送内容を一時保存します。受信デバイスがオンラインでもオフラインでも中継を使うことがあり、内容は受信確認、キャンセル、または有効期限切れに応じて削除されます。
- 新しいデバイスはすべて、フィンガープリントを確認して承認する必要があります。削除したデバイスは即座にアクセスできなくなります。
- クリップボードの内容、ファイルパス、デバイスアドレスはログに記録されません。
- 匿名の診断データにクリップボードの内容やデバイス識別情報は含まれません。**設定 → 診断とプライバシー** でいつでもオフにできます。

セキュリティ上の問題は [SECURITY.md](SECURITY.md) の手順で非公開に報告してください。

## Unic v1 からのアップグレード

v2 は v1 の履歴（テキスト、画像、ファイル、タグ）をすべてインポートできます。v2 を初めて開いたときの案内に従うか、あとで **設定 › ストレージ › v1 から移行** からインポートしてください。

v2 のデバイスは v1 のデバイスと同期できません。すべてのデバイスを v2 にアップグレードし、ペアリングし直してください。v1 のコードは [`v1` ブランチ](https://github.com/UniClipboard/UniClipboard/tree/v1) にあります。

<a id="community"></a>

## コミュニティ

Unic コミュニティに参加して、他のユーザーや開発者と情報交換・要望の共有・不具合報告ができます：

- <img src="docs/assets/community/qq.svg" alt="" width="18" /> QQ グループ：`1080860954`
- <img src="docs/assets/community/wechat.svg" alt="" width="18" /> WeChat：下の QR コードをスキャンしてメンテナーを友だち追加し、グループに参加できます
- <img src="docs/assets/community/telegram.svg" alt="" width="18" /> [Telegram グループ (@uniclipboard)](https://t.me/uniclipboard)

<table>
  <tr>
    <td align="center"><strong><img src="docs/assets/community/qq.svg" alt="" width="18" /> QQ グループ</strong></td>
    <td align="center"><strong><img src="docs/assets/community/wechat.svg" alt="" width="18" /> WeChat グループ</strong></td>
    <td align="center"><strong><img src="docs/assets/community/telegram.svg" alt="" width="18" /> Telegram グループ</strong></td>
  </tr>
  <tr>
    <td align="center"><img src="docs/assets/community/qq-qr.png" alt="Unic QQ グループの QR コード" width="240" /></td>
    <td align="center"><img src="docs/assets/community/wechat-qr.png" alt="Unic WeChat の QR コード" width="240" /></td>
    <td align="center"><a href="https://t.me/uniclipboard"><img src="docs/assets/community/telegram-qr.jpg" alt="Unic Telegram グループの QR コード" width="240" /></a></td>
  </tr>
</table>

<a id="sponsors"></a>

## スポンサー

<p align="center">
  <a href="https://www.uniclipboard.app/sponsor" target="_blank" rel="noopener noreferrer">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=dark" />
      <source media="(prefers-color-scheme: light)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=light" />
      <img alt="Unic スポンサー" src="https://www.uniclipboard.app/api/sponsors.svg?theme=light" width="820" />
    </picture>
  </a>
</p>

## 貢献者

Unic に貢献してくださった皆さん、ありがとうございます！

### v2

<p align="center">
  <a href="https://github.com/UniClipboard/UniClipboard/graphs/contributors">
    <img src="https://contrib.rocks/image?repo=UniClipboard/UniClipboard" alt="貢献者" />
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

## 開発に参加する

```sh
make build            # dist/
go test -race ./...
```

まず [CONTRIBUTING.md](CONTRIBUTING.md) と [アーキテクチャドキュメント](docs/architecture/README.md) をお読みください。プラグインの作り方は [プラグインガイド](plugins/README.md) を参照してください。

## ライセンス

[GPL-3.0](LICENSE)
