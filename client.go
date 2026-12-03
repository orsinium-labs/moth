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

type Client struct {
	// The base server URL to use for all requests. Required.
	BaseURL string
	// HTTP bearer token to use for authentication.
	//
	// If not provided, "Authorization" header won't be included in requests.
	Bearer string
	// Client to use for all HTTP requests.
	//
	// If not provided, [http.DefaultClient] will be used.
	HTTP *http.Client
}

func New(baseURL string) Client {
	return Client{BaseURL: baseURL}
}

// Read the current state of the resource.
func (c *Client) Read[R fhires.IResource](ctx context.Context, id string) (*R, error) {
	var result R
	url := result.ResourceType() + "/" + id
	req, err := c.initRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	_, err = c.sendRequest(req, &result)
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
	_, err = c.sendRequest(req, &result)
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
	_, err = c.sendRequest(req, &result)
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

// Update an existing resource by its id (or create it if it is new).
func (c *Client) Update[R fhires.IResource](ctx context.Context, body R) (*Location, error) {
	base := body.GetBaseResource()
	if base.ID == nil {
		return nil, errors.New("resource ID not provided in request")
	}
	url := body.ResourceType() + "/" + *base.ID
	req, err := c.initRequest(ctx, http.MethodPut, url, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.sendRequest(req, nil)
	if err != nil {
		return nil, err
	}
	loc := parseLocation(resp.Header.Get("Location"))
	return loc, nil
}

// Update an existing resource by posting a set of changes to it.
func (c *Client) Patch[R fhires.IResource](ctx context.Context, body R) (*Location, error) {
	base := body.GetBaseResource()
	if base.ID == nil {
		return nil, errors.New("resource ID not provided in request")
	}
	url := body.ResourceType() + "/" + *base.ID
	req, err := c.initRequest(ctx, http.MethodPatch, url, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.sendRequest(req, nil)
	if err != nil {
		return nil, err
	}
	loc := parseLocation(resp.Header.Get("Location"))
	return loc, nil
}

// Create a new resource with a server assigned ID.
func (c *Client) Create[R fhires.IResource](ctx context.Context, body R) (*Location, error) {
	url := body.ResourceType()
	req, err := c.initRequest(ctx, http.MethodPatch, url, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.sendRequest(req, nil)
	if err != nil {
		return nil, err
	}
	loc := parseLocation(resp.Header.Get("Location"))
	return loc, nil
}

func (c *Client) SearchGet(ctx context.Context, q url.Values) (*fhires.Bundle, error) {
	var result fhires.Bundle
	url := result.ResourceType() + "?" + q.Encode()
	req, err := c.initRequest(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	_, err = c.sendRequest(req, &result)
	if err != nil {
		return nil, err
	}
	base := result.GetBaseResource()
	if base.ID == nil {
		return nil, errors.New("the response resource has no ID")
	}
	return &result, nil
}

func (c *Client) initRequest(
	ctx context.Context,
	method string,
	urlPath string,
	body fhires.IResource,
) (*http.Request, error) {
	const mime = "application/fhir+json"

	// Format URL and body.
	fullURL := urlPath
	if c.BaseURL != "" {
		fullURL, _ = url.JoinPath(c.BaseURL, urlPath)
	}
	var bodyReader io.Reader
	if body != nil {
		rawBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
		bodyReader = bytes.NewReader(rawBody)
	}

	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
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
func (c *Client) sendRequest(req *http.Request, result any) (*http.Response, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("send HTTP request: %w", err)
	}
	if resp.Body != nil {
		defer resp.Body.Close() //nolint:errcheck
	}
	if resp.StatusCode >= 400 {
		return resp, formatError(resp)
	}

	if result != nil && resp.StatusCode != 204 {
		err = json.UnmarshalRead(resp.Body, result)
		if err != nil {
			return resp, fmt.Errorf("parse response body: %w", err)
		}
	}
	return resp, nil
}
