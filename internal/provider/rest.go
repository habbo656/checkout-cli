package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Shared helpers of the REST providers (GitHub, GitLab).

// httpTimeout limits each single request of the default HTTP client.
const httpTimeout = 30 * time.Second

// restClient is a provider's HTTP access to its API.
type restClient struct {
	Settings
	client *http.Client
	// setHeaders sets the authentication and default headers of a request.
	setHeaders func(http.Header, string)
}

// newRESTClient builds the client. Redirects are never followed (not even with
// the client passed in, of which a copy is used): a 3xx is an error, and the
// token goes nowhere but to the API URL.
func newRESTClient(s Settings, setHeaders func(h http.Header, token string)) *restClient {
	c := &http.Client{Timeout: httpTimeout}
	if s.HTTPClient != nil {
		cp := *s.HTTPClient
		c = &cp
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &restClient{Settings: s, client: c, setHeaders: setHeaders}
}

// get sends a request. If the status is != 200, the body is not read.
func (c *restClient) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Label, errBaseURL)
	}
	c.setHeaders(req.Header, c.Token)
	req.Header.Set("User-Agent", "checkout-cli")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, NewNetworkError(c.Label, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, NewHTTPError(c.Label, resp.StatusCode, resp.Header)
	}
	return resp, nil
}

// listPages loads all pages starting at first (pagination through the Link
// header) and converts each element into a Repo with conv.
func listPages[T any](ctx context.Context, c *restClient, first string, conv func(T) Repo) ([]Repo, error) {
	api, err := url.Parse(c.APIURL)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Label, errBaseURL)
	}
	var out []Repo
	for next := first; next != ""; {
		resp, err := c.get(ctx, next)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			// Treat read errors (including an abort) like transport errors.
			return nil, NewNetworkError(c.Label, err)
		}
		var page []T
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("%s: unexpected response (not valid JSON)", c.Label)
		}
		for _, item := range page {
			out = append(out, conv(item))
		}
		next, err = nextLink(resp.Header.Values("Link"), resp.Request.URL, api)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.Label, err)
		}
	}
	return out, nil
}

// collect loads all start URLs one after the other and removes duplicate repos
// (same owner/name, ignoring case). On an error, labels[i] comes before the
// message ("" for no addition); on an error there are no partial results.
func collect(firsts, labels []string, list func(first string) ([]Repo, error)) ([]Repo, error) {
	var repos []Repo
	seen := map[string]bool{}
	for i, u := range firsts {
		got, err := list(u)
		if err != nil {
			if labels[i] != "" {
				err = fmt.Errorf("%s%w", labels[i], err)
			}
			return nil, err
		}
		for _, r := range got {
			key := strings.ToLower(r.FullName())
			if !seen[key] {
				seen[key] = true
				repos = append(repos, r)
			}
		}
	}
	return repos, nil
}

var (
	linkRe = regexp.MustCompile(`<([^>]*)>((?:[^,"]|"[^"]*")*)`)
	relRe  = regexp.MustCompile(`(?i)\brel\s*=\s*(?:"([^"]*)"|([^\s;,]+))`)
)

// nextLink returns the URL of the link entry whose rel value contains "next"
// ("" if there is none). All Link header fields count. The URL must match the
// scheme and host of the API URL, otherwise it is an error: the token must not
// go to other hosts.
func nextLink(headers []string, cur, api *url.URL) (string, error) {
	for _, m := range linkRe.FindAllStringSubmatch(strings.Join(headers, ", "), -1) {
		rel := relRe.FindStringSubmatch(m[2])
		if rel == nil || !hasWord(rel[1]+rel[2], "next") {
			continue
		}
		u, err := cur.Parse(m[1])
		if err != nil || u.Scheme != api.Scheme || u.Host != api.Host {
			return "", fmt.Errorf("the link to the next page points to a different server and is not followed")
		}
		return u.String(), nil
	}
	return "", nil
}

// hasWord checks whether the whitespace-separated list s contains the word w
// (ignoring case).
func hasWord(s, w string) bool {
	for _, f := range strings.Fields(s) {
		if strings.EqualFold(f, w) {
			return true
		}
	}
	return false
}
