package cmd

import (
	"github.com/spf13/cobra"
)

// sabakanDeleteVariablesCmd represents the "sabakan delete-variables" command
var sabakanDeleteVariablesCmd = &cobra.Command{
	Use:   "delete-variables",
	Short: "delete the query variables to search available machines in sabakan",
	Long: `Delete the query variables to search available machines in sabakan.

After deletion, the default values of the variables are used.
This command succeeds even if the variables are not set.`,

	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return storage.DeleteSabakanQueryVariables(cmd.Context())
	},
}

func init() {
	sabakanCmd.AddCommand(sabakanDeleteVariablesCmd)
}
