package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cybozu-go/cke/internal/images"
)

// imagesCmd represents the images command
var imagesCmd = &cobra.Command{
	Use:   "images",
	Short: "list container image names used by cke",
	Long:  `List container image names used by cke.`,

	// Override rootCmd.PersistentPreRunE.
	PersistentPreRun: func(cmd *cobra.Command, args []string) {},
	Run: func(cmd *cobra.Command, args []string) {
		for _, ref := range images.AllRefs() {
			fmt.Println(ref)
		}
	},
}

func init() {
	rootCmd.AddCommand(imagesCmd)
}
