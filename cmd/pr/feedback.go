package pr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
	"github.com/philprime/gh-kit/internal/repoflag"
	"github.com/philprime/gh-kit/internal/telemetry"
	"github.com/spf13/cobra"
)

type feedbackDependencies struct {
	currentPR         func(context.Context) (repository.Repository, int, error)
	currentRepository func() (repository.Repository, error)
	newGraphQLClient  func(api.ClientOptions) (*api.GraphQLClient, error)
}

func newFeedbackCmd(deps feedbackDependencies) *cobra.Command {
	var number int
	command := &cobra.Command{
		Use:     "feedback",
		Short:   "Read categorized pull request feedback as JSON",
		Long:    "Read review summaries, review threads and replies, and discussion comments as a single categorized JSON snapshot.\nDefaults to the pull request for the current branch. Use --pr when selecting another repository.",
		Example: "  gh kit pr feedback\n  gh kit pr feedback --pr 4007 -R owner/repo",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			ctx := command.Context()
			var repo repository.Repository
			var err error
			prNumber := number
			if command.Flags().Changed("pr") {
				if prNumber <= 0 {
					return errors.New("--pr must be a positive pull request number")
				}
				repo, err = repoflag.Resolve(command, deps.currentRepository)
			} else {
				if command.Flags().Changed("repo") {
					return errors.New("--pr is required when using --repo")
				}
				repo, prNumber, err = deps.currentPR(ctx)
			}
			if err != nil {
				return err
			}
			client, err := deps.newGraphQLClient(api.ClientOptions{Host: repo.Host})
			if err != nil {
				return fmt.Errorf("create GitHub client: %w", err)
			}
			pull, err := fetchFeedback(ctx, client, repo, prNumber)
			if err != nil {
				return err
			}
			if err := json.NewEncoder(command.OutOrStdout()).Encode(pull.snapshot()); err != nil {
				return fmt.Errorf("write pull request feedback: %w", err)
			}
			return nil
		},
	}
	command.Flags().IntVar(&number, "pr", 0, "Pull request number (defaults to the current branch's pull request)")
	repoflag.Add(command)
	return command
}

func currentFeedbackPR(ctx context.Context) (repository.Repository, int, error) {
	output, err := exec.CommandContext(ctx, "gh", "pr", "view", "--json", "number,url").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return repository.Repository{}, 0, fmt.Errorf("resolve current pull request: %w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return repository.Repository{}, 0, fmt.Errorf("resolve current pull request: %w", err)
	}
	var pull struct {
		Number int
		URL    string
	}
	if err := json.Unmarshal(output, &pull); err != nil {
		return repository.Repository{}, 0, fmt.Errorf("decode current pull request: %w", err)
	}
	// Use the base repository reported by gh, which can differ from the checkout's fork.
	repoURL, ok := strings.CutSuffix(pull.URL, fmt.Sprintf("/pull/%d", pull.Number))
	if !ok || pull.Number <= 0 {
		return repository.Repository{}, 0, errors.New("invalid current pull request metadata")
	}
	repo, err := repository.Parse(repoURL)
	if err != nil {
		return repository.Repository{}, 0, fmt.Errorf("parse current pull request repository: %w", err)
	}
	return repo, pull.Number, nil
}

const feedbackPRQuery = `query PullRequestFeedback(
  $owner: String!, $repo: String!, $pr: Int!,
  $reviewsCursor: String, $reviewThreadsCursor: String, $commentsCursor: String,
  $reviewsInclude: Boolean! = true, $reviewThreadsInclude: Boolean! = true, $commentsInclude: Boolean! = true
) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $pr) {
      number
      url
      body
      reviewDecision
      author { login }
      reviews(first: 100, after: $reviewsCursor) @include(if: $reviewsInclude) {
        pageInfo { hasNextPage endCursor }
        nodes { state body author { login } }
      }
      reviewThreads(first: 100, after: $reviewThreadsCursor) @include(if: $reviewThreadsInclude) {
        pageInfo { hasNextPage endCursor }
        nodes {
          id
          isResolved
          isOutdated
          path
          line
          comments(first: 100) {
            pageInfo { hasNextPage endCursor }
            nodes { body url author { login } }
          }
        }
      }
      comments(first: 100, after: $commentsCursor) @include(if: $commentsInclude) {
        pageInfo { hasNextPage endCursor }
        nodes { body url author { login } }
      }
    }
  }
}`

const feedbackRepliesQuery = `query PullRequestFeedbackReplies($threadId: ID!, $cursor: String!) {
  node(id: $threadId) {
    ... on PullRequestReviewThread {
      comments(first: 100, after: $cursor) {
        pageInfo { hasNextPage endCursor }
        nodes { body url author { login } }
      }
    }
  }
}`

type feedbackPageInfo struct {
	HasNextPage bool
	EndCursor   string
}

type feedbackConnection[T any] struct {
	PageInfo feedbackPageInfo
	Nodes    []T
}

type feedbackActor struct {
	Login string
}

type feedbackReview struct {
	Author feedbackActor
	State  string
	Body   string
}

type feedbackComment struct {
	Author feedbackActor
	Body   string
	URL    string
}

type feedbackThread struct {
	ID         string
	Path       string
	Line       *int
	IsResolved bool
	IsOutdated bool
	Comments   feedbackConnection[feedbackComment]
}

type feedbackPullRequest struct {
	Number         int
	URL            string
	Body           string
	ReviewDecision string
	Author         feedbackActor
	Reviews        feedbackConnection[feedbackReview]
	ReviewThreads  feedbackConnection[feedbackThread]
	Comments       feedbackConnection[feedbackComment]
}

func fetchFeedback(ctx context.Context, client *api.GraphQLClient, repo repository.Repository, number int) (*feedbackPullRequest, error) {
	query := func(query string, variables map[string]any, out any) error {
		return telemetry.TraceRequest(ctx, http.MethodPost, func(ctx context.Context) error {
			return client.DoWithContext(ctx, query, variables, out)
		})
	}
	variables := map[string]any{"owner": repo.Owner, "repo": repo.Name, "pr": number}
	fetchPRPage := func() (*feedbackPullRequest, error) {
		var response struct {
			Repository struct{ PullRequest *feedbackPullRequest }
		}
		if err := query(feedbackPRQuery, variables, &response); err != nil {
			return nil, fmt.Errorf("fetch feedback for PR #%d: %w", number, err)
		}
		if response.Repository.PullRequest == nil {
			return nil, fmt.Errorf("pull request #%d not found", number)
		}
		return response.Repository.PullRequest, nil
	}
	pull, err := fetchPRPage()
	if err != nil {
		return nil, err
	}
	for page := pull; ; {
		more, err := page.nextPage(variables)
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
		page, err = fetchPRPage()
		if err != nil {
			return nil, err
		}
		pull.Reviews.Nodes = append(pull.Reviews.Nodes, page.Reviews.Nodes...)
		pull.ReviewThreads.Nodes = append(pull.ReviewThreads.Nodes, page.ReviewThreads.Nodes...)
		pull.Comments.Nodes = append(pull.Comments.Nodes, page.Comments.Nodes...)
	}
	for i := range pull.ReviewThreads.Nodes {
		thread := &pull.ReviewThreads.Nodes[i]
		for cursor := ""; thread.Comments.PageInfo.HasNextPage; {
			next := thread.Comments.PageInfo.EndCursor
			if next == "" || next == cursor {
				return nil, errors.New("missing or repeated review thread comments cursor")
			}
			cursor = next
			var response struct {
				Node struct {
					Comments *feedbackConnection[feedbackComment]
				}
			}
			if err := query(feedbackRepliesQuery, map[string]any{"threadId": thread.ID, "cursor": cursor}, &response); err != nil {
				return nil, fmt.Errorf("fetch review thread replies: %w", err)
			}
			if response.Node.Comments == nil {
				return nil, errors.New("review thread not found")
			}
			thread.Comments.Nodes = append(thread.Comments.Nodes, response.Node.Comments.Nodes...)
			thread.Comments.PageInfo = response.Node.Comments.PageInfo
		}
	}
	return pull, nil
}

func (p *feedbackPullRequest) nextPage(variables map[string]any) (bool, error) {
	more := false
	for _, connection := range []struct {
		name string
		page feedbackPageInfo
	}{
		{"reviews", p.Reviews.PageInfo},
		{"reviewThreads", p.ReviewThreads.PageInfo},
		{"comments", p.Comments.PageInfo},
	} {
		cursorKey := connection.name + "Cursor"
		variables[connection.name+"Include"] = connection.page.HasNextPage
		if !connection.page.HasNextPage {
			delete(variables, cursorKey)
			continue
		}
		cursor := connection.page.EndCursor
		if cursor == "" || cursor == variables[cursorKey] {
			return false, fmt.Errorf("missing or repeated %s cursor", connection.name)
		}
		variables[cursorKey] = cursor
		more = true
	}
	return more, nil
}
