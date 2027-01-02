{
  lib,
  buildGoModule,
  nix-update-script,
  src ? lib.cleanSource ../.,
  version ? (builtins.fromTOML (builtins.readFile ../release/products.toml)).products.cli.version,
  buildNumber ? toString (builtins.fromTOML (builtins.readFile ../release/products.toml)).products.cli.build_number,
  sourceRev ? "unknown",
  vendorHash ? "sha256-ZzfEuSyyqUuHts+QVQ5BdtxzD2nmNbSxn8wCQVfS5lc=",
}:

buildGoModule {
  pname = "unic";
  inherit version src vendorHash;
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

  ldflags = [
    "-s"
    "-w"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.BuildMode=production"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.Version=${version}"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.BuildNumber=${buildNumber}"
    "-X github.com/uniclipboard/unic/internal/releaseinfo.Source=${sourceRev}"
    "-X github.com/uniclipboard/unic/internal/observability.ProductVersion=${version}"
  ];

  doCheck = false;

  postInstall = ''
    ln -s unic $out/bin/uniclip
  '';

  passthru.updateScript = nix-update-script { };

  meta = {
    description = "Headless CLI and sync daemon for Unic";
    homepage = "https://uniclipboard.app";
    changelog = "https://github.com/UniClipboard/UniClipboard/releases";
    license = lib.licenses.gpl3Only;
    platforms = lib.platforms.unix;
    mainProgram = "unic";
  };
}
