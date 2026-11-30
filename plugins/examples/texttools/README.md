# Text tools example

`example.texttools` demonstrates a Go processor and four text Actions. The
processor tags text with `builtin:email` when it finds an email address. The
Actions convert text to uppercase or lowercase, trim surrounding whitespace,
or return plain text. Their results are saved as new history items.

## Install and run

Use Go 1.27.3 or later. From a profile with a standalone `unicd` service, run
the following commands. Replace `@1` with the history reference for a text item.

```sh
unic plugin install https://github.com/UniClipboard/UniClipboard \
  --path plugins/examples/texttools --build
unic plugin enable example.texttools
unic daemon restart
unic history action @1 example.texttools/upper
```

Add `--ref <commit>` to install from a specific repository revision. The
installer reads [`spec.toml`](spec.toml), builds the standalone Go module with
its pinned SDK, and records the selected commit and binary digest.

## Verify

Run the installation test from the repository root. It serves a local GitHub
fixture archive made from this directory. Real `unic` and `unicd` processes
install, enable, and run the Action in a temporary profile.

```sh
UNIC_E2E=1 UNIC_E2E_ARTIFACTS="$PWD/.cache/text-tools-install" \
  go test ./e2e/cli -run '^TestTextToolsInstallation$' -count=1 -v
```
