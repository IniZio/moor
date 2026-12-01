package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v88/github"

	"github.com/IniZio/moor/internal/domain"
)

// IdentityConfig is the GitHub App's user authorization: its client id and secret, the site people authorize on, and
// the API.
type IdentityConfig struct {
	ClientID, ClientSecret string
	WebURL, APIBase        string
}

// Identity signs people in through the GitHub App's user authorization, the web flow with PKCE and expiring tokens.
type Identity struct {
	cfg  IdentityConfig
	host string
	api  string
	http *http.Client
}

// NewIdentity checks the config and makes no request.
func NewIdentity(cfg IdentityConfig) (*Identity, error) {
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, errors.New("the GitHub sign-in needs the app's client id and client secret")
	}
	web, err := url.Parse(cfg.WebURL)
	if err != nil || web.Host == "" || (web.Scheme != "https" && web.Scheme != "http") {
		return nil, fmt.Errorf("the GitHub address %q is not an http or https URL", cfg.WebURL)
	}
	if api, err := url.Parse(cfg.APIBase); err != nil || api.Host == "" {
		return nil, fmt.Errorf("the GitHub API address %q is not a URL", cfg.APIBase)
	}
	cfg.WebURL = strings.TrimRight(cfg.WebURL, "/")
	return &Identity{cfg: cfg, host: web.Host, api: strings.TrimRight(cfg.APIBase, "/") + "/", http: &http.Client{Timeout: apiTimeout}}, nil
}

func (i *Identity) AuthorizeURL(state, challenge string) string {
	q := url.Values{"client_id": {i.cfg.ClientID}, "state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	return i.cfg.WebURL + "/login/oauth/authorize?" + q.Encode()
}

func (i *Identity) Exchange(ctx context.Context, code, verifier string) (domain.UserTokens, error) {
	return i.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}})
}

func (i *Identity) Refresh(ctx context.Context, t domain.UserTokens) (domain.UserTokens, error) {
	return i.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}})
}

// tokenAnswer is GitHub's answer at the token endpoint, which carries a refusal in error with status 200.
type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	RefreshIn    int64  `json:"refresh_token_expires_in"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

func (i *Identity) token(ctx context.Context, form url.Values) (domain.UserTokens, error) {
	form.Set("client_id", i.cfg.ClientID)
	form.Set("client_secret", i.cfg.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.cfg.WebURL+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return domain.UserTokens{}, fmt.Errorf("github token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := i.http.Do(req)
	if err != nil {
		return domain.UserTokens{}, fmt.Errorf("github token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var a tokenAnswer
	if resp.StatusCode != http.StatusOK {
		return domain.UserTokens{}, fmt.Errorf("github token request: status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return domain.UserTokens{}, fmt.Errorf("github token answer: %w", err)
	}
	if a.Error == "authorization_pending" || a.Error == "slow_down" {
		return domain.UserTokens{}, domain.ErrDevicePending
	}
	if a.Error != "" || a.AccessToken == "" {
		return domain.UserTokens{}, fmt.Errorf("github %s %s: %w", a.Error, a.Description, domain.ErrTokenRefused)
	}
	return domain.UserTokens{
		Access: a.AccessToken, Refresh: a.RefreshToken,
		AccessLife: time.Duration(a.ExpiresIn) * time.Second, RefreshLife: time.Duration(a.RefreshIn) * time.Second,
	}, nil
}

// DeviceStart asks GitHub for a device code; the app must have device flow on.
func (i *Identity) DeviceStart(ctx context.Context) (domain.Device, error) {
	form := url.Values{"client_id": {i.cfg.ClientID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.cfg.WebURL+"/login/device/code", strings.NewReader(form.Encode()))
	if err != nil {
		return domain.Device{}, fmt.Errorf("github device code: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := i.http.Do(req)
	if err != nil {
		return domain.Device{}, fmt.Errorf("github device code: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var a struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		VerifyURI  string `json:"verification_uri"`
		ExpiresIn  int64  `json:"expires_in"`
		Interval   int64  `json:"interval"`
		Error      string `json:"error"`
	}
	if resp.StatusCode != http.StatusOK {
		return domain.Device{}, fmt.Errorf("github device code: status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return domain.Device{}, fmt.Errorf("github device code answer: %w", err)
	}
	if a.DeviceCode == "" {
		return domain.Device{}, fmt.Errorf("github device code refused: %s", a.Error)
	}
	return domain.Device{
		Code: a.DeviceCode, UserCode: a.UserCode, VerifyURL: a.VerifyURI,
		Interval: time.Duration(a.Interval) * time.Second, ExpiresIn: time.Duration(a.ExpiresIn) * time.Second,
	}, nil
}

func (i *Identity) DevicePoll(ctx context.Context, d domain.Device) (domain.UserTokens, error) {
	return i.token(ctx, url.Values{"grant_type": {deviceGrant}, "device_code": {d.Code}})
}

const deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

// Revoke revokes the access token, as the app, with its client id and secret. A token already gone is no error.
func (i *Identity) Revoke(ctx context.Context, t domain.UserTokens) error {
	c, err := i.client(&github.BasicAuthTransport{Username: i.cfg.ClientID, Password: i.cfg.ClientSecret})
	if err != nil {
		return err
	}
	resp, err := c.Authorizations.Revoke(ctx, i.cfg.ClientID, t.Access)
	if err != nil && (resp == nil || resp.StatusCode != http.StatusNotFound) {
		return fmt.Errorf("revoke the github token: %w", err)
	}
	return nil
}

func (i *Identity) Me(ctx context.Context, token string) (domain.ForgeAccount, error) {
	c, err := i.client(nil, github.WithAuthToken(token))
	if err != nil {
		return domain.ForgeAccount{}, err
	}
	u, _, err := c.Users.Get(ctx, "")
	if err != nil {
		return domain.ForgeAccount{}, fmt.Errorf("read the github user: %w", err)
	}
	return domain.ForgeAccount{Host: i.host, ID: strconv.FormatInt(u.GetID(), 10), Login: u.GetLogin(), Name: u.GetName()}, nil
}

func (i *Identity) Name() string { return "GitHub" }

// Repositories lists every repository the token reaches through the app's installations, with whether it may push.
func (i *Identity) Repositories(ctx context.Context, token string) ([]domain.RepoAccess, error) {
	c, err := i.client(nil, github.WithAuthToken(token))
	if err != nil {
		return nil, err
	}
	var out []domain.RepoAccess
	for inst, err := range c.Apps.ListUserInstallationsIter(ctx, &github.ListOptions{PerPage: listPage}) {
		if err != nil {
			return nil, fmt.Errorf("list the installations: %w", err)
		}
		if out, err = userRepos(ctx, c, inst.GetID(), out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func userRepos(ctx context.Context, c *github.Client, inst int64, out []domain.RepoAccess) ([]domain.RepoAccess, error) {
	for r, err := range c.Apps.ListUserReposIter(ctx, inst, &github.ListOptions{PerPage: listPage}) {
		if err != nil {
			return nil, fmt.Errorf("list the repositories of installation %d: %w", inst, err)
		}
		repo, err := domain.ParseRepo(r.GetFullName())
		if err != nil {
			return nil, fmt.Errorf("installation %d lists a repository GitHub named oddly: %w", inst, err)
		}
		p := r.GetPermissions()
		out = append(out, domain.RepoAccess{Repo: repo, Push: p.GetPush() || p.GetMaintain() || p.GetAdmin()})
	}
	return out, nil
}

func (i *Identity) client(tr http.RoundTripper, opts ...github.ClientOptionsFunc) (*github.Client, error) {
	if tr == nil {
		tr = http.DefaultTransport
	}
	opts = append([]github.ClientOptionsFunc{github.WithHTTPClient(&http.Client{Transport: tr, Timeout: apiTimeout}), github.WithURLs(&i.api, &i.api)}, opts...)
	c, err := github.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("github client: %w", err)
	}
	return c, nil
}
