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

// Gemeinsame Hilfen der REST-Provider (GitHub, GitLab).

// httpTimeout begrenzt jede einzelne Anfrage des Standard-HTTP-Clients.
const httpTimeout = 30 * time.Second

// restClient ist der HTTP-Zugang eines Providers zu seiner API.
type restClient struct {
	Settings
	client *http.Client
	// setHeaders setzt Authentifizierung und Standardheader einer Anfrage.
	setHeaders func(http.Header, string)
}

// newRESTClient baut den Client. Redirects werden nie verfolgt (auch nicht
// beim übergebenen Client, von dem eine Kopie verwendet wird): Ein 3xx ist ein
// Fehler, und der Token geht nirgendwohin außer an die API-URL.
func newRESTClient(s Settings, setHeaders func(h http.Header, token string)) *restClient {
	c := &http.Client{Timeout: httpTimeout}
	if s.HTTPClient != nil {
		cp := *s.HTTPClient
		c = &cp
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &restClient{Settings: s, client: c, setHeaders: setHeaders}
}

// get führt eine Anfrage aus. Bei Status != 200 wird der Body nicht gelesen.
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

// listPages lädt alle Seiten ab first (Pagination über den Link-Header) und
// wandelt jedes Element mit conv in ein Repo.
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
			// Lesefehler (auch Abbruch) wie Transportfehler behandeln.
			return nil, NewNetworkError(c.Label, err)
		}
		var page []T
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("%s: unerwartete Antwort (kein gültiges JSON)", c.Label)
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

// collect lädt der Reihe nach alle Start-URLs und entfernt doppelte Repos
// (gleiches Owner/Name, ohne Beachtung der Groß-/Kleinschreibung). labels[i]
// steht bei einem Fehler vor der Meldung ("" für keinen Zusatz); bei einem
// Fehler gibt es keine Teilergebnisse.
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

// nextLink liefert die URL des Link-Eintrags, dessen rel-Wert "next" enthält
// ("" wenn es keinen gibt). Alle Link-Headerfelder zählen. Die URL muss zu
// Schema und Host der API-URL passen, sonst ist es ein Fehler: Der Token darf
// nicht an fremde Hosts gehen.
func nextLink(headers []string, cur, api *url.URL) (string, error) {
	for _, m := range linkRe.FindAllStringSubmatch(strings.Join(headers, ", "), -1) {
		rel := relRe.FindStringSubmatch(m[2])
		if rel == nil || !hasWord(rel[1]+rel[2], "next") {
			continue
		}
		u, err := cur.Parse(m[1])
		if err != nil || u.Scheme != api.Scheme || u.Host != api.Host {
			return "", fmt.Errorf("Link zur nächsten Seite zeigt auf einen anderen Server und wird nicht verfolgt")
		}
		return u.String(), nil
	}
	return "", nil
}

// hasWord prüft, ob die durch Leerraum getrennte Liste s das Wort w enthält
// (ohne Beachtung der Groß-/Kleinschreibung).
func hasWord(s, w string) bool {
	for _, f := range strings.Fields(s) {
		if strings.EqualFold(f, w) {
			return true
		}
	}
	return false
}
