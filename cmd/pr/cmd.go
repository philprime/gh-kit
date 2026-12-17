package pr

import (
	"errors"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/philprime/gh-kit/internal/repoflag"
	"github.com/spf13/cobra"
)

func NewPRCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "pr",
		Short: "Read pull request information",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return errors.New("a pr subcommand is required")
		},
	}
	repoflag.Add(command)
	command.AddCommand(newCommentsCmd(dependencies{
		currentRepository: repository.Current,
		newRESTClient:     api.NewRESTClient,
	}), newFeedbackCmd(feedbackDependencies{
		currentPR:         currentFeedbackPR,
		currentRepository: repository.Current,
		newGraphQLClient:  api.NewGraphQLClient,
	}))
	return command
}
