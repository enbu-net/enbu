package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func (c *deviceFlowClient) requestDeviceCode(
	ctx context.Context,
	clientID string,
) (*deviceCodeResponse, error) {
	var response deviceCodeResponse
	if err := c.postForm(ctx, c.deviceCodeURL, url.Values{
		"client_id": {clientID},
		"scope":     {c.scopes()},
	}, &response); err != nil {
		return nil, fmt.Errorf("requesting device code: %w", err)
	}
	if response.DeviceCode == "" || len(response.DeviceCode) > maxDeviceValueSize ||
		response.UserCode == "" || len(response.UserCode) > 64 ||
		response.VerificationURI != githubDeviceURL ||
		response.ExpiresIn <= 0 || response.ExpiresIn > 3600 ||
		response.Interval <= 0 || response.Interval > 300 {
		return nil, errors.New("requesting device code: invalid response")
	}
	return &response, nil
}

func (c *deviceFlowClient) requestToken(
	ctx context.Context,
	clientID, deviceCode string,
) (*deviceTokenResponse, error) {
	var response deviceTokenResponse
	if err := c.postForm(ctx, c.tokenURL, url.Values{
		"client_id":   {clientID},
		"device_code": {deviceCode},
		"grant_type":  {deviceGrantType},
	}, &response); err != nil {
		return nil, fmt.Errorf("polling for device token: %w", err)
	}
	if len(response.Error) > 256 || len(response.ErrorDescription) > maxDeviceValueSize ||
		len(response.ErrorURI) > maxDeviceValueSize {
		return nil, errors.New("polling for device token: invalid response")
	}
	return &response, nil
}

func (c *deviceFlowClient) postForm(
	ctx context.Context,
	endpoint string,
	values url.Values,
	result any,
) error {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		endpoint,
		strings.NewReader(values.Encode()),
	)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() == nil && IsNetworkFailure(err) {
			// No answer from GitHub: the person can check the connection and retry.
			return apperr.Wrap(apperr.CodeNetworkUnreachable, "reach GitHub", err, nil)
		}
		return err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return decodeJSON(resp, result)
}

func newHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func validateToken(token deviceTokenResponse, requested string) error {
	if token.AccessToken == "" || len(token.AccessToken) > 2048 {
		return errors.New("invalid access token")
	}
	if !strings.EqualFold(token.TokenType, "bearer") {
		return errors.New("unsupported token type")
	}
	if len(token.Scope) > 4096 {
		return errors.New("invalid scope")
	}
	got := make(map[string]bool)
	for scope := range strings.FieldsFuncSeq(token.Scope, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	}) {
		got[scope] = true
	}
	// GitHub may normalize read away if write was also granted. Only the
	// transient prune flow can accept both write and delete.
	if requested == pruneScopes && got[packageWriteScope] {
		got[packageReadScope] = true
		delete(got, packageWriteScope)
	}
	for required := range strings.FieldsSeq(requested) {
		if !got[required] {
			return fmt.Errorf("missing required scope %q", required)
		}
		delete(got, required)
	}
	// GitHub may spell out the read permission implied by write.
	if requested == deviceScopes {
		delete(got, packageReadScope)
	}
	if len(got) != 0 {
		return apperr.New(apperr.CodeAuthExtraScopes, "GitHub granted unexpected permissions; revoke the previous app grant in GitHub and retry", nil)
	}
	return nil
}

func decodeJSON(resp *http.Response, result any) error {
	defer func() { _ = resp.Body.Close() }()
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errors.New("invalid response content type")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return errors.New("reading response")
	}
	if len(data) > maxResponseBytes {
		return errors.New("response body is too large")
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return errors.New("invalid JSON response")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("invalid JSON response")
	}
	return nil
}
