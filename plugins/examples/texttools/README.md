# Text tools example

`example.texttools` demonstrates a Go processor and four text Actions. The
processor tags text with `builtin:email` when it finds an email address. The
Actions convert text to uppercase or lowercase, trim surrounding whitespace,
or return plain text. Their results are saved as new history items.

Build the executable from the repository root:

```sh
go build -o texttools ./plugins/examples/texttools/cmd/texttools
```

The executable serves the plugin RPC protocol on standard input and output.
To distribute it, use the [Go plugin manifest and packaging contract](../../../docs/contracts/plugin-contract.md#清单与产物).
Use the ID, capabilities and Action declarations from [`Spec`](texttools.go).
Install and enable the plugin explicitly in unic. After service restart,
use `unic history action @1 example.texttools/upper` to run an Action.

Run the [production headless scenario](../../../e2e/cli/README.md#production-headless-acceptance)
to verify the example in a separate process with a temporary service profile.
