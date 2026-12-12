package deploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type githubAsset struct {
	Name   string `json:"name"`
	ID     int64  `json:"id"`
	Digest string `json:"digest"`
	URL    string `json:"browser_download_url"`
}

type githubRelease struct {
	Tag    string        `json:"tag_name"`
	Assets []githubAsset `json:"assets"`
}

type releaseKey struct{ repo, version string }

type releaseResolver struct {
	client   *http.Client
	resolved map[releaseKey]githubRelease
}

func newReleaseResolver() *releaseResolver {
	return &releaseResolver{client: &http.Client{Timeout: 2 * time.Minute}, resolved: make(map[releaseKey]githubRelease)}
}

// get resolves one policy once in a build. A new build starts with an empty resolver.
func (r *releaseResolver) get(repo, version string) (githubRelease, error) {
	key := releaseKey{strings.ToLower(repo), version}
	if rel, ok := r.resolved[key]; ok {
		return rel, nil
	}
	var rel githubRelease
	ref := "latest"
	if version != "latest" {
		ref = "tags/" + url.PathEscape(strings.TrimPrefix(version, "tag:"))
	}
	endpoint := "https://api.github.com/repos/" + repo + "/releases/" + ref
	if err := r.readRelease(endpoint, &rel); err != nil {
		return rel, fmt.Errorf("GitHub release %s %s: %w", repo, ref, err)
	}
	if rel.Tag == "" || (version != "latest" && rel.Tag != strings.TrimPrefix(version, "tag:")) {
		return rel, fmt.Errorf("GitHub release %s %s returned unexpected tag %q", repo, ref, rel.Tag)
	}
	r.resolved[key] = rel
	return rel, nil
}

func (r *releaseResolver) readRelease(endpoint string, rel *githubRelease) error {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(rel)
}
