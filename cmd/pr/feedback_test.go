package pr

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
)

func TestFeedbackRejectsInvalidPRSelection(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"feedback", "--pr", "0"}, "--pr must be a positive pull request number"},
		{[]string{"feedback", "--repo", "owner/repo"}, "--pr is required when using --repo"},
		{[]string{"-R", "owner/repo", "feedback"}, "--pr is required when using --repo"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			command := NewPRCmd()
			command.SetArgs(tc.args)
			command.SetOut(io.Discard)
			command.SetErr(io.Discard)
			if err := command.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestFeedbackSnapshot(t *testing.T) {
	for _, failLastPage := range []bool{false, true} {
		name := "complete"
		if failLastPage {
			name = "last page fails"
		}
		t.Run(name, func(t *testing.T) {
			requests := 0
			command := newFeedbackCmd(feedbackDependencies{
				currentPR: func(context.Context) (repository.Repository, int, error) {
					t.Fatal("explicit PR should not look up the current branch")
					return repository.Repository{}, 0, nil
				},
				currentRepository: func() (repository.Repository, error) {
					t.Fatal("repository override should not look up the current repository")
					return repository.Repository{}, nil
				},
				newGraphQLClient: feedbackTestClient(t, func(request *http.Request, vars map[string]any) string {
					requests++
					if request.Context().Value(requestContextKey{}) != "command" {
						t.Fatal("command context lost")
					}
					switch requests {
					case 1:
						if vars["owner"] != "target" || vars["repo"] != "repo" || vars["pr"] != float64(42) || vars["reviewsCursor"] != nil || vars["commentsCursor"] != nil || vars["reviewThreadsCursor"] != nil {
							t.Fatalf("unexpected initial variables: %v", vars)
						}
						return `{"data":{"repository":{"pullRequest":{
							"number":42,"url":"https://github.example.com/target/repo/pull/42","author":{"login":"author"},"body":"Description","reviewDecision":"CHANGES_REQUESTED",
							"reviews":{"pageInfo":{"hasNextPage":true,"endCursor":"reviews-2"},"nodes":[
								{"state":"CHANGES_REQUESTED","body":"Fix this.\nThanks.","author":{"login":"reviewer"}},
								{"state":"CHANGES_REQUESTED","body":"Note to self","author":{"login":"author"}}
							]},
							"reviewThreads":{"pageInfo":{"hasNextPage":true,"endCursor":"threads-2"},"nodes":[
								{"id":"PRRT_main","isOutdated":true,"path":"main.go","line":8,"comments":{"pageInfo":{"hasNextPage":true,"endCursor":"replies-2"},"nodes":[
									{"body":"Please add a test.","author":{"login":"warden-bot"},"url":"https://github.example.com/comment/1"},
									{"body":"Which case?","author":{"login":"author"},"url":"https://github.example.com/comment/2"}
								]}}
							]},
							"comments":{"pageInfo":{"hasNextPage":true,"endCursor":"comments-2"},"nodes":[
								{"body":"L: optional cleanup","author":{"login":"author"}},
								{"body":"Critical coverage drop","author":{"login":"codecov"}},
								{"body":"👍👍","author":null}
							]}
						}}}}`
					case 2:
						if vars["reviewsCursor"] != "reviews-2" || vars["reviewThreadsCursor"] != "threads-2" || vars["commentsCursor"] != "comments-2" {
							t.Fatalf("unexpected PR pagination variables: %v", vars)
						}
						return `{"data":{"repository":{"pullRequest":{
							"reviews":{"pageInfo":{"hasNextPage":true,"endCursor":"reviews-3"},"nodes":[{"state":"APPROVED","body":"Looks good","author":null}]},
							"reviewThreads":{"nodes":[
								{"id":"PRRT_closed","isResolved":true,"comments":{"nodes":[{"body":"H: old problem","author":{"login":"copilot"}}]}},
								{"id":"PRRT_short","comments":{"nodes":[
									{"body":"?","author":{"login":"reviewer"}},
									{"body":"Must fix the empty input case.","author":{"login":"reviewer"},"url":"https://github.example.com/comment/4"}
								]}},
								{"id":"PRRT_no_replies","comments":{"nodes":[{"body":"?","author":{"login":"reviewer"}}]}}
							]},
							"comments":{"nodes":[{"body":"h: must fix this","author":{"login":"cursor[bot]"}}]}
						}}}}`
					case 3:
						if vars["reviewsCursor"] != "reviews-3" || vars["reviewsInclude"] != true || vars["reviewThreadsInclude"] != false || vars["commentsInclude"] != false {
							t.Fatalf("expected only the remaining reviews page, got %v", vars)
						}
						return `{"data":{"repository":{"pullRequest":{"reviews":{"nodes":[{"state":"APPROVED","body":""}]}}}}}`
					case 4:
						if vars["threadId"] != "PRRT_main" || vars["cursor"] != "replies-2" {
							t.Fatalf("unexpected thread pagination variables: %v", vars)
						}
						if failLastPage {
							return `{"errors":[{"message":"thread unavailable"}]}`
						}
						return `{"data":{"node":{"comments":{"nodes":[{"body":"Cover the empty input.","author":{"login":"reviewer"},"url":"https://github.example.com/comment/3"}]}}}}`
					default:
						t.Fatal("unexpected API request")
						return ""
					}
				}),
			})
			var out bytes.Buffer
			command.SetArgs([]string{"--pr", "42", "--repo", "github.example.com/target/repo"})
			command.SetOut(&out)
			command.SetErr(io.Discard)
			command.SilenceUsage = true
			err := command.ExecuteContext(context.WithValue(context.Background(), requestContextKey{}, "command"))
			if failLastPage {
				if err == nil || !strings.Contains(err.Error(), "thread unavailable") || out.Len() != 0 {
					t.Fatalf("expected a pagination error and no output, got %v and %q", err, out.String())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertFeedbackJSON(t, out.Bytes(), `{
				"pr":{"number":42,"url":"https://github.example.com/target/repo/pull/42","body":"Description","author":"author","review_decision":"CHANGES_REQUESTED"},
				"review_summaries":[
					{"author":"reviewer","state":"CHANGES_REQUESTED","body":"Fix this.\nThanks."},
					{"author":"author","state":"CHANGES_REQUESTED","body":"Note to self"},
					{"author":"","state":"APPROVED","body":"Looks good"}
				],
				"summary":{"high":2,"medium":2,"low":1,"bot_comments":1,"resolved":1,"review_bot_feedback":2,"needs_attention":4},
				"feedback":{
					"high":[
						{"author":"reviewer","body":"Fix this. Thanks.","full_body":"Fix this.\nThanks.","type":"changes_requested"},
						{"author":"cursor[bot]","body":"h: must fix this","full_body":"h: must fix this","review_bot":true}
					],
					"medium":[
						{"author":"warden-bot","body":"Please add a test.","full_body":"Please add a test.","review_bot":true,"path":"main.go","line":8,"outdated":true,"thread_id":"PRRT_main","url":"https://github.example.com/comment/1","replies":[
							{"author":"author","body":"Which case?","url":"https://github.example.com/comment/2"},
							{"author":"reviewer","body":"Cover the empty input.","url":"https://github.example.com/comment/3"}
						]},
						{"author":"reviewer","body":"?","full_body":"?","thread_id":"PRRT_short","replies":[
							{"author":"reviewer","body":"Must fix the empty input case.","url":"https://github.example.com/comment/4"}
						]}
					],
					"low":[{"author":"author","body":"L: optional cleanup","full_body":"L: optional cleanup","self_authored":true}],
					"bot":[{"author":"codecov","body":"Critical coverage drop","full_body":"Critical coverage drop"}],
					"resolved":[{"author":"copilot","body":"H: old problem","full_body":"H: old problem","resolved":true,"review_bot":true,"thread_id":"PRRT_closed","replies":[]}]
				},
				"action_required":"Address high-priority feedback before merge"
			}`)
		})
	}
}

func TestFeedbackCurrentBranch(t *testing.T) {
	command := newFeedbackCmd(feedbackDependencies{
		currentPR: func(context.Context) (repository.Repository, int, error) {
			return repository.Repository{Host: "github.example.com", Owner: "base", Name: "upstream"}, 17, nil
		},
		newGraphQLClient: feedbackTestClient(t, func(_ *http.Request, vars map[string]any) string {
			if vars["owner"] != "base" || vars["repo"] != "upstream" || vars["pr"] != float64(17) {
				t.Fatalf("unexpected current PR variables: %v", vars)
			}
			return `{"data":{"repository":{"pullRequest":{"number":17,"url":"https://github.example.com/base/upstream/pull/17","reviews":{"nodes":[]},"reviewThreads":{"nodes":[]},"comments":{"nodes":[]}}}}}`
		}),
	})
	var out bytes.Buffer
	command.SetArgs([]string{})
	command.SetOut(&out)
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	assertFeedbackJSON(t, out.Bytes(), `{
		"pr":{"number":17,"url":"https://github.example.com/base/upstream/pull/17","body":"","author":"","review_decision":""},
		"review_summaries":[],
		"summary":{"high":0,"medium":0,"low":0,"bot_comments":0,"resolved":0,"review_bot_feedback":0,"needs_attention":0},
		"feedback":{"high":[],"medium":[],"low":[],"bot":[],"resolved":[]},"action_required":null
	}`)
}

func feedbackTestClient(t *testing.T, response func(*http.Request, map[string]any) string) func(api.ClientOptions) (*api.GraphQLClient, error) {
	t.Helper()
	return func(options api.ClientOptions) (*api.GraphQLClient, error) {
		if options.Host != "github.example.com" {
			t.Fatalf("unexpected client host: %s", options.Host)
		}
		options.AuthToken = "test-token"
		options.LogIgnoreEnv = true
		options.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost || request.URL.String() != "https://github.example.com/api/graphql" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			var payload struct {
				Query     string
				Variables map[string]any
			}
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(payload.Query, "query ") {
				t.Fatalf("expected a read-only query, got %q", payload.Query)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(response(request, payload.Variables))), Request: request}, nil
		})
		return api.NewGraphQLClient(options)
	}
}

func assertFeedbackJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var result, expected any
	if err := json.Unmarshal(got, &result); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("invalid expected JSON: %v", err)
	}
	if !reflect.DeepEqual(result, expected) {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
