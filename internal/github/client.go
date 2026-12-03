package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	BaseURL, Token string
	HTTP           *http.Client
}
type Repository struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}
type Commit struct {
	SHA        string `json:"sha"`
	CommitData struct {
		Message string `json:"message"`
		Author  struct {
			Name string    `json:"name"`
			Date time.Time `json:"date"`
		} `json:"author"`
	} `json:"commit"`
}
type Tree struct {
	SHA       string      `json:"sha"`
	URL       string      `json:"url"`
	Tree      []TreeEntry `json:"tree"`
	Truncated bool        `json:"truncated"`
}
type TreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}
type Content struct {
	Content     string `json:"content"`
	Encoding    string `json:"encoding"`
	Size        int64  `json:"size"`
	SHA         string `json:"sha"`
	DownloadURL string `json:"download_url"`
}
type Blob struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	Size     int64  `json:"size"`
	SHA      string `json:"sha"`
}

func New(base, token string, timeout time.Duration) *Client {
	return &Client{BaseURL: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Timeout: timeout}}
}
func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.getLimit(ctx, path, out, 16<<20)
}
func (c *Client) getLimit(ctx context.Context, path string, out any, limit int64) error {
	u := c.BaseURL + path
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if e != nil {
		return e
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "sngvy-intel/0.1")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, e := c.HTTP.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("GitHub API %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out)
}
func (c *Client) Repo(ctx context.Context, owner, repo string) (Repository, error) {
	var v Repository
	e := c.get(ctx, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo), &v)
	return v, e
}
func (c *Client) Commits(ctx context.Context, owner, repo, branch string, perPage int) ([]Commit, error) {
	return c.CommitsPage(ctx, owner, repo, branch, perPage, 1)
}
func (c *Client) CommitsPage(ctx context.Context, owner, repo, branch string, perPage, page int) ([]Commit, error) {
	if perPage < 1 || perPage > 100 {
		perPage = 100
	}
	if page < 1 {
		page = 1
	}
	var v []Commit
	p := url.Values{"sha": {branch}, "per_page": {fmt.Sprint(perPage)}, "page": {fmt.Sprint(page)}}
	e := c.get(ctx, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/commits?"+p.Encode(), &v)
	return v, e
}

const (
	maxTreeEntries = 1_000_000
	maxTreeDepth   = 128
)

func (c *Client) Tree(ctx context.Context, owner, repo, sha string) (Tree, error) {
	root, err := c.getTree(ctx, owner, repo, sha, true)
	if err != nil {
		return Tree{}, err
	}
	if !root.Truncated {
		return root, nil
	}
	if root.SHA == "" {
		return Tree{}, fmt.Errorf("GitHub returned a truncated tree without its root SHA")
	}

	// GitHub may truncate recursive trees for large repositories. Rebuild the
	// complete path list by walking non-recursive tree objects. Never mix the
	// partial recursive response into the result.
	complete := Tree{SHA: root.SHA, URL: root.URL, Tree: make([]TreeEntry, 0, len(root.Tree))}
	visited := make(map[string]bool)
	var walk func(treeSHA, prefix string, depth int) error
	walk = func(treeSHA, prefix string, depth int) error {
		if depth > maxTreeDepth {
			return fmt.Errorf("Git tree nesting exceeds safety limit (%d)", maxTreeDepth)
		}
		visitKey := treeSHA + "\x00" + prefix
		if visited[visitKey] {
			return nil
		}
		visited[visitKey] = true
		node, err := c.getTree(ctx, owner, repo, treeSHA, false)
		if err != nil {
			return fmt.Errorf("load non-recursive tree %s: %w", treeSHA, err)
		}
		if node.Truncated {
			return fmt.Errorf("non-recursive tree %s is also truncated; GitHub tree limit prevents complete traversal", treeSHA)
		}
		for _, entry := range node.Tree {
			if entry.Path == "" {
				return fmt.Errorf("GitHub returned an empty path in tree %s", treeSHA)
			}
			if prefix != "" {
				entry.Path = prefix + "/" + entry.Path
			}
			if entry.Type == "tree" {
				if entry.SHA == "" {
					return fmt.Errorf("tree entry %q has no SHA", entry.Path)
				}
				if err := walk(entry.SHA, entry.Path, depth+1); err != nil {
					return err
				}
				continue
			}
			complete.Tree = append(complete.Tree, entry)
			if len(complete.Tree) > maxTreeEntries {
				return fmt.Errorf("Git tree exceeds safety limit (%d entries)", maxTreeEntries)
			}
		}
		return nil
	}
	if err := walk(root.SHA, "", 0); err != nil {
		return Tree{}, err
	}
	return complete, nil
}

func (c *Client) getTree(ctx context.Context, owner, repo, sha string, recursive bool) (Tree, error) {
	var tree Tree
	endpoint := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/git/trees/" + url.PathEscape(sha)
	if recursive {
		endpoint += "?recursive=1"
	}
	if err := c.get(ctx, endpoint, &tree); err != nil {
		return Tree{}, err
	}
	return tree, nil
}
func (c *Client) Blob(ctx context.Context, owner, repo, sha string) (Blob, error) {
	var v Blob
	// GitHub's Git Blob API supports blobs up to 100 MiB; the JSON/base64
	// envelope is larger than the raw object, so allow a bounded 140 MiB response.
	e := c.getLimit(ctx, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/git/blobs/"+url.PathEscape(sha), &v, 140<<20)
	return v, e
}
func (c *Client) File(ctx context.Context, owner, repo, path, ref string) (Content, error) {
	var v Content
	p := url.Values{"path": {path}, "ref": {ref}}
	escapedParts := make([]string, 0, len(strings.Split(strings.TrimLeft(path, "/"), "/")))
	for _, part := range strings.Split(strings.TrimLeft(path, "/"), "/") {
		escapedParts = append(escapedParts, url.PathEscape(part))
	}
	e := c.get(ctx, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/contents/"+strings.Join(escapedParts, "/")+"?"+p.Encode(), &v)
	return v, e
}
