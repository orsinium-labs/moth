package moth

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/orsinium-labs/fhires/fhires"
)

// HTTP error returned by the FHIR API.
type Error struct {
	// HTTP status code. For example, "200".
	StatusCode int
	// HTTP status. For example, "200 OK".
	Status string
	// Response body.
	Body string
	// Parsed response body (if it can be parsed).
	Outcome *fhires.OperationOutcome
}

// Try converting [error] into [Error].
func AsError(err error) *Error {
	parsed, ok := err.(Error)
	if ok {
		return &parsed
	}
	return nil
}

// Error implements [error].
func (e Error) Error() string {
	if e.Outcome != nil {
		if len(e.Outcome.Issue) != 0 {
			issue := e.Outcome.Issue[0]
			if issue.Details != nil && issue.Details.Text != nil {
				return *issue.Details.Text
			}
		}
	}
	if e.Body != "" && len(e.Body) <= 140 {
		return e.Body
	}
	return "unexpected HTTP status: " + e.Status
}

var _ error = Error{}

type Client struct {
	BaseURL *url.URL
	Bearer  string
	HTTP    *http.Client
}

// Read the current state of the resource.
func (c *Client) Read[R fhires.IResource](ctx context.Context, id string) (*R, error) {
	var result R
	url := result.ResourceType() + "/" + id
	req, err := c.initRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	err = c.sendRequest(req, &result)
	if err != nil {
		return nil, err
	}
	base := result.GetBaseResource()
	if base.ID == nil {
		return nil, errors.New("the response resource has no ID")
	}
	if *base.ID != id {
		return nil, fmt.Errorf("ID mismatch: requested %s, received %s", id, *base.ID)
	}
	return &result, nil
}

// Read the state of a specific version of the resource.
func (c *Client) VRead[R fhires.IResource](ctx context.Context, id, vid string) (*R, error) {
	var result R
	url := result.ResourceType() + "/" + id + "/_history/" + vid
	req, err := c.initRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	err = c.sendRequest(req, &result)
	if err != nil {
		return nil, err
	}
	base := result.GetBaseResource()
	if base.ID == nil {
		return nil, errors.New("the response resource has no ID")
	}
	if *base.ID != id {
		return nil, fmt.Errorf("ID mismatch: requested %s, received %s", id, *base.ID)
	}
	return &result, nil
}

// Delete the given resource.
//
// The result may be "nil, nil" if the server returned "204 No Content".
func (c *Client) Delete[R fhires.IResource](ctx context.Context, id string) (*R, error) {
	var result R
	url := result.ResourceType() + "/" + id
	req, err := c.initRequest(ctx, http.MethodDelete, url, nil)
	if err != nil {
		return nil, err
	}
	err = c.sendRequest(req, &result)
	if err != nil {
		return nil, err
	}
	base := result.GetBaseResource()
	if base.ID == nil {
		return nil, nil
	}
	if *base.ID != id {
		return nil, fmt.Errorf("ID mismatch: requested %s, received %s", id, *base.ID)
	}
	return &result, nil
}

func (c *Client) initRequest(
	ctx context.Context,
	method string,
	url string,
	body fhires.IResource,
) (*http.Request, error) {
	const mime = "application/fhir+json"

	// Format URL and body.
	if c.BaseURL != nil {
		url = c.BaseURL.JoinPath(url).String()
	}
	var bodyReader io.Reader
	if body != nil {
		rawBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
		bodyReader = bytes.NewReader(rawBody)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("prepare HTTP request: %w", err)
	}

	// Set headers.
	req.Header.Set("Accept", mime)
	if c.Bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.Bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", mime)
	}
	return req, nil
}

// Sends HTTP request and parses the response body into "result".
func (c *Client) sendRequest(req *http.Request, result any) error {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send HTTP request: %w", err)
	}
	if resp.Body != nil {
		defer resp.Body.Close() //nolint:errcheck
	}
	if resp.StatusCode >= 400 {
		return formatError(resp)
	}

	if result != nil && resp.StatusCode != 204 {
		err = json.UnmarshalRead(resp.Body, result)
		if err != nil {
			return fmt.Errorf("parse response body: %w", err)
		}
	}
	return nil
}

// Generate [Error] from [http.Response].
func formatError(resp *http.Response) error {
	httpErr := Error{
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
	}
	body, err := io.ReadAll(resp.Body)
	if err == nil {
		httpErr.Body = string(body)
		var outcome fhires.OperationOutcome
		err = json.Unmarshal(body, &outcome)
		if err == nil {
			httpErr.Outcome = &outcome
		}
	}
	return httpErr
}
