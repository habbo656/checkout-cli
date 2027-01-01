package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// github loads repos through the GitHub REST API (github.com and Enterprise
// Server).
type github struct{ *restClient }

// newGitHub creates the GitHub provider.
func newGitHub(s Settings) Provider {
	return github{newRESTClient(s, func(h http.Header, token string) {
		h.Set("Authorization", "Bearer "+token)
		h.Set("Accept", "application/vnd.github+json")
		h.Set("X-GitHub-Api-Version", "2022-11-28")
	})}
}

func (g github) Info() Info { return g.Settings.Info }

// ghRepo are the fields of the API response that are used.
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

// ListRepos loads the user's repos (affiliation owner, collaborator and
// organization_member) or, if Orgs is set, the repos of these organisations.
// Duplicate repos are removed.
//
// Empty is an approximation: the API provides no flag for empty repos, so `size
// == 0` is used. A tiny repo with commits can therefore be marked as empty by
// mistake; it is only a mark in the repo list view.
func (g github) ListRepos(ctx context.Context) ([]Repo, error) {
	var firsts, labels []string
	if len(g.Orgs) == 0 {
		firsts = []string{g.APIURL + "/user/repos?per_page=100&affiliation=owner,collaborator,organization_member"}
		labels = []string{""}
	}
	for i, org := range g.Orgs {
		firsts = append(firsts, g.APIURL+"/orgs/"+url.PathEscape(org)+"/repos?per_page=100&type=all")
		// The position instead of the name; config values do not appear in
		// messages.
		labels = append(labels, fmt.Sprintf("Organisation #%d in orgs: ", i+1))
	}
	return collect(firsts, labels, func(first string) ([]Repo, error) {
		return listPages(ctx, g.restClient, first, ghRepo.repo)
	})
}
