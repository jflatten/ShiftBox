package identity

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type bitbucketOriginTransport func(*http.Request) (*http.Response, error)

func (f bitbucketOriginTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Verify a branch with a slash resolves to one commit and linked files cannot publish a cached build.
func TestBitbucketOriginVerifiedConfig(t *testing.T) {
	hash := strings.Repeat("a", 40)
	const path = ".devcontainer/devcontainer.json"
	for _, linked := range []bool{false, true} {
		rawReads := 0
		client := &http.Client{Transport: bitbucketOriginTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "api.bitbucket.org" || r.Header.Get("Authorization") != "Bearer test" {
				t.Fatalf("unexpected origin request to %s", r.URL.Host)
			}
			var body string
			switch {
			case strings.HasSuffix(r.URL.EscapedPath(), "/refs/branches/feature%2Fdemo"):
				body = fmt.Sprintf(`{"target":{"type":"commit","hash":%q}}`, hash)
			case r.URL.Query().Get("format") == "meta":
				kind, p := "commit_directory", ".devcontainer"
				if strings.HasSuffix(r.URL.Path, path) {
					kind, p = "commit_file", path
				}
				attrs := "[]"
				if linked && kind == "commit_file" {
					attrs = `["link"]`
				}
				body = fmt.Sprintf(`{"type":%q,"path":%q,"commit":{"hash":%q},"size":2,"attributes":%s}`, kind, p, hash, attrs)
			case strings.HasSuffix(r.URL.Path, "/src/"+hash+"/"+path):
				body = "{}"
				rawReads++
			default:
				t.Fatalf("unexpected request %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})}
		observed, err := readBitbucketConfig(context.Background(), client, "test", "https://bitbucket.org/team/repo.git", "feature/demo", path)
		if linked {
			if err == nil || rawReads != 0 {
				t.Errorf("linked config read %d times, error %v; want rejection", rawReads, err)
			}
			continue
		}
		if err != nil || observed.Revision != hash || observed.ConfigSHA256 != "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a" {
			t.Errorf("origin = %+v, %v; want verified commit and config digest", observed, err)
		}
	}
}
