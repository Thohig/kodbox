// Package github talar med GitHubs REST-API åt en medlem, med
// medlemmens egen token. Inget här sparar något: token kommer in som
// argument och lämnar bara processen i anropet till GitHub.
//
// Uppgifterna om API:et är kontrollerade mot docs.github.com
// 2026-12-27: version 2026-03-10, Authorization: Bearer, Accept
// application/vnd.github+json, och User-Agent krävs.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	apiVersion = "2026-03-10"
	userAgent  = "kodbox"
	maxBody    = 2 << 20
)

var (
	ErrToken    = errors.New("GitHub godtar inte din token. Den kan ha gått ut eller tagits bort")
	ErrDenied   = errors.New("GitHub säger nej: arkivet finns inte, eller så saknar din token behörigheten som behövs")
	ErrRate     = errors.New("GitHub tar inte emot fler anrop just nu, försök igen om en stund")
	ErrInvalid  = errors.New("GitHub godtog inte uppgifterna")
	ErrGitHub   = errors.New("det gick inte att nå GitHub")
	ErrTooLarge = errors.New("svaret från GitHub är för stort för att visas här")
)

// Client når en GitHub-server. API och Web är adresserna utan
// avslutande snedstreck.
type Client struct {
	API  string // https://api.github.com
	Web  string // https://github.com
	HTTP *http.Client
}

func New(api, web string) *Client {
	return &Client{API: strings.TrimRight(api, "/"), Web: strings.TrimRight(web, "/"),
		HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// GitURL är adressen Git hämtar från och skickar till.
func (c *Client) GitURL(repo string) string { return c.Web + "/" + repo + ".git" }

func (c *Client) do(ctx context.Context, token, method, path, accept string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.API+path, body)
	if err != nil {
		return err
	}
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrGitHub // felet från nätet kan innehålla adresser, visa det inte
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return ErrGitHub
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return ErrToken
	case res.StatusCode == http.StatusTooManyRequests,
		res.StatusCode == http.StatusForbidden && res.Header.Get("X-RateLimit-Remaining") == "0":
		return ErrRate
	case res.StatusCode == http.StatusForbidden, res.StatusCode == http.StatusNotFound:
		return ErrDenied
	case res.StatusCode == http.StatusUnprocessableEntity:
		var problem struct {
			Message string `json:"message"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		json.Unmarshal(data, &problem)
		detail := problem.Message
		for _, e := range problem.Errors {
			if e.Message != "" {
				detail = e.Message
			}
		}
		return fmt.Errorf("%w: %s", ErrInvalid, detail)
	case res.StatusCode < 200 || res.StatusCode > 299:
		return fmt.Errorf("%w (svar %d)", ErrGitHub, res.StatusCode)
	case len(data) > maxBody:
		return ErrTooLarge
	}
	switch out := out.(type) {
	case nil:
		return nil
	case *string:
		*out = string(data)
		return nil
	default:
		if err := json.Unmarshal(data, out); err != nil {
			return ErrGitHub
		}
		return nil
	}
}

// User är den som token tillhör.
type User struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

func (c *Client) User(ctx context.Context, token string) (User, error) {
	var u User
	err := c.do(ctx, token, "GET", "/user", "", nil, &u)
	return u, err
}

// Repo är det Kodbox behöver veta om ett arkiv.
type Repo struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
}

func repoPath(repo string) string {
	owner, name, _ := strings.Cut(repo, "/")
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}

func (c *Client) Repo(ctx context.Context, token, repo string) (Repo, error) {
	var r Repo
	err := c.do(ctx, token, "GET", repoPath(repo), "", nil, &r)
	return r, err
}

// Item är ett ärende eller en pull request. De delar nummerserie och
// kommentarer på GitHub.
type Item struct {
	Number  int       `json:"number"`
	Title   string    `json:"title"`
	Body    string    `json:"body"`
	State   string    `json:"state"` // open, closed
	Draft   bool      `json:"draft"`
	Created time.Time `json:"created_at"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	Comments int `json:"comments"`
	// Bara pull requests:
	Merged bool `json:"merged"`
	Head   struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	// I listan över ärenden är en pull request märkt så här.
	PullRequest *struct{} `json:"pull_request,omitempty"`
}

// Comment är en kommentar på ett ärende eller en pull request.
type Comment struct {
	Body    string    `json:"body"`
	Created time.Time `json:"created_at"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
}

const pageSize = "30"

// Pulls listar öppna pull requests, nyast först.
func (c *Client) Pulls(ctx context.Context, token, repo string) ([]Item, error) {
	var list []Item
	err := c.do(ctx, token, "GET", repoPath(repo)+"/pulls?state=open&per_page="+pageSize, "", nil, &list)
	return list, err
}

func (c *Client) Pull(ctx context.Context, token, repo string, number int) (Item, error) {
	var p Item
	err := c.do(ctx, token, "GET", repoPath(repo)+"/pulls/"+strconv.Itoa(number), "", nil, &p)
	return p, err
}

// PullDiff ger ändringarna i en pull request som en diff.
func (c *Client) PullDiff(ctx context.Context, token, repo string, number int) (string, error) {
	var diff string
	err := c.do(ctx, token, "GET", repoPath(repo)+"/pulls/"+strconv.Itoa(number), "application/vnd.github.diff", nil, &diff)
	return diff, err
}

// CreatePull öppnar en pull request från grenen head till grenen base.
func (c *Client) CreatePull(ctx context.Context, token, repo, title, body, head, base string) (Item, error) {
	var p Item
	err := c.do(ctx, token, "POST", repoPath(repo)+"/pulls", "",
		map[string]string{"title": title, "body": body, "head": head, "base": base}, &p)
	return p, err
}

// Issues listar öppna ärenden, nyast först, utan pull requests.
func (c *Client) Issues(ctx context.Context, token, repo string) ([]Item, error) {
	var all []Item
	if err := c.do(ctx, token, "GET", repoPath(repo)+"/issues?state=open&per_page="+pageSize, "", nil, &all); err != nil {
		return nil, err
	}
	list := all[:0]
	for _, item := range all {
		if item.PullRequest == nil {
			list = append(list, item)
		}
	}
	return list, nil
}

func (c *Client) Issue(ctx context.Context, token, repo string, number int) (Item, error) {
	var i Item
	err := c.do(ctx, token, "GET", repoPath(repo)+"/issues/"+strconv.Itoa(number), "", nil, &i)
	return i, err
}

func (c *Client) CreateIssue(ctx context.Context, token, repo, title, body string) (Item, error) {
	var i Item
	err := c.do(ctx, token, "POST", repoPath(repo)+"/issues", "", map[string]string{"title": title, "body": body}, &i)
	return i, err
}

// Comments ger kommentarerna på ett ärende eller en pull request.
func (c *Client) Comments(ctx context.Context, token, repo string, number int) ([]Comment, error) {
	var list []Comment
	err := c.do(ctx, token, "GET", repoPath(repo)+"/issues/"+strconv.Itoa(number)+"/comments?per_page=100", "", nil, &list)
	return list, err
}

func (c *Client) AddComment(ctx context.Context, token, repo string, number int, body string) error {
	return c.do(ctx, token, "POST", repoPath(repo)+"/issues/"+strconv.Itoa(number)+"/comments", "", map[string]string{"body": body}, nil)
}
