package application

import (
	"context"

	"silverwing-go/internal/delivery"
)

// Commands exposes only the operations consumed by sw. Command handlers have
// no access to application stores, desktop lifecycle hooks or Dispatch.
type Commands struct {
	Tasks TaskCommands
	Tags  TagCommands
}

type TagCommands interface {
	CLITagList(context.Context, string) ([]CLITagTarget, error)
	CLITagHistory(context.Context, string) ([]CLITagReceipt, error)
	PrepareTagBatch(context.Context, TagBatchRequest) (CLITagPreflightResult, error)
	BuildTagBatch(context.Context, TagBatchRequest) (CLITagJobResult, error)
	CLITagRetry(context.Context, string, string) (CLITagJobResult, error)
	CLITagStatus(context.Context, CLITagHistoryQuery) ([]delivery.TagObservation, error)
}

// Opening a command never initializes or repairs a user's workspace. Writes
// such as Tag builds happen only in their specific operation.
func OpenCommands(home string) (Commands, error) {
	app, err := openExistingProfile(home)
	if err != nil {
		return Commands{}, err
	}
	return Commands{Tasks: app, Tags: app}, nil
}
