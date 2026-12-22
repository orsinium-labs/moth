package moth

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/orsinium-labs/fhires/fhires"
)

var rexID = regexp.MustCompile(`[A-Za-z0-9\-\.]{1,64}`)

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
	// Extra HTTP headers to set in all outgoing requests.
	Headers http.Header

	// Use GET instead of POST for search requests.
	GetSearch bool
}

func New(baseURL string) Client {
	return Client{BaseURL: baseURL}
}

// Read the current state of the resource.
func (c *Client) Read[R fhires.IResource](ctx context.Context, id string) (*R, error) {
	err := validateID(id)
	if err != nil {
		return nil, err
	}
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
	err := validateID(id)
	if err != nil {
		return nil, err
	}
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
func (c *Client) Delete[R fhires.IResource](ctx context.Context, id string) (fhires.IResource, error) {
	err := validateID(id)
	if err != nil {
		return nil, err
	}
	var def R
	url := def.ResourceType() + "/" + id
	req, err := c.initRequest(ctx, http.MethodDelete, url, nil)
	if err != nil {
		return nil, err
	}

	var result fhires.AnyResource
	_, err = c.sendRequest(req, &result)
	if err != nil {
		return nil, err
	}
	return result.Value, nil
}

// Update an existing resource by its id (or create it if it is new).
func (c *Client) Update[R fhires.IResource](ctx context.Context, body R) (*Location, error) {
	base := body.GetBaseResource()
	if base.ID == nil {
		return nil, errors.New("resource ID not provided in request")
	}
	err := validateID(*base.ID)
	if err != nil {
		return nil, err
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
func (c *Client) Patch[R fhires.IResource](ctx context.Context, body fhires.Parameters) (*Location, error) {
	base := body.GetBaseResource()
	if base.ID == nil {
		return nil, errors.New("resource ID not provided in request")
	}
	err := validateID(*base.ID)
	if err != nil {
		return nil, err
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
	req, err := c.initRequest(ctx, http.MethodPost, url, body)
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

// Iterate over all records returned by a search.
//
// For more control over fetching the records (to access other fields in a bundle
// to handle rate limits, or to fetch pages concurrently), use [Client.Search] directly.
func (c *Client) List[R fhires.IResource](ctx context.Context, q url.Values) iter.Seq2[*R, error] {
	return func(yield func(*R, error) bool) {
		bundle, err := c.Search[R](ctx, q)
		for {
			if err != nil {
				yield(nil, err)
				return
			}
			if bundle == nil || len(bundle.Entry) == 0 {
				return
			}
			for _, entry := range bundle.Entry {
				res, ok := entry.Resource.Value.(R)
				if !ok {
					rt := entry.Resource.Value.ResourceType()
					err := fmt.Errorf("unexpected resource type: %s", rt)
					if !yield(nil, err) {
						return
					}
					continue
				}
				if !yield(&res, nil) {
					return
				}
			}
			bundle, err = c.NextPage(ctx, *bundle)
		}
	}
}

// Fetch the next page of search results for the given bundle.
func (c *Client) NextPage(ctx context.Context, b fhires.Bundle) (*fhires.Bundle, error) {
	// Format URL.
	fullURL := getNextPageURL(b)
	if fullURL == "" {
		return nil, nil
	}
	if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
		var err error
		fullURL, err = url.JoinPath(c.BaseURL, fullURL)
		if err != nil {
			return nil, fmt.Errorf("form full URL: %w", err)
		}
	}

	// Prepare request.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, fmt.Errorf("prepare HTTP request: %w", err)
	}
	c.setHeaders(req, false)

	// Send request.
	var result fhires.Bundle
	_, err = c.sendRequest(req, &result)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func getNextPageURL(b fhires.Bundle) string {
	for _, link := range b.Link {
		if link.Relation == fhires.LinkRelationTypesNext {
			return link.URL
		}
	}
	return ""
}

func (c *Client) Search[R fhires.IResource](ctx context.Context, q url.Values) (*fhires.Bundle, error) {
	var err error
	var req *http.Request
	var def R
	if c.GetSearch {
		url := def.ResourceType()
		req, err = c.initRequest(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.URL.RawQuery = q.Encode()
	} else {
		url := def.ResourceType() + "/_search"
		req, err = c.initRequest(ctx, http.MethodPost, url, nil)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader([]byte(q.Encode())))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	var result fhires.Bundle
	_, err = c.sendRequest(req, &result)
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) initRequest(
	ctx context.Context,
	method string,
	urlPath string,
	body fhires.IResource,
) (*http.Request, error) {
	// Format URL.
	if c.BaseURL == "" || !strings.HasPrefix(c.BaseURL, "http") {
		return nil, errors.New("Client.BaseURL is required")
	}
	fullURL, err := url.JoinPath(c.BaseURL, urlPath)
	if err != nil {
		return nil, fmt.Errorf("form full URL: %w", err)
	}

	// Format body.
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
	c.setHeaders(req, body != nil)
	return req, nil
}

func (c *Client) setHeaders(req *http.Request, hasBody bool) {
	const mime = "application/fhir+json"

	req.Header.Set("Accept", mime)
	if c.Bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.Bearer)
	}
	if hasBody {
		req.Header.Set("Content-Type", mime)
	}
	maps.Copy(req.Header, c.Headers)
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

func validateID(id string) error {
	if !rexID.MatchString(id) || id == "." || id == ".." {
		return errors.New("invalid ID")
	}
	return nil
}
