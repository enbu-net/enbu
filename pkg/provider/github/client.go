package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/provider"
)

// defaultBaseURL is GitHub's REST API root.
const defaultBaseURL = "https://api.github.com/"

// maxUserBody bounds the /user response: it is a small JSON object.
const maxUserBody = 1 << 20

type Client struct {
	token   string
	http    *http.Client
	baseURL string
}

// apiBaseURL is overridden with -ldflags only by local E2E builds.
var apiBaseURL string

func NewClient(token string) *Client {
	return newClient(token, &http.Client{Timeout: time.Minute}, apiBaseURL)
}

func newClient(token string, httpClient *http.Client, baseURL string) *Client {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	return &Client{token: token, http: httpClient, baseURL: baseURL}
}

// GetUser returns the user the token belongs to.
func (c *Client) GetUser(ctx context.Context) (*provider.User, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"user", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get the GitHub user: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get the GitHub user: %s", resp.Status)
	}
	var user provider.User
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxUserBody)).Decode(&user); err != nil {
		return nil, fmt.Errorf("read the GitHub user: %w", err)
	}
	if user.ID == 0 || user.Login == "" {
		return nil, errors.New("read the GitHub user: no id or login")
	}
	return &user, nil
}
