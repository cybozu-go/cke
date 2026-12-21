package cmd

import (
	"github.com/spf13/cobra"
)

// autoRepairDeleteVariablesCmd represents the "auto-repair delete-variables" command
var autoRepairDeleteVariablesCmd = &cobra.Command{
	Use:   "delete-variables",
	Short: "delete the query variables to search non-healthy machines in sabakan",
	Long: `Delete the query variables to search non-healthy machines in sabakan.

After deletion, the default values of the variables are used.
This command succeeds even if the variables are not set.`,

	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return storage.DeleteAutoRepairQueryVariables(cmd.Context())
	},
}

func init() {
	autoRepairCmd.AddCommand(autoRepairDeleteVariablesCmd)
}
