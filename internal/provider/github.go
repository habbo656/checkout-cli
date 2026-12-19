package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// github lädt Repos über die GitHub-REST-API (github.com und Enterprise Server).
type github struct{ *restClient }

// newGitHub erzeugt den GitHub-Provider.
func newGitHub(s Settings) Provider {
	return github{newRESTClient(s, func(h http.Header, token string) {
		h.Set("Authorization", "Bearer "+token)
		h.Set("Accept", "application/vnd.github+json")
		h.Set("X-GitHub-Api-Version", "2022-11-28")
	})}
}

func (g github) Info() Info { return g.Settings.Info }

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

func (r ghRepo) repo() Repo {
	return Repo{
		Name:          r.Name,
		Owner:         r.Owner.Login,
		SSHURL:        r.SSHURL,
		HTTPSURL:      r.CloneURL,
		WebURL:        r.HTMLURL,
		DefaultBranch: r.DefaultBranch,
		Archived:      r.Archived,
		Fork:          r.Fork,
		Empty:         r.Size == 0,
	}
}

// ListRepos lädt die Repos des Users (affiliation owner, collaborator und
// organization_member) bzw., wenn Orgs gesetzt ist, die Repos dieser
// Organisationen. Doppelte Repos werden entfernt.
//
// Empty ist eine Näherung: Die API liefert kein Kennzeichen für leere Repos,
// daher gilt `size == 0`. Ein winziges Repo mit Commits kann so fälschlich als
// leer markiert sein; das ist nur eine Markierung in der Auswahl.
func (g github) ListRepos(ctx context.Context) ([]Repo, error) {
	var firsts, labels []string
	if len(g.Orgs) == 0 {
		firsts = []string{g.APIURL + "/user/repos?per_page=100&affiliation=owner,collaborator,organization_member"}
		labels = []string{""}
	}
	for i, org := range g.Orgs {
		firsts = append(firsts, g.APIURL+"/orgs/"+url.PathEscape(org)+"/repos?per_page=100&type=all")
		// Die Position statt des Namens, Config-Werte stehen nicht in Meldungen.
		labels = append(labels, fmt.Sprintf("Organisation #%d in orgs: ", i+1))
	}
	return collect(firsts, labels, func(first string) ([]Repo, error) {
		return listPages(ctx, g.restClient, first, ghRepo.repo)
	})
}
