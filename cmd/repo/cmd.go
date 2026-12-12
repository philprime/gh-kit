package repo

import (
	"errors"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/philprime/gh-kit/internal/repoflag"
	"github.com/spf13/cobra"
)

type dependencies struct {
	currentRepository func() (repository.Repository, error)
	newRESTClient     func(api.ClientOptions) (*api.RESTClient, error)
}

func NewRepoCmd() *cobra.Command {
	command := &cobra.Command{
		Use: "repo", Short: "Read repository information", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error { return errors.New("a repo subcommand is required") },
	}
	file := &cobra.Command{
		Use: "file", Short: "Read repository files", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error { return errors.New("a file subcommand is required") },
	}
	repoflag.Add(command)
	repoflag.Add(file)
	file.AddCommand(newFileViewCmd(dependencies{currentRepository: repository.Current, newRESTClient: api.NewRESTClient}))
	command.AddCommand(file)
	return command
}
