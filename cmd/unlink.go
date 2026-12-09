package cmd

import (
	"fmt"

	"github.com/suxatcode/mnemon/internal/memorysvc"
	"github.com/suxatcode/mnemon/internal/model"
	"github.com/suxatcode/mnemon/internal/remoteapi"
	"github.com/spf13/cobra"
)

var unlinkType string

var unlinkCmd = &cobra.Command{
	Use:   "unlink <source_id> <target_id>",
	Short: "Remove a typed edge between two memories",
	Long: `Remove a typed edge between two insights, both direction rows.

Forgetting an insight is a soft delete and leaves its edges behind; unlink
also works on those dangling edges, so the graph can be cleaned up afterwards.`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		sourceID := args[0]
		targetID := args[1]
		if !model.ValidEdgeTypes[model.EdgeType(unlinkType)] {
			return fmt.Errorf("invalid edge type %q; valid: temporal, semantic, causal, entity", unlinkType)
		}
		if client, ok, err := defaultRemoteClient(); err != nil {
			return err
		} else if ok {
			defer client.Close()
			resp, err := client.Unlink(remoteapi.UnlinkRequest{
				SourceID: sourceID, TargetID: targetID, Type: unlinkType,
			})
			if err != nil {
				return err
			}
			return printRemoteResponse(resp)
		}
		return withLocalService(func(svc *memorysvc.Service, actor memorysvc.Actor) error {
			return writeResult(svc.Unlink(actor, memorysvc.UnlinkInput{
				SourceID: sourceID, TargetID: targetID, Type: unlinkType,
			}))
		})
	},
}

func init() {
	unlinkCmd.Flags().StringVar(&unlinkType, "type", "semantic", "edge type (temporal|semantic|causal|entity)")
	rootCmd.AddCommand(unlinkCmd)
}
