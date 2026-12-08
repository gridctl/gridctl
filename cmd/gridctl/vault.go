package main

import (
	"errors"

	"github.com/spf13/cobra"
)

// vaultRemovedIn is the release that removed the `gridctl vault` alias.
const vaultRemovedIn = "v1.0.0-rc.11"

// errVaultRemoved is fixed text: it never echoes arguments, which may carry
// secret values (`gridctl vault set KEY --value ...`).
var errVaultRemoved = errors.New("gridctl vault was removed in " + vaultRemovedIn +
	"; use 'gridctl var' with the same arguments")

// vaultCmd is a removal notice for the old alias of `gridctl var`. Flag
// parsing is disabled so every token, including --help, reaches RunE and
// nothing preempts the refusal.
var vaultCmd = &cobra.Command{
	Use:                "vault",
	Short:              "Removed; use 'gridctl var'",
	Long:               "This command was removed in " + vaultRemovedIn + ". Use 'gridctl var' with the same arguments.",
	Hidden:             true,
	DisableFlagParsing: true,
	Args:               cobra.ArbitraryArgs,
	RunE: func(*cobra.Command, []string) error {
		return errVaultRemoved
	},
}
