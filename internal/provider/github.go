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

// httpTimeout begrenzt jede einzelne Anfrage des Standard-HTTP-Clients.
const httpTimeout = 30 * time.Second

// github lädt Repos über die GitHub-REST-API (github.com und Enterprise Server).
type github struct {
	Settings
	client *http.Client
}

// newGitHub erzeugt den GitHub-Provider.
func newGitHub(s Settings) Provider {
	// Redirects werden nie verfolgt (auch nicht beim übergebenen Client, von
	// dem eine Kopie verwendet wird): Ein 3xx ist ein Fehler, und der Token
	// geht nirgendwohin außer an die API-URL.
	c := &http.Client{Timeout: httpTimeout}
	if s.HTTPClient != nil {
		cp := *s.HTTPClient
		c = &cp
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &github{Settings: s, client: c}
}

func (g *github) Info() Info { return g.Settings.Info }

// ghRepo sind die benutzten Felder der API-Antwort.
type ghRepo struct {
	Name  string `json:"name"`
	Owner struct {
		Login string `json:"login"`
	} `json:"owner"`
	SSHURL        string `json:"ssh_url"`
	CloneURL      string `json:"clone_url"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
	Archived      bool   `json:"archived"`
	Fork          bool   `json:"fork"`
	Size          int    `json:"size"`
}

// ListRepos lädt die Repos des Users (affiliation owner, collaborator und
// organization_member) bzw., wenn Orgs gesetzt ist, die Repos dieser
// Organisationen. Doppelte Repos werden entfernt.
//
// Empty ist eine Näherung: Die API liefert kein Kennzeichen für leere Repos,
// daher gilt `size == 0`. Ein winziges Repo mit Commits kann so fälschlich als
// leer markiert sein; das ist nur eine Markierung in der Auswahl.
func (g *github) ListRepos(ctx context.Context) ([]Repo, error) {
	var first []string
	var labels []string
	if len(g.Orgs) == 0 {
		first = []string{g.APIURL + "/user/repos?per_page=100&affiliation=owner,collaborator,organization_member"}
		labels = []string{""}
	}
	for i, org := range g.Orgs {
		first = append(first, g.APIURL+"/orgs/"+url.PathEscape(org)+"/repos?per_page=100&type=all")
		// Die Position statt des Namens, Config-Werte stehen nicht in Meldungen.
		labels = append(labels, fmt.Sprintf("Organisation #%d in orgs: ", i+1))
	}

	var repos []Repo
	seen := map[string]bool{}
	for i, u := range first {
		list, err := g.listAll(ctx, u)
		if err != nil {
			if labels[i] != "" {
				err = fmt.Errorf("%s%w", labels[i], err)
			}
			return nil, err
		}
		for _, r := range list {
			key := strings.ToLower(r.FullName())
			if !seen[key] {
				seen[key] = true
				repos = append(repos, r)
			}
		}
	}
	return repos, nil
}

// listAll lädt alle Seiten ab der URL first.
func (g *github) listAll(ctx context.Context, first string) ([]Repo, error) {
	api, err := url.Parse(g.APIURL)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", g.Label, errBaseURL)
	}
	var out []Repo
	for next := first; next != ""; {
		resp, err := g.get(ctx, next)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			// Lesefehler (auch Abbruch) wie Transportfehler behandeln.
			return nil, NewNetworkError(g.Label, err)
		}
		var page []ghRepo
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("%s: unerwartete Antwort (kein gültiges JSON)", g.Label)
		}
		for _, r := range page {
			out = append(out, Repo{
				Name:          r.Name,
				Owner:         r.Owner.Login,
				SSHURL:        r.SSHURL,
				HTTPSURL:      r.CloneURL,
				WebURL:        r.HTMLURL,
				DefaultBranch: r.DefaultBranch,
				Archived:      r.Archived,
				Fork:          r.Fork,
				Empty:         r.Size == 0,
			})
		}
		next, err = nextLink(resp.Header.Values("Link"), resp.Request.URL, api)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", g.Label, err)
		}
	}
	return out, nil
}

// get führt eine Anfrage aus. Bei Status != 200 wird der Body nicht gelesen.
func (g *github) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", g.Label, errBaseURL)
	}
	req.Header.Set("Authorization", "Bearer "+g.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "checkout-cli")
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, NewNetworkError(g.Label, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, NewHTTPError(g.Label, resp.StatusCode, resp.Header)
	}
	return resp, nil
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
