package moth

import (
	"net/url"
	"strings"
)

type Location struct {
	BaseURL      *url.URL
	ResourceType string
	ID           string
	VID          string
}

func (loc Location) URL() *url.URL {
	res := loc.BaseURL.JoinPath(loc.ResourceType, loc.ID)
	if loc.VID != "" {
		res = res.JoinPath("_history", loc.VID)
	}
	return res
}

func (loc Location) String() string {
	return loc.URL().String()
}

func parseLocation(raw string) *Location {
	if raw == "" {
		return nil
	}

	loc := Location{}
	raw = strings.TrimSuffix(raw, "/")
	prefix, vid, _ := strings.Cut(raw, "/_history/")
	if vid != "" {
		loc.VID = vid
		raw = prefix
	}

	prefix, id, _ := strings.CutLast(raw, "/")
	loc.ID = id
	raw = prefix

	prefix, resource, _ := strings.CutLast(raw, "/")
	if resource == "" {
		return nil
	}
	loc.ResourceType = resource
	raw = prefix

	parsed, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	loc.BaseURL = parsed
	return &loc
}
