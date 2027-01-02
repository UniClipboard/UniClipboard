# UniClipboard CLI

Use `unic` to send text and files between devices from a terminal, including
over SSH. You can make a one-time transfer without pairing or pair devices
you use regularly.

## Install and initialize

Requires Node.js 22.22.2 or later. npm selects the native binaries for macOS
13+, FreeBSD, Linux, or Windows on x64 or ARM64. Keep optional dependencies enabled
so npm can install the matching platform package.

Run these commands on each device where you'll use the CLI.

```sh
npm install -g @uniclipboard/cli
unic init
```

Run `unic init` once per data directory. The package also installs `uniclip`
as an alias for `unic` and `unicd` as the background service.

## Send a message without pairing

On the first device, run the following command and leave the terminal open.

```sh
unic send "Hello from my terminal"
```

On the second device, replace the example code with the six-digit code
shown by the sender. You can also use the transfer link in place of the code.

```sh
unic recv 482913
```

If the second device has no CLI, enter the code at
[try.uniclipboard.app](https://try.uniclipboard.app).

## Send to paired devices

Run `unic pair` on one device and press Enter to display a pairing code.
On the other device, run `unic pair` followed by that code. Compare the
fingerprints and approve on both devices only if they match.

Keep `unicd` running or the UniClipboard desktop app open on the receiving
device. The temporary service that `unic` starts on demand stops when the
last command finishes.

```sh
unic send --to all "Hello"
unic send --to all -f ./photos
unic history list
```

Use `unic send` without arguments to choose specific recipients interactively.

## Learn more

Run `unic --help` or see the [CLI quickstart](https://docs.uniclipboard.app/en/cli/getting-started)
and [command reference](https://docs.uniclipboard.app/en/cli/reference).
Report issues on [GitHub](https://github.com/UniClipboard/UniClipboard/issues).
