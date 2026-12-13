package cmd

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/codebyoketch/wa-cli/internal/tui"
)

// renderImageCmd is started by the TUI itself, in its own process, to draw
// a photo too big to decode within the TUI's memory budget (see
// tui.RenderImage). Hidden: it writes raw pixels, of no use by hand.
var renderImageCmd = &cobra.Command{
	Use:          tui.RenderCommand + " -- FILE X0 Y0 X1 Y1 WIDTH HEIGHT",
	Short:        "Draw part of a photo as raw pixels for the chat interface (run automatically)",
	Hidden:       true,
	SilenceUsage: true,
	Args:         cobra.ExactArgs(7),
	RunE: func(cmd *cobra.Command, args []string) error {
		return tui.RenderImage(args, os.Stdout)
	},
}

func init() {
	rootCmd.AddCommand(renderImageCmd)
}
