package identity

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/jflatten/ShiftBox/internal/template"
)

// ReadProjectConfig binds immutable Bitbucket source evidence to the owner's current grant.
func (b *Bitbucket) ReadProjectConfig(ctx context.Context, owner, repository, ref, path string) (GitHubOriginConfig, error) {
	canonical, ok := template.BitbucketRepository(repository)
	if !ok || !template.ValidSource(canonical, path) || !template.ValidRepositoryRef(ref) || len(path) > 2048 {
		return GitHubOriginConfig{}, errBitbucketOrigin
	}
	token, version, err := b.RepositoryToken(ctx, owner, canonical)
	if err != nil {
		return GitHubOriginConfig{}, err
	}
	observed, err := readBitbucketConfig(ctx, b.client, token, canonical, ref, path)
	if err != nil {
		return GitHubOriginConfig{}, err
	}
	if err = b.CheckAuthorizationVersion(ctx, owner, version); err != nil {
		return GitHubOriginConfig{}, err
	}
	observed.AuthorizationVersion = version
	return observed, nil
}

var errBitbucketOrigin = errors.New("could not verify Bitbucket source")
var errBitbucketRefMissing = errors.New("Bitbucket reference not found")

type bitbucketOriginReader struct {
	client      *http.Client
	base, token string
}

func readBitbucketConfig(ctx context.Context, client *http.Client, token, canonical, ref, path string) (GitHubOriginConfig, error) {
	name := strings.TrimSuffix(strings.TrimPrefix(canonical, "https://bitbucket.org/"), ".git")
	r := bitbucketOriginReader{client: client, token: token, base: "https://api.bitbucket.org/2.0/repositories/" + name}
	revision, err := r.revision(ctx, ref)
	if err != nil {
		return GitHubOriginConfig{}, err
	}
	source := "/src/" + revision
	parts := strings.Split(path, "/")
	var size int64
	for i, part := range parts {
		source += "/" + url.PathEscape(part)
		var meta struct {
			Type, Path string
			Commit     struct{ Hash string }
			Size       *int64
			Attributes []string
		}
		if err = r.json(ctx, source+"?format=meta", &meta); err != nil {
			return GitHubOriginConfig{}, err
		}
		if meta.Path != strings.Join(parts[:i+1], "/") || meta.Commit.Hash != revision {
			return GitHubOriginConfig{}, errBitbucketOrigin
		}
		if i < len(parts)-1 {
			if meta.Type != "commit_directory" {
				return GitHubOriginConfig{}, errBitbucketOrigin
			}
			continue
		}
		if meta.Type != "commit_file" || meta.Size == nil || *meta.Size < 0 || *meta.Size > githubOriginConfigLimit {
			return GitHubOriginConfig{}, errBitbucketOrigin
		}
		for _, attr := range meta.Attributes {
			if attr != "executable" {
				return GitHubOriginConfig{}, errBitbucketOrigin
			}
		}
		size = *meta.Size
	}
	data, err := r.get(ctx, source, githubOriginConfigLimit)
	if err != nil || int64(len(data)) != size {
		return GitHubOriginConfig{}, errBitbucketOrigin
	}
	return GitHubOriginConfig{Repository: canonical, Revision: revision, ConfigSHA256: fmt.Sprintf("%x", sha256.Sum256(data))}, nil
}

func (r bitbucketOriginReader) revision(ctx context.Context, ref string) (string, error) {
	if githubObjectID.MatchString(ref) {
		return ref, nil
	}
	if ref == "" {
		var repo struct {
			MainBranch struct{ Name string } `json:"mainbranch"`
		}
		if err := r.json(ctx, "", &repo); err != nil {
			return "", err
		}
		if repo.MainBranch.Name == "" || !template.ValidRepositoryRef(repo.MainBranch.Name) {
			return "", errBitbucketOrigin
		}
		return r.ref(ctx, "branches", repo.MainBranch.Name)
	}
	if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return r.ref(ctx, "branches", branch)
	}
	if tag, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		return r.ref(ctx, "tags", tag)
	}
	hash, err := r.ref(ctx, "branches", ref)
	if errors.Is(err, errBitbucketRefMissing) {
		return r.ref(ctx, "tags", ref)
	}
	return hash, err
}

func (r bitbucketOriginReader) ref(ctx context.Context, kind, name string) (string, error) {
	var ref struct{ Target struct{ Type, Hash string } }
	if err := r.json(ctx, "/refs/"+kind+"/"+url.PathEscape(name), &ref); err != nil {
		return "", err
	}
	if ref.Target.Type != "commit" || !githubObjectID.MatchString(ref.Target.Hash) {
		return "", errBitbucketOrigin
	}
	return ref.Target.Hash, nil
}
func (r bitbucketOriginReader) json(ctx context.Context, path string, out any) error {
	data, err := r.get(ctx, path, githubOriginMetadataLimit)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, out) != nil {
		return errBitbucketOrigin
	}
	return nil
}
func (r bitbucketOriginReader) get(ctx context.Context, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+path, nil)
	if err != nil {
		return nil, errBitbucketOrigin
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, errBitbucketOrigin
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errBitbucketRefMissing
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errBitbucketOrigin
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errBitbucketOrigin
	}
	return data, nil
}
