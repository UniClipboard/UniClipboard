package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

var shells = []string{"bash", "zsh", "fish", "powershell"}

const completionUsage = `Generate a shell completion script.

Usage:
  unic completion <bash|zsh|fish|powershell>
`

func entryName() string {
	if strings.EqualFold(strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), "uniclip") {
		return "uniclip"
	}
	return "unic"
}

func generateCompletion(root *cobra.Command, args []string, out io.Writer) error {
	if len(args) != 1 {
		return usageError("usage: unic completion <" + strings.Join(shells, "|") + ">")
	}

	switch args[0] {
	case "bash":
		return root.GenBashCompletionV2(out, true)
	case "zsh":
		return root.GenZshCompletion(out)
	case "fish":
		return root.GenFishCompletion(out, true)
	case "powershell":
		return root.GenPowerShellCompletionWithDesc(out)
	default:
		return usageError(fmt.Sprintf("unsupported shell %q (choose %s)", args[0], strings.Join(shells, ", ")))
	}
}
