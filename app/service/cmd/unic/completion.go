package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

var shells = []string{"bash", "zsh", "fish", "powershell"}

const completionUsage = `Generate a shell completion script.

Usage:
  unic completion <bash|zsh|fish|powershell>
`

func generateCompletion(root *cobra.Command, args []string, out io.Writer) error {
	if len(args) != 1 {
		return usageError("usage: unic completion <" + strings.Join(shells, "|") + ">")
	}

	// Windows and npm launchers may forward either name to unic.exe.
	// Register both from the same invocation-local tree.
	for _, name := range []string{"unic", "uniclip"} {
		root.Use = name
		if err := writeScript(root, args[0], out); err != nil {
			return err
		}
	}
	return nil
}

func writeScript(root *cobra.Command, shell string, out io.Writer) error {
	switch shell {
	case "bash":
		return root.GenBashCompletionV2(out, true)
	case "zsh":
		return root.GenZshCompletion(out)
	case "fish":
		return root.GenFishCompletion(out, true)
	case "powershell":
		return root.GenPowerShellCompletionWithDesc(out)
	default:
		return usageError(fmt.Sprintf("unsupported shell %q (choose %s)", shell, strings.Join(shells, ", ")))
	}
}
