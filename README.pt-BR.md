<div align="center">

<img src="app/desktop/internal/appicons/unic-logo.svg" alt="Unic" width="112" height="112" />

# Torne cada cópia mais útil.

<p>
  O <strong>Unic</strong> é um espaço nativo e local-first para gerenciar sua área de transferência e sincronizar entre dispositivos no Windows, macOS, Linux, iOS, Android e terminal.<br />
  Busca rápida no histórico, Painel rápido, prévias inteligentes, plugins e sincronização P2P criptografada — sem conta e sem nuvem.
</p>

<p>
  <a href="https://uniclipboard.app"><img alt="Site oficial" src="https://img.shields.io/badge/Website-0891B2?style=for-the-badge" /></a>
  <a href="https://docs.uniclipboard.app"><img alt="Documentação" src="https://img.shields.io/badge/Docs-4F46E5?style=for-the-badge&logo=readthedocs&logoColor=white" /></a>
  <a href="#community"><img alt="Grupo do WeChat" src="https://img.shields.io/badge/WeChat-07C160?style=for-the-badge&logo=wechat&logoColor=white" /></a>
  <a href="#community"><img alt="Grupo do QQ" src="https://img.shields.io/badge/QQ-1688D8?style=for-the-badge&logo=qq&logoColor=white" /></a>
  <a href="https://t.me/uniclipboard"><img alt="Grupo do Telegram" src="https://img.shields.io/badge/Telegram-26A5E4?style=for-the-badge&logo=telegram&logoColor=white" /></a>
</p>

<p>
  <a href="https://github.com/UniClipboard/UniClipboard/stargazers"><img alt="Estrelas no GitHub" src="https://img.shields.io/github/stars/UniClipboard/UniClipboard?style=flat-square&color=E5B650&logo=github&label=Stars" /></a>
  <a href="https://github.com/UniClipboard/UniClipboard/releases"><img alt="Downloads no GitHub Releases" src="https://img.shields.io/github/downloads/UniClipboard/UniClipboard/total?style=flat-square&logo=github" /></a>
  <a href="LICENSE"><img alt="Licença GPL-3.0" src="https://img.shields.io/badge/License-GPL--3.0-22c55e?style=flat-square" /></a>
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
    <a href="README.md">English</a> | <a href="README.zh-CN.md">简体中文</a> | <a href="README.zh-TW.md">繁體中文</a> | <a href="README.ja.md">日本語</a> | <strong>Português (Brasil)</strong> | <a href="README.ru.md">Русский</a> | <a href="README.tr.md">Türkçe</a>
  </small>
</p>

![Unic no desktop, tablet e celular](docs/assets/product-overview.png)

</div>

---

## Por que o Unic

- **Cobertura completa em 6 plataformas**: Disponível para Windows, macOS, Linux, iOS, Android e CLI — conectando desktops, celulares, terminais e servidores headless em uma única ferramenta.
- **Ótimo em um computador, fluido em todos**: busca local, Painel rápido, etiquetas automáticas e prévias de links desde o início — além de sincronizar texto, imagens, arquivos e pastas ao adicionar outros dispositivos.
- **Nativo de verdade, sem Electron**: núcleo em Go com interface desktop nativa. A janela principal encerra ao fechar, e o `unicd` também roda sozinho em ambientes headless.
- **Sem nuvem, sem conta**: dispositivos se conectam diretamente com criptografia de ponta a ponta após conferir a impressão digital; revogar corta o acesso na hora e o histórico fica só nos seus dispositivos.
- **Extensível além de copiar e colar**: Actions integradas, plugins Go e Lua em um clique e uma CLI completa (`unic`) para terminal, SSH, scripts e envios sem pareamento por código de 6 dígitos.

<a id="features"></a>

## Recursos

<table>
  <tr>
    <td>⚡ <strong>Painel rápido</strong></td>
    <td>Pressione <code>⌘ ⌃ V</code> (<code>Ctrl Alt V</code> no Windows / Linux) em qualquer app para buscar no histórico, pressione <code>Enter</code> para colar ou <code>Shift+Enter</code> para colar como texto simples.</td>
  </tr>
  <tr>
    <td>🔍 <strong>Busca local instantânea</strong></td>
    <td>Digite uma palavra ou filtre com <code>#etiqueta</code>, <code>@dispositivo</code>, <code>/tipo</code> e favoritos. Encontre o que copiou há meses — inclusive links pelo título ou descrição da página.</td>
  </tr>
  <tr>
    <td>🏷️ <strong>Etiquetas automáticas e prévias inteligentes</strong></td>
    <td>Links, cores, números de versão, UUIDs e endereços IP recebem etiquetas automaticamente (além de regras regex próprias), e links copiados exibem cartões de prévia. Para etiquetar endereços de e-mail, instale e ative o <a href="plugins/examples/texttools/README.md">plugin opcional Text Tools</a>.</td>
  </tr>
  <tr>
    <td>🔄 <strong>Sincronização entre dispositivos e pastas</strong></td>
    <td>Sincronize texto, texto formatado, imagens, arquivos e pastas inteiras com a estrutura preservada — para todos os dispositivos pareados ou apenas um.</td>
  </tr>
  <tr>
    <td>📮 <strong>Envio sem pareamento</strong></td>
    <td><code>unic send "texto"</code> mostra um link de transferência e, quando disponível, um código de 6 dígitos. Quem recebe pode usar um ou outro, sem salvar nenhum registro de dispositivo.</td>
  </tr>
  <tr>
    <td>🧩 <strong>Actions e plugins</strong></td>
    <td>Execute Actions não destrutivas (transformar texto, remover formatação, transformar imagens ou arquivos em links de compartilhamento) e instale plugins Go ou Lua em um clique nas Configurações.</td>
  </tr>
  <tr>
    <td>⌨️ <strong>Linha de comando</strong></td>
    <td>Use <code>unic</code> para enviar, receber, executar Actions e filtrar o histórico pelo terminal, via SSH ou em scripts.</td>
  </tr>
  <tr>
    <td>🌍 <strong>Idiomas e temas</strong></td>
    <td>Interface desktop: English, 简体中文, 日本語, Português, Русский, Deutsch. Temas claro e escuro.</td>
  </tr>
</table>

<a id="quick-start"></a>

## Comece em 3 passos

**1. Baixe e instale**

- **Desktop**: baixe o instalador para Windows (`.exe`/`.zip`), macOS (`.dmg`) ou Linux (`.deb`/`.rpm`/`.AppImage`) no [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases).
- **iOS**: participe do beta público pelo [TestFlight](https://testflight.apple.com/join/nyNQ8dQe).
- **Android**: Baixe o APK no [GitHub Releases](https://github.com/UniClipboard/UniClipboard/releases). Use `arm64-v8a` para ARM de 64 bits, `armeabi-v7a` para ARM de 32 bits ou `x86_64` para x86 de 64 bits. Requer Android 10 (API 29) ou posterior.
  - [Inscreva-se para testar o Unic no Google Play](https://docs.google.com/forms/d/e/1FAIpQLSfGJFrCWhScYAKbWqHHNG3_D6HvCf3Nf96vrYI5odf_7mdjKg/viewform) com o endereço de e-mail que você usa no Google Play. (`arm64-v8a`, `x86_64`)
- **Somente CLI**: execute `npm install -g @uniclipboard/cli`, `brew install uniclipboard/tap/uniclipboard` ou `nix profile install github:UniClipboard/UniClipboard#unic`.

| Plataforma | Gerenciador de pacotes | Instalação |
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

**2. Use imediatamente**

Copie normalmente e pressione `⌘ ⌃ V` (`Ctrl Alt V` no Windows / Linux) em qualquer app para abrir o Painel rápido, buscar no histórico e colar.

**3. Conecte um segundo dispositivo (opcional)**

No primeiro dispositivo, abra **Dispositivos → Adicionar dispositivo** e anote o código de 6 dígitos. Digite-o no segundo dispositivo. Quando os dois mostrarem a mesma impressão digital, clique em **Aceitar** em cada um — tudo o que você copiar passa a sincronizar automaticamente.

<a id="cli"></a>

## Linha de comando

```sh
unic send --to all "Hello"        # enviar para todos os dispositivos
unic send --to all -f ./photos    # enviar arquivos ou uma pasta
unic send "temporário"            # sem pareamento: mostra um link e, quando disponível, um código
unic recv 482913                  # receber com o código
unic history list                 # ver o histórico
```

Veja todos os comandos no [guia da CLI](app/service/README.md).

## Privacidade

- O conteúdo é criptografado de ponta a ponta entre dispositivos, e o histórico da área de transferência fica nos seus dispositivos. Ao usar o Hybrid Relay, o serviço de retransmissão e seu armazenamento de objetos guardam temporariamente o conteúdo da transferência criptografado de ponta a ponta. A retransmissão pode ser usada com destinatários online ou offline; o conteúdo é removido após a confirmação de consumo, o cancelamento ou a expiração.
- Você confere uma impressão digital e aprova cada novo dispositivo. Um dispositivo removido perde o acesso na hora.
- Conteúdo copiado, caminhos de arquivos e endereços de dispositivos nunca vão para os logs.
- O diagnóstico anônimo não inclui conteúdo nem identidade do dispositivo. Desative quando quiser em **Configurações → Diagnóstico e privacidade**.

Relate problemas de segurança de forma privada, conforme o [SECURITY.md](SECURITY.md).

## Atualizando do Unic v1

O v2 importa todo o seu histórico do v1: texto, imagens, arquivos e etiquetas. Siga o assistente ao abrir o v2 pela primeira vez ou importe depois em **Configurações › Armazenamento › Migrar da v1**.

Dispositivos v2 não sincronizam com dispositivos v1. Atualize todos para o v2 e pareie novamente. O código do v1 está no [branch `v1`](https://github.com/UniClipboard/UniClipboard/tree/v1).

<a id="community"></a>

## Comunidade

Participe da comunidade do Unic para trocar ideias, tirar dúvidas, enviar sugestões e conversar com outros usuários e desenvolvedores:

- <img src="docs/assets/community/qq.svg" alt="" width="18" /> Grupo do QQ: `1080860954`
- <img src="docs/assets/community/wechat.svg" alt="" width="18" /> WeChat: escaneie o QR code abaixo para adicionar o mantenedor e entrar no grupo
- <img src="docs/assets/community/telegram.svg" alt="" width="18" /> [Grupo do Telegram (@uniclipboard)](https://t.me/uniclipboard)

<table>
  <tr>
    <td align="center"><strong><img src="docs/assets/community/qq.svg" alt="" width="18" /> Grupo do QQ</strong></td>
    <td align="center"><strong><img src="docs/assets/community/wechat.svg" alt="" width="18" /> Grupo do WeChat</strong></td>
    <td align="center"><strong><img src="docs/assets/community/telegram.svg" alt="" width="18" /> Telegram</strong></td>
  </tr>
  <tr>
    <td align="center"><img src="docs/assets/community/qq-qr.png" alt="QR code do grupo do QQ do Unic" width="240" /></td>
    <td align="center"><img src="docs/assets/community/wechat-qr.png" alt="QR code do WeChat do Unic" width="240" /></td>
    <td align="center"><a href="https://t.me/uniclipboard"><img src="docs/assets/community/telegram-qr.jpg" alt="QR code do grupo do Telegram do Unic" width="240" /></a></td>
  </tr>
</table>

<a id="sponsors"></a>

## Patrocinadores

<p align="center">
  <a href="https://www.uniclipboard.app/sponsor" target="_blank" rel="noopener noreferrer">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=dark" />
      <source media="(prefers-color-scheme: light)" srcset="https://www.uniclipboard.app/api/sponsors.svg?theme=light" />
      <img alt="Patrocinadores do Unic" src="https://www.uniclipboard.app/api/sponsors.svg?theme=light" width="820" />
    </picture>
  </a>
</p>

## Colaboradores

Agradecemos a todas as pessoas que ajudam a melhorar o Unic!

### v2

<p align="center">
  <a href="https://github.com/UniClipboard/UniClipboard/graphs/contributors">
    <img src="https://contrib.rocks/image?repo=UniClipboard/UniClipboard" alt="Colaboradores" />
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

## Contribuindo

```sh
make build            # dist/
go test -race ./...
```

Leia primeiro o [CONTRIBUTING.md](CONTRIBUTING.md) e a [documentação de arquitetura](docs/architecture/README.md). Para criar um plugin, veja o [guia de plugins](plugins/README.md).

## Licença

[GPL-3.0](LICENSE)
