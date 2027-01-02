{
  lib,
  stdenv,
  buildGoModule,
  wrapGAppsHook4,
  gtk4,
  gtk4-layer-shell,
  libxext,
  glib,
  cairo,
  pango,
  gdk-pixbuf,
  libxkbcommon,
  libpulseaudio,
  alsa-lib,
  nix-update-script,
  src ? lib.cleanSource ../.,
  version ? (builtins.fromTOML (builtins.readFile ../release/products.toml)).products.desktop.version,
  buildNumber ? toString (builtins.fromTOML (builtins.readFile ../release/products.toml)).products.desktop.build_number,
  sourceRev ? "unknown",
  vendorHash ? "sha256-ZzfEuSyyqUuHts+QVQ5BdtxzD2nmNbSxn8wCQVfS5lc=",
}:

let
  # Linux Desktop uses purego (dlopen) for GTK4, Pango, X11 shape, Wayland
  # Quick Panel layer-shell, virtual-keyboard keymaps, and audio output. Embed
  # DT_RUNPATH via Go's internal linker (-r) so the wrapped launcher and
  # direct login-autostart launches resolve these libraries. Disable
  # patchelf shrink-rpath to preserve the dlopen-only entries.
  runtimeLibs = [
    gtk4
    gtk4-layer-shell
    libxext
    glib
    cairo
    pango
    gdk-pixbuf
    libxkbcommon
    libpulseaudio
    alsa-lib
  ];
  runtimeLibPath = lib.makeLibraryPath runtimeLibs;
  # Keep update_public_key unset so Nix / NixOS owns application upgrades.
  ldflags = [
    "-s"
    "-w"
    "-r ${runtimeLibPath}"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.BuildMode=production"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.Version=${version}"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.BuildNumber=${buildNumber}"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.Source=${sourceRev}"
    "-X github.com/uniclipboard/unic/internal/observability.ProductVersion=${version}"
    "-X github.com/uniclipboard/unic/app/desktop/internal/desktophost.AppName=Unic"
    "-X github.com/egoist/mygo.packageIdentifier=UniClipboard"
    "-X github.com/egoist/mygo.production=1"
  ];
in
buildGoModule {
  pname = "uniclipboard";
  inherit version src vendorHash ldflags;
  # Vendor whole modules from go.sum instead of only the packages the code
  # imports, so vendorHash changes only when go.mod/go.sum change. With the
  # default, a Go-only change that adds or drops an import (e.g. #2489) changes
  # the vendored set and silently invalidates vendorHash.
  proxyVendor = true;

  env.CGO_ENABLED = 0;

  subPackages = [
    "app/service/cmd/unic"
    "app/service/cmd/unicd"
  ];

  # Integration tests require local sockets, display servers, or network fixtures.
  doCheck = false;

  nativeBuildInputs = [
    wrapGAppsHook4
  ];

  buildInputs = runtimeLibs;

  # Preserve Go's link-time -r RUNPATH entries (patchelf --shrink-rpath drops
  # dlopen-only paths) and wrap the $out/bin/uniclipboard symlink explicitly.
  # Both images are stripped by Go before the builder seals them.
  dontStrip = true;
  dontPatchELF = true;
  dontWrapGApps = true;

  postInstall = ''
    mkdir -p $out/lib/uniclipboard/licenses
    mv $out/bin/unic $out/bin/unicd $out/lib/uniclipboard/
    go run ./app/desktop/build -out "$out/lib/uniclipboard" -ldflags "${lib.concatStringsSep " " ldflags} -I ${stdenv.cc.bintools.dynamicLinker}"
    ln -s unic $out/lib/uniclipboard/uniclip
    ln -s $out/lib/uniclipboard/unic-desktop $out/bin/uniclipboard

    printf '{"schema":1,"application_id":"app.uniclipboard.Unic","target":"linux-%s"}\n' \
      "$(go env GOARCH)" > $out/lib/uniclipboard/installation.json

    install -Dm644 LICENSE $out/lib/uniclipboard/LICENSE
    install -Dm644 app/desktop/boardui/assets/BOARDUI-MIT.txt \
      $out/lib/uniclipboard/licenses/BOARDUI-MIT.txt
    install -Dm644 app/desktop/boardui/assets/Inter-OFL.txt \
      $out/lib/uniclipboard/licenses/Inter-OFL.txt
    install -Dm644 app/desktop/boardui/assets/REMIX-LICENSE.txt \
      $out/lib/uniclipboard/licenses/REMIX-LICENSE.txt

    install -Dm644 app/desktop/internal/appicons/icon.png \
      $out/lib/uniclipboard/icon.png
    install -Dm644 app/desktop/internal/appicons/icon-linux-48.png \
      $out/lib/uniclipboard/icon-linux-48.png
    install -Dm644 app/desktop/internal/appicons/icon-linux.svg \
      $out/lib/uniclipboard/icon-linux.svg

    install -Dm644 packaging/linux/uniclipboard.desktop \
      $out/share/applications/app.uniclipboard.Unic.desktop
    install -Dm644 app/desktop/internal/appicons/icon-linux.svg \
      $out/share/icons/hicolor/scalable/apps/uniclipboard.svg
    install -Dm644 app/desktop/internal/appicons/icon-linux-48.png \
      $out/share/icons/hicolor/48x48/apps/uniclipboard.png
    install -Dm644 app/desktop/internal/appicons/icon.png \
      $out/share/icons/hicolor/512x512/apps/uniclipboard.png
  '';

  postFixup = ''
    wrapGApp $out/bin/uniclipboard \
      --prefix LD_LIBRARY_PATH : "${runtimeLibPath}"
  '';

  passthru.updateScript = nix-update-script { };

  meta = {
    description = "Cross-device encrypted peer-to-peer clipboard synchronization";
    homepage = "https://uniclipboard.app";
    changelog = "https://github.com/UniClipboard/UniClipboard/releases";
    license = lib.licenses.gpl3Only;
    platforms = lib.platforms.linux;
    mainProgram = "uniclipboard";
  };
}
