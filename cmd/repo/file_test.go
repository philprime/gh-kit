package repo

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/repository"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestFileView(t *testing.T) {
	for _, tc := range []struct {
		name              string
		args              []string
		host, path, query string
		status            int
		writeError        bool
	}{
		{name: "current repository", args: []string{"README.md"}, host: "github.com", path: "/repos/owner/repo/contents/README.md"},
		{name: "ref and escaped path", args: []string{"Sources/a #?%.swift", "--ref", "feature/a & b"}, host: "github.com", path: "/repos/owner/repo/contents/Sources/a%20%23%3F%25.swift", query: "ref=feature%2Fa+%26+b"},
		{name: "repository override", args: []string{"Package.swift", "-R", "other/project"}, host: "github.com", path: "/repos/other/project/contents/Package.swift"},
		{name: "enterprise", args: []string{"Package.swift", "--repo", "https://github.example.com/other/project"}, host: "github.example.com", path: "/api/v3/repos/other/project/contents/Package.swift"},
		{name: "missing file", args: []string{"missing"}, host: "github.com", path: "/repos/owner/repo/contents/missing", status: http.StatusNotFound},
		{name: "output failure", args: []string{"README.md"}, host: "github.com", path: "/repos/owner/repo/contents/README.md", writeError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const content = "first\r\n\x00\x1b[31mlast line"
			requests := 0
			command := newFileViewCmd(dependencies{
				currentRepository: func() (repository.Repository, error) {
					if tc.name == "repository override" || tc.name == "enterprise" {
						t.Fatal("override resolved checkout")
					}
					return repository.Repository{Host: "github.com", Owner: "owner", Name: "repo"}, nil
				},
				newRESTClient: func(options api.ClientOptions) (*api.RESTClient, error) {
					if options.Host != tc.host {
						t.Fatalf("host = %q, want %q", options.Host, tc.host)
					}
					options.AuthToken = "test-token"
					options.LogIgnoreEnv = true
					options.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
						requests++
						if r.Method != "GET" || r.URL.EscapedPath() != tc.path || r.URL.RawQuery != tc.query {
							t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
						}
						if r.Header.Get("Accept") != "application/vnd.github.raw+json" {
							t.Fatalf("unexpected Accept: %s", r.Header.Get("Accept"))
						}
						status, body := tc.status, content
						if status == 0 {
							status = http.StatusOK
						} else {
							body = `{"message":"Not Found"}`
						}
						return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/octet-stream"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
					})
					return api.NewRESTClient(options)
				},
			})
			var out bytes.Buffer
			command.SetOut(&out)
			command.SetErr(io.Discard)
			if tc.writeError {
				command.SetOut(errorWriter{})
			}
			command.SetArgs(tc.args)
			err := command.Execute()
			if tc.status != 0 || tc.writeError {
				if err == nil {
					t.Fatal("expected error")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if out.String() != content {
					t.Fatalf("unexpected content: %q", out.String())
				}
			}
			if requests != 1 {
				t.Fatalf("requests = %d, want 1", requests)
			}
		})
	}
}

func TestFileViewInvalidArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"one", "two"}, {""}, {"README.md", "-R", "invalid"}} {
		command := newFileViewCmd(dependencies{
			currentRepository: func() (repository.Repository, error) {
				t.Fatal("invalid arguments resolved checkout")
				return repository.Repository{}, nil
			},
			newRESTClient: func(api.ClientOptions) (*api.RESTClient, error) {
				t.Fatal("invalid arguments created client")
				return nil, nil
			},
		})
		command.SetArgs(args)
		command.SetOut(io.Discard)
		command.SetErr(io.Discard)
		if err := command.Execute(); err == nil {
			t.Fatalf("expected error for %q", args)
		}
	}
}

func TestFileViewSetupErrors(t *testing.T) {
	for _, stage := range []string{"repository", "client"} {
		t.Run(stage, func(t *testing.T) {
			failure := errors.New("setup failed")
			command := newFileViewCmd(dependencies{
				currentRepository: func() (repository.Repository, error) {
					if stage == "repository" {
						return repository.Repository{}, failure
					}
					return repository.Repository{Host: "github.com", Owner: "owner", Name: "repo"}, nil
				},
				newRESTClient: func(api.ClientOptions) (*api.RESTClient, error) { return nil, failure },
			})
			command.SetArgs([]string{"README.md"})
			command.SetOut(io.Discard)
			command.SetErr(io.Discard)
			if err := command.Execute(); !errors.Is(err, failure) {
				t.Fatalf("expected wrapped setup error, got %v", err)
			}
		})
	}
}
