package repo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/philprime/gh-kit/internal/repoflag"
	"github.com/philprime/gh-kit/internal/telemetry"
	"github.com/spf13/cobra"
)

func newFileViewCmd(deps dependencies) *cobra.Command {
	var ref string
	command := &cobra.Command{
		Use:     "view <path>",
		Short:   "Read raw repository file contents",
		Long:    "Print a repository file's raw contents to standard output.\nThe path is relative to the repository root. Defaults to the repository's default branch.",
		Example: "  gh kit repo file view README.md -R kula-app/OnLaunch\n  gh kit repo file view Package.swift -R kula-app/OnLaunch-iOS-Client --ref main",
		Args: func(command *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(1)(command, args); err != nil {
				return err
			}
			if args[0] == "" {
				return errors.New("path must not be empty")
			}
			return nil
		},
		RunE: func(command *cobra.Command, args []string) error {
			repo, err := repoflag.Resolve(command, deps.currentRepository)
			if err != nil {
				return err
			}
			client, err := deps.newRESTClient(api.ClientOptions{Host: repo.Host, Headers: map[string]string{"Accept": "application/vnd.github.raw+json"}})
			if err != nil {
				return fmt.Errorf("create GitHub client: %w", err)
			}
			parts := strings.Split(args[0], "/")
			for i := range parts {
				parts[i] = url.PathEscape(parts[i])
			}
			path := fmt.Sprintf("repos/%s/%s/contents/%s", repo.Owner, repo.Name, strings.Join(parts, "/"))
			if ref != "" {
				path += "?" + url.Values{"ref": {ref}}.Encode()
			}
			var response *http.Response
			err = telemetry.TraceRequest(command.Context(), http.MethodGet, func(ctx context.Context) error {
				var err error
				response, err = client.RequestWithContext(ctx, http.MethodGet, path, nil)
				return err
			})
			if err != nil {
				return fmt.Errorf("get file %q: %w", args[0], err)
			}
			defer response.Body.Close()
			if _, err := io.Copy(command.OutOrStdout(), response.Body); err != nil {
				return fmt.Errorf("stream file %q: %w", args[0], err)
			}
			return nil
		},
	}
	command.Flags().StringVar(&ref, "ref", "", "Branch, tag, or commit (defaults to the repository's default branch)")
	repoflag.Add(command)
	return command
}
