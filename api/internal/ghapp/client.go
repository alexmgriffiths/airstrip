package ghapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const apiBase = "https://api.github.com"

// Client talks to GitHub as a GitHub App: it mints app JWTs, exchanges them
// for installation tokens, and uses those to read repositories.
type Client struct {
	appID      string
	key        *rsa.PrivateKey
	org        string
	http       *http.Client
	now        func() time.Time
	baseURL    string
	mu         sync.Mutex
	tokens     map[int64]cachedToken
	installID  int64
	installURL string
}

type cachedToken struct {
	token   string
	expires time.Time
}

// New returns a client, or an error if the private key is unparseable. A
// client with an empty app id is allowed (Configured() == false) so the
// control plane can boot before the GitHub App exists.
func New(appID, privateKeyPEM, org string) (*Client, error) {
	c := &Client{
		appID:   appID,
		org:     org,
		http:    &http.Client{Timeout: 20 * time.Second},
		now:     time.Now,
		baseURL: apiBase,
		tokens:  map[int64]cachedToken{},
	}
	if strings.TrimSpace(privateKeyPEM) == "" {
		return c, nil
	}
	key, err := parseKey(privateKeyPEM)
	if err != nil {
		return nil, err
	}
	c.key = key
	return c, nil
}

func (c *Client) Configured() bool { return c.appID != "" && c.key != nil }

func parseKey(pemText string) (*rsa.PrivateKey, error) {
	// SSM flattens newlines in some paste paths; tolerate the escaped form.
	pemText = strings.ReplaceAll(pemText, `\n`, "\n")
	block, _ := pem.Decode([]byte(pemText))
	if block == nil {
		return nil, errors.New("GITHUB_APP_PRIVATE_KEY is not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse private key: %w", err)
	}
	rsaKey, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not RSA")
	}
	return rsaKey, nil
}

// appJWT builds the RS256 JWT GitHub requires for app-level endpoints.
func (c *Client) appJWT() (string, error) {
	if !c.Configured() {
		return "", errors.New("GitHub App not configured")
	}
	now := c.now()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": c.appID,
	})
	signing := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string { return fmt.Sprintf("github: %d %s", e.Status, e.Message) }

func (c *Client) do(ctx context.Context, method, path, bearer string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "runway-control-plane")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		var ge struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &ge)
		return &apiError{Status: resp.StatusCode, Message: ge.Message}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// --- installations ---------------------------------------------------------

type Installation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
	HTMLURL string `json:"html_url"`
}

// OrgInstallation finds the installation on the configured org. The result
// is cached; call ResetInstallation after an installation webhook.
func (c *Client) OrgInstallation(ctx context.Context) (int64, error) {
	c.mu.Lock()
	if c.installID != 0 {
		id := c.installID
		c.mu.Unlock()
		return id, nil
	}
	c.mu.Unlock()

	jwt, err := c.appJWT()
	if err != nil {
		return 0, err
	}
	var installs []Installation
	if err := c.do(ctx, http.MethodGet, "/app/installations?per_page=100", jwt, nil, &installs); err != nil {
		return 0, err
	}
	for _, in := range installs {
		if strings.EqualFold(in.Account.Login, c.org) {
			c.mu.Lock()
			c.installID = in.ID
			c.mu.Unlock()
			return in.ID, nil
		}
	}
	return 0, ErrNotInstalled
}

var ErrNotInstalled = errors.New("the GitHub App is not installed on the organization")

func (c *Client) ResetInstallation() {
	c.mu.Lock()
	c.installID = 0
	c.mu.Unlock()
}

// InstallationToken returns a token valid for at least five more minutes.
func (c *Client) InstallationToken(ctx context.Context, installationID int64) (string, error) {
	c.mu.Lock()
	if t, ok := c.tokens[installationID]; ok && c.now().Before(t.expires.Add(-5*time.Minute)) {
		c.mu.Unlock()
		return t.token, nil
	}
	c.mu.Unlock()

	jwt, err := c.appJWT()
	if err != nil {
		return "", err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := c.do(ctx, http.MethodPost, "/app/installations/"+strconv.FormatInt(installationID, 10)+"/access_tokens", jwt, map[string]any{}, &out); err != nil {
		return "", err
	}
	c.mu.Lock()
	c.tokens[installationID] = cachedToken{token: out.Token, expires: out.ExpiresAt}
	c.mu.Unlock()
	return out.Token, nil
}

// FreshInstallationToken always mints a new token. Used for builds so each
// build gets a token whose one-hour lifetime starts now.
func (c *Client) FreshInstallationToken(ctx context.Context, installationID int64) (string, error) {
	c.mu.Lock()
	delete(c.tokens, installationID)
	c.mu.Unlock()
	return c.InstallationToken(ctx, installationID)
}

// InstallURL is where a user goes to install the app on the org. Requires
// the app slug, fetched once from GET /app.
func (c *Client) InstallURL(ctx context.Context) string {
	c.mu.Lock()
	cached := c.installURL
	c.mu.Unlock()
	if cached != "" {
		return cached
	}
	if !c.Configured() {
		return ""
	}
	jwt, err := c.appJWT()
	if err != nil {
		return ""
	}
	var app struct {
		Slug string `json:"slug"`
	}
	if err := c.do(ctx, http.MethodGet, "/app", jwt, nil, &app); err != nil || app.Slug == "" {
		return ""
	}
	u := "https://github.com/apps/" + app.Slug + "/installations/new"
	c.mu.Lock()
	c.installURL = u
	c.mu.Unlock()
	return u
}

// --- repositories ----------------------------------------------------------

type Repo struct {
	ID            int64     `json:"id"`
	FullName      string    `json:"full_name"`
	Name          string    `json:"name"`
	Private       bool      `json:"private"`
	DefaultBranch string    `json:"default_branch"`
	PushedAt      time.Time `json:"pushed_at"`
	Archived      bool      `json:"archived"`
}

// ListRepos returns every repository the installation can see.
func (c *Client) ListRepos(ctx context.Context, installationID int64) ([]Repo, error) {
	token, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	var all []Repo
	for page := 1; page <= 20; page++ {
		var out struct {
			Repositories []Repo `json:"repositories"`
		}
		if err := c.do(ctx, http.MethodGet, "/installation/repositories?per_page=100&page="+strconv.Itoa(page), token, nil, &out); err != nil {
			return nil, err
		}
		for _, r := range out.Repositories {
			if !r.Archived {
				all = append(all, r)
			}
		}
		if len(out.Repositories) < 100 {
			break
		}
	}
	return all, nil
}

func (c *Client) GetRepo(ctx context.Context, installationID, repoID int64) (Repo, error) {
	token, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return Repo{}, err
	}
	var r Repo
	err = c.do(ctx, http.MethodGet, "/repositories/"+strconv.FormatInt(repoID, 10), token, nil, &r)
	return r, err
}

// Head is the tip commit of a branch.
type Head struct {
	SHA     string
	Message string
}

func (c *Client) BranchHead(ctx context.Context, installationID int64, fullName, branch string) (Head, error) {
	token, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return Head{}, err
	}
	var out struct {
		Commit struct {
			SHA    string `json:"sha"`
			Commit struct {
				Message string `json:"message"`
			} `json:"commit"`
		} `json:"commit"`
	}
	if err := c.do(ctx, http.MethodGet, "/repos/"+fullName+"/branches/"+url.PathEscape(branch), token, nil, &out); err != nil {
		return Head{}, err
	}
	return Head{SHA: out.Commit.SHA, Message: firstLine(out.Commit.Commit.Message)}, nil
}

// ContentEntry is one entry from the contents API.
type ContentEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"` // "file" | "dir"
}

// ListDir returns the entries of a directory at a ref.
func (c *Client) ListDir(ctx context.Context, installationID int64, fullName, ref, dir string) ([]ContentEntry, error) {
	token, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	path := "/repos/" + fullName + "/contents/" + strings.TrimPrefix(dir, "/")
	path = strings.TrimSuffix(path, "/") + "?ref=" + url.QueryEscape(ref)
	var out []ContentEntry
	if err := c.do(ctx, http.MethodGet, path, token, nil, &out); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	return out, nil
}

// ReadFile returns a file's contents at a ref (files up to 1 MiB).
func (c *Client) ReadFile(ctx context.Context, installationID int64, fullName, ref, path string) ([]byte, error) {
	token, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	var out struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	p := "/repos/" + fullName + "/contents/" + strings.TrimPrefix(path, "/") + "?ref=" + url.QueryEscape(ref)
	if err := c.do(ctx, http.MethodGet, p, token, nil, &out); err != nil {
		return nil, err
	}
	if out.Encoding != "base64" {
		return nil, fmt.Errorf("unexpected encoding %q", out.Encoding)
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
