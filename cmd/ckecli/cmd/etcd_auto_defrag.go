package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// etcdAutoDefragCmd represents the etcd auto-defrag command
var etcdAutoDefragCmd = &cobra.Command{
	Use:   "auto-defrag",
	Short: "auto-defrag subcommand",
	Long:  `auto-defrag subcommand`,
}

var etcdAutoDefragEnableCmd = &cobra.Command{
	Use:   "enable",
	Short: "enable automatic defragmentation of CKE-managed etcd",
	Long:  `Enable automatic defragmentation of CKE-managed etcd.`,
	Args:  cobra.NoArgs,

	RunE: func(cmd *cobra.Command, args []string) error {
		return storage.EnableAutoDefrag(cmd.Context(), true)
	},
}

var etcdAutoDefragDisableCmd = &cobra.Command{
	Use:   "disable",
	Short: "disable automatic defragmentation of CKE-managed etcd",
	Long:  `Disable automatic defragmentation of CKE-managed etcd.`,
	Args:  cobra.NoArgs,

	RunE: func(cmd *cobra.Command, args []string) error {
		return storage.EnableAutoDefrag(cmd.Context(), false)
	},
}

var etcdAutoDefragIsEnabledCmd = &cobra.Command{
	Use:   "is-enabled",
	Short: "show automatic defragmentation status",
	Long:  `Show whether automatic defragmentation of CKE-managed etcd is enabled or not.  "true" if enabled.`,
	Args:  cobra.NoArgs,

	RunE: func(cmd *cobra.Command, args []string) error {
		disabled, err := storage.IsAutoDefragDisabled(cmd.Context())
		if err != nil {
			return err
		}
		fmt.Println(!disabled)
		return nil
	},
}

func init() {
	etcdCmd.AddCommand(etcdAutoDefragCmd)
	etcdAutoDefragCmd.AddCommand(etcdAutoDefragEnableCmd)
	etcdAutoDefragCmd.AddCommand(etcdAutoDefragDisableCmd)
	etcdAutoDefragCmd.AddCommand(etcdAutoDefragIsEnabledCmd)
}
