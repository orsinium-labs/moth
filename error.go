package moth

import (
	"encoding/json/v2"
	"io"
	"net/http"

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

var _ error = Error{}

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

// Try converting [error] into [Error].
func AsError(err error) *Error {
	parsed, ok := err.(Error)
	if ok {
		return &parsed
	}
	return nil
}
