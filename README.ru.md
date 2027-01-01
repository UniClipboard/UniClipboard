<div align="center">

<img src="app/desktop/internal/appicons/unic-logo.svg" alt="Unic" width="112" height="112" />

# Больше пользы от каждого копирования.

<p>
  <strong>Unic</strong> — нативный менеджер буфера обмена с приоритетом локального хранения и синхронизацией между устройствами для Windows, macOS, Linux, iOS, Android и терминала.<br />
  Быстрый поиск по истории, быстрая панель, умный предпросмотр, плагины и сквозная P2P-синхронизация — без аккаунта и без облака.
</p>

<p>
  <a href="https://uniclipboard.app"><img alt="Официальный сайт" src="https://img.shields.io/badge/Website-0891B2?style=for-the-badge" /></a>
  <a href="https://docs.uniclipboard.app"><img alt="Документация" src="https://img.shields.io/badge/Docs-4F46E5?style=for-the-badge&logo=readthedocs&logoColor=white" /></a>
  <a href="#community"><img alt="Группа WeChat" src="https://img.shields.io/badge/WeChat-07C160?style=for-the-badge&logo=wechat&logoColor=white" /></a>
  <a href="#community"><img alt="Группа QQ" src="https://img.shields.io/badge/QQ-1688D8?style=for-the-badge&logo=qq&logoColor=white" /></a>
  <a href="https://t.me/uniclipboard"><img alt="Группа Telegram" src="https://img.shields.io/badge/Telegram-26A5E4?style=for-the-badge&logo=telegram&logoColor=white" /></a>
</p>

<p>
  <a href="https://github.com/UniClipboard/UniClipboard/stargazers"><img alt="Звёзды на GitHub" src="https://img.shields.io/github/stars/UniClipboard/UniClipboard?style=flat-square&color=E5B650&logo=github&label=Stars" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="Скачивания с GitHub Releases" src="https://img.shields.io/github/downloads/UniClipboard/UniClipboard/total?style=flat-square&logo=github" /></a>
  <a href="LICENSE"><img alt="Лицензия GPL-3.0" src="https://img.shields.io/badge/License-GPL--3.0-22c55e?style=flat-square" /></a>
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
    <a href="README.md">English</a> | <a href="README.zh-CN.md">简体中文</a> | <a href="README.zh-TW.md">繁體中文</a> | <a href="README.ja.md">日本語</a> | <a href="README.pt-BR.md">Português (Brasil)</a> | <strong>Русский</strong> | <a href="README.tr.md">Türkçe</a>
  </small>
</p>

![Unic на компьютере, планшете и смартфоне](docs/assets/product-overview.png)

</div>

---

## Почему Unic

- **Охват всех 6 платформ**: Поддерживает Windows, macOS, Linux, iOS, Android и CLI — объединяя компьютеры, смартфоны, терминалы и серверы без GUI в одном инструменте.
- **Удобен на одном компьютере, бесшовен на всех**: локальный поиск, быстрая панель, автометки и предпросмотр ссылок работают сразу, а с новыми устройствами добавляется синхронизация текста, изображений, файлов и папок.
- **Нативный, без Electron**: ядро на Go и нативный десктопный интерфейс. Главное окно завершается при закрытии, а `unicd` может работать отдельно без GUI.
- **Без облака и аккаунта**: устройства соединяются напрямую с E2E-шифрованием после сверки отпечатков, удаление мгновенно отзывает доступ, а история остаётся только у вас.
- **Больше, чем копирование и вставка**: встроенные действия (Actions), Go- и Lua-плагины в один клик и полноценный CLI (`unic`) для терминала, SSH, скриптов и передачи по 6-значному коду без сопряжения.

<a id="features"></a>

## Возможности

<table>
  <tr>
    <td>⚡ <strong>Быстрая панель</strong></td>
    <td>Нажмите <code>⌘ ⌃ V</code> (<code>Ctrl Alt V</code> в Windows / Linux) в любом приложении, найдите запись и нажмите <code>Enter</code> для вставки или <code>Shift+Enter</code> для вставки без форматирования.</td>
  </tr>
  <tr>
    <td>🔍 <strong>Мгновенный локальный поиск</strong></td>
    <td>Ищите по ключевым словам или фильтруйте по <code>#метке</code>, <code>@устройству</code>, <code>/типу</code> и избранному. Находите записи многомесячной давности — включая ссылки по заголовку и описанию страницы.</td>
  </tr>
  <tr>
    <td>🏷️ <strong>Автоматические метки и предпросмотр</strong></td>
    <td>Ссылки, цвета, номера версий, UUID и IP-адреса получают метки автоматически (можно добавить свои regex-правила), а для ссылок формируются карточки предпросмотра. Чтобы помечать адреса электронной почты, установите и включите <a href="plugins/examples/texttools/README.md">необязательный плагин Text Tools</a>.</td>
  </tr>
  <tr>
    <td>🔄 <strong>Синхронизация устройств и папок</strong></td>
    <td>Синхронизируйте текст, форматированный текст, изображения, файлы и целые папки с сохранением структуры — на все сопряжённые устройства или на одно.</td>
  </tr>
  <tr>
    <td>📮 <strong>Отправка без сопряжения</strong></td>
    <td><code>unic send "текст"</code> выводит ссылку для передачи и, если доступен, 6-значный код. Получатель может использовать любой из них, запись об устройстве не сохраняется.</td>
  </tr>
  <tr>
    <td>🧩 <strong>Действия и плагины</strong></td>
    <td>Запускайте действия без изменения исходной записи (преобразование текста, очистка стилей, превращение изображения или файла в ссылку) и устанавливайте Go- или Lua-плагины в один клик из настроек.</td>
  </tr>
  <tr>
    <td>⌨️ <strong>Командная строка</strong></td>
    <td><code>unic</code> позволяет отправлять и принимать данные, запускать действия и фильтровать историю из терминала, по SSH или в скриптах.</td>
  </tr>
  <tr>
    <td>🌍 <strong>Языки и темы</strong></td>
    <td>Языки интерфейса настольного приложения: English, 简体中文, 日本語, Português, Русский, Deutsch. Светлая и тёмная темы.</td>
  </tr>
</table>

<a id="quick-start"></a>

## Начните за 3 шага

**1. Скачайте и установите**

- **Десктоп**: скачайте установщик для Windows (`.exe`/`.zip`), macOS (`.dmg`) или Linux (`.deb`/`.rpm`/`.AppImage`) на странице [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases).
- **iOS**: присоединитесь к публичному бета-тестированию через [TestFlight](https://testflight.apple.com/join/nyNQ8dQe).
- **Android**: Скачайте APK со страницы [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases). Для 64-битной ARM используйте `arm64-v8a`, для 32-битной ARM — `armeabi-v7a`, для 64-битной x86 — `x86_64`. Требуется Android 10 (API 29) или новее.
  - [Подайте заявку на бета-тестирование Unic в Google Play](https://docs.google.com/forms/d/e/1FAIpQLSfGJFrCWhScYAKbWqHHNG3_D6HvCf3Nf96vrYI5odf_7mdjKg/viewform). Укажите адрес электронной почты, который вы используете в Google Play. (`arm64-v8a`, `x86_64`)
- **Только CLI**: выполните `npm install -g @uniclipboard/cli`, `brew install uniclipboard/tap/uniclipboard` или `nix profile install github:UniClipboard/UniClipboard#unic`.

| Платформа | Пакетный менеджер | Установка |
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

**2. Пользуйтесь сразу**

Копируйте как обычно и нажимайте `⌘ ⌃ V` (`Ctrl Alt V` в Windows / Linux) в любом приложении, чтобы открыть быструю панель, найти запись и вставить её.

**3. Подключите второе устройство (необязательно)**

На первом устройстве откройте **Устройства → Добавить устройство** и запомните 6-значный код. Введите его на втором устройстве. Когда оба покажут одинаковый отпечаток, нажмите **Принять** на каждом — после этого всё скопированное будет синхронизироваться автоматически.

<a id="cli"></a>

## Командная строка

```sh
unic send --to all "Hello"        # отправить на все устройства
unic send --to all -f ./photos    # отправить файлы или папку
unic send "временно"              # без сопряжения: ссылка и код, если он доступен
unic recv 482913                  # принять по коду
unic history list                 # история
```

Все команды — в [руководстве по CLI](app/service/README.md).

## Конфиденциальность

- Данные шифруются сквозным шифрованием между устройствами, а история буфера обмена остаётся на ваших устройствах. При использовании Hybrid Relay сервис ретрансляции и его объектное хранилище временно сохраняют передаваемые данные со сквозным шифрованием. Ретрансляция может использоваться как для получателей в сети, так и для получателей не в сети; данные удаляются после подтверждения получения, отмены или истечения срока хранения.
- Каждое новое устройство вы одобряете сами, сверив отпечаток. Удалённое устройство сразу теряет доступ.
- Содержимое буфера, пути к файлам и адреса устройств не попадают в журналы.
- Анонимная диагностика не содержит данных буфера и идентификаторов устройств. Её можно отключить в **Настройки → Диагностика и конфиденциальность**.

О проблемах безопасности сообщайте конфиденциально, как описано в [SECURITY.md](SECURITY.md).

## Переход с Unic v1

v2 импортирует всю историю v1: текст, изображения, файлы и метки. Следуйте подсказкам при первом запуске v2 или импортируйте позже через **Настройки › Хранилище › Перенести из v1**.

Устройства v2 не синхронизируются с устройствами v1. Обновите все устройства до v2 и выполните сопряжение заново. Код v1 находится в [ветке `v1`](https://github.com/UniClipboard/UniClipboard/tree/v1).

<a id="community"></a>

## Сообщество

Присоединяйтесь к сообществу Unic, чтобы общаться с пользователями и разработчиками, делиться идеями, задавать вопросы и сообщать о проблемах:

- <img src="docs/assets/community/qq.svg" alt="" width="18" /> Группа QQ: `1080860954`
- <img src="docs/assets/community/wechat.svg" alt="" width="18" /> WeChat: отсканируйте QR-код ниже, чтобы добавить мейнтейнера и присоединиться к группе
- <img src="docs/assets/community/telegram.svg" alt="" width="18" /> [Группа Telegram (@uniclipboard)](https://t.me/uniclipboard)

<table>
  <tr>
    <td align="center"><strong><img src="docs/assets/community/qq.svg" alt="" width="18" /> Группа QQ</strong></td>
    <td align="center"><strong><img src="docs/assets/community/wechat.svg" alt="" width="18" /> Группа WeChat</strong></td>
    <td align="center"><strong><img src="docs/assets/community/telegram.svg" alt="" width="18" /> Telegram</strong></td>
  </tr>
  <tr>
    <td align="center"><img src="docs/assets/community/qq-qr.png" alt="QR-код группы QQ Unic" width="240" /></td>
    <td align="center"><img src="docs/assets/community/wechat-qr.png" alt="QR-код WeChat Unic" width="240" /></td>
    <td align="center"><a href="https://t.me/uniclipboard"><img src="docs/assets/community/telegram-qr.jpg" alt="QR-код группы Telegram Unic" width="240" /></a></td>
  </tr>
</table>

<a id="sponsors"></a>

## Спонсоры

<p align="center">
  <a href="https://www.uniclipboard.app/sponsor" target="_blank" rel="noopener noreferrer">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=dark" />
      <source media="(prefers-color-scheme: light)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=light" />
      <img alt="Спонсоры Unic" src="https://www.uniclipboard.app/api/sponsors.svg?theme=light" width="820" />
    </picture>
  </a>
</p>

## Участники проекта

Спасибо всем, кто помогает улучшать Unic!

### v2

<p align="center">
  <a href="https://github.com/UniClipboard/UniClipboard/graphs/contributors">
    <img src="https://contrib.rocks/image?repo=UniClipboard/UniClipboard" alt="Участники проекта" />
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

## Участие в разработке

```sh
make build            # dist/
go test -race ./...
```

Сначала прочитайте [CONTRIBUTING.md](CONTRIBUTING.md) и [документацию по архитектуре](docs/architecture/README.md). Как написать плагин — в [руководстве по плагинам](plugins/README.md).

## Лицензия

[GPL-3.0](LICENSE)
