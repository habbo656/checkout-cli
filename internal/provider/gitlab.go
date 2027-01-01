package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// gitlab loads projects through the GitLab REST API (gitlab.com and self-hosted
// servers, including those under a subpath).
type gitlab struct{ *restClient }

// newGitLab creates the GitLab provider.
func newGitLab(s Settings) Provider {
	return gitlab{newRESTClient(s, func(h http.Header, token string) {
		h.Set("PRIVATE-TOKEN", token)
		h.Set("Accept", "application/json")
	})}
}

func (g gitlab) Info() Info { return g.Settings.Info }

// glProject are the fields of the API response that are used.
type glProject struct {
	Path      string `json:"path"`
	Namespace struct {
		FullPath string `json:"full_path"`
	} `json:"namespace"`
	SSHURL            string `json:"ssh_url_to_repo"`
	HTTPURL           string `json:"http_url_to_repo"`
	WebURL            string `json:"web_url"`
	DefaultBranch     string `json:"default_branch"`
	Archived          bool   `json:"archived"`
	ForkedFromProject *struct {
		ID int `json:"id"`
	} `json:"forked_from_project"`
	EmptyRepo bool `json:"empty_repo"`
	// MRDefaultTargetSelf is only present for forks (even with the value
	// false); this identifies a fork whose upstream is not visible and which
	// therefore lacks forked_from_project.
	MRDefaultTargetSelf *bool `json:"mr_default_target_self"`
}

func (p glProject) repo() Repo {
	return Repo{
		Name:          p.Path,
		Owner:         p.Namespace.FullPath, // possibly nested: group/subgroup
		SSHURL:        p.SSHURL,
		HTTPSURL:      p.HTTPURL,
		WebURL:        p.WebURL,
		DefaultBranch: p.DefaultBranch, // empty/null for empty projects
		Archived:      p.Archived,
		Fork:          p.ForkedFromProject != nil || p.MRDefaultTargetSelf != nil,
		Empty:         p.EmptyRepo,
	}
}

// ListRepos loads the projects the user is a member of or, if Groups is set,
// the projects of these groups including subgroups (without projects shared
// with the group, `with_shared=false`). Duplicate projects are removed. The
// pagination follows the Link header (rel="next"), which GitLab sends with
// every page of a list; X-Next-Page is not needed.
func (g gitlab) ListRepos(ctx context.Context) ([]Repo, error) {
	var firsts, labels []string
	if len(g.Groups) == 0 {
		firsts = []string{g.APIURL + "/projects?membership=true&per_page=100&simple=false"}
		labels = []string{""}
	}
	for i, group := range g.Groups {
		// Nested paths ("a/b") must be encoded as %2F.
		firsts = append(firsts, g.APIURL+"/groups/"+url.PathEscape(group)+"/projects?include_subgroups=true&with_shared=false&per_page=100")
		// The position instead of the name; config values do not appear in
		// messages.
		labels = append(labels, fmt.Sprintf("Group #%d in groups: ", i+1))
	}
	return collect(firsts, labels, func(first string) ([]Repo, error) {
		return listPages(ctx, g.restClient, first, glProject.repo)
	})
}
