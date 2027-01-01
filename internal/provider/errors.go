package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// ErrNoToken reports that the token environment variable is not set or empty.
// The name of the variable is never part of the message.
var ErrNoToken = errors.New("token not set (check the environment variable)")

// Kind is the category of a provider error.
type Kind int

const (
	KindOther     Kind = iota // unexpected response
	KindAuth                  // 401: token invalid or expired
	KindForbidden             // 403: missing permissions
	KindNotFound              // 404: org/group or address not found
	KindRateLimit             // 429, or 403 with a rate limit hint
	KindServer                // 5xx
	KindNetwork               // server not reachable
)

// Error is the providers' common error type. Error() contains only the
// provider, category and HTTP status, and for a rate limit the wait time:
// neither the URL nor the response body nor the token nor the text of the
// underlying error. The provider is the display label (Info.Label).
type Error struct {
	Provider string
	Kind     Kind
	// Status is the HTTP status, 0 for network errors.
	Status int
	// RetryAfter is the wait time given by the server (only for KindRateLimit,
	// 0 if unknown).
	RetryAfter time.Duration
	// Cause is the cause of network errors. It can be reached through
	// errors.Is/As, but its text is never part of Error().
	Cause error
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindAuth:
		return fmt.Sprintf("%s: Authentication failed (HTTP %d). The token is invalid or has expired.", e.Provider, e.Status)
	case KindForbidden:
		return fmt.Sprintf("%s: Access denied (HTTP %d). The token lacks permissions, or the organisation requires SSO authorisation of the token.", e.Provider, e.Status)
	case KindNotFound:
		return fmt.Sprintf("%s: Not found (HTTP %d). The org/group does not exist, you have no access, or the server address is wrong.", e.Provider, e.Status)
	case KindRateLimit:
		msg := fmt.Sprintf("%s: Rate limit reached (HTTP %d)", e.Provider, e.Status)
		if e.RetryAfter > 0 {
			msg += fmt.Sprintf(", try again in %s", e.RetryAfter.Round(time.Second))
		} else {
			msg += ", try again later"
		}
		return msg + "."
	case KindServer:
		return fmt.Sprintf("%s: Server error (HTTP %d).", e.Provider, e.Status)
	case KindNetwork:
		return fmt.Sprintf("%s: Server not reachable.", e.Provider)
	}
	return fmt.Sprintf("%s: Unexpected response (HTTP %d).", e.Provider, e.Status)
}

func (e *Error) Unwrap() error { return e.Cause }

// NewHTTPError builds the error for an unsuccessful response from status and
// headers. The response body is not read and never printed. Rate limit: 429, or
// 403 with `X-RateLimit-Remaining: 0` or `Retry-After`.
func NewHTTPError(label string, status int, header http.Header) *Error {
	e := &Error{Provider: label, Status: status}
	switch {
	case status == http.StatusTooManyRequests,
		status == http.StatusForbidden && (header.Get("X-RateLimit-Remaining") == "0" || header.Get("Retry-After") != ""):
		e.Kind = KindRateLimit
		if secs, err := strconv.Atoi(header.Get("Retry-After")); err == nil && secs > 0 {
			e.RetryAfter = time.Duration(secs) * time.Second
		}
	case status == http.StatusUnauthorized:
		e.Kind = KindAuth
	case status == http.StatusForbidden:
		e.Kind = KindForbidden
	case status == http.StatusNotFound:
		e.Kind = KindNotFound
	case status >= 500:
		e.Kind = KindServer
	}
	return e
}

// NewNetworkError builds the error for a transport error (e.g. from
// http.Client.Do). Context errors (abort, timeout) can still be recognised with
// errors.Is(err, context.Canceled) or context.DeadlineExceeded; all others
// become KindNetwork. The original text (it can contain the URL) is never part
// of the message.
func NewNetworkError(label string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: aborted: %w", label, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: timed out: %w", label, context.DeadlineExceeded)
	}
	return &Error{Provider: label, Kind: KindNetwork, Cause: err}
}
