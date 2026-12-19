package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// gitlab lädt Projekte über die GitLab-REST-API (gitlab.com und eigene Server,
// auch unter einem Unterpfad).
type gitlab struct{ *restClient }

// newGitLab erzeugt den GitLab-Provider.
func newGitLab(s Settings) Provider {
	return gitlab{newRESTClient(s, func(h http.Header, token string) {
		h.Set("PRIVATE-TOKEN", token)
		h.Set("Accept", "application/json")
	})}
}

func (g gitlab) Info() Info { return g.Settings.Info }

// glProject sind die benutzten Felder der API-Antwort.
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
	// MRDefaultTargetSelf ist nur bei Forks vorhanden (auch mit Wert false);
	// so erkennt man einen Fork, dessen Upstream nicht einsehbar ist und bei
	// dem forked_from_project deshalb fehlt.
	MRDefaultTargetSelf *bool `json:"mr_default_target_self"`
}

func (p glProject) repo() Repo {
	return Repo{
		Name:          p.Path,
		Owner:         p.Namespace.FullPath, // ggf. verschachtelt: gruppe/untergruppe
		SSHURL:        p.SSHURL,
		HTTPSURL:      p.HTTPURL,
		WebURL:        p.WebURL,
		DefaultBranch: p.DefaultBranch, // bei leeren Projekten leer/null
		Archived:      p.Archived,
		Fork:          p.ForkedFromProject != nil || p.MRDefaultTargetSelf != nil,
		Empty:         p.EmptyRepo,
	}
}

// ListRepos lädt die Projekte, bei denen der User Mitglied ist, bzw., wenn
// Groups gesetzt ist, die Projekte dieser Gruppen samt Untergruppen (ohne mit der
// Gruppe geteilte Projekte, `with_shared=false`). Doppelte
// Projekte werden entfernt. Die Pagination folgt dem Link-Header (rel="next"),
// den GitLab bei jeder Seitenliste sendet; X-Next-Page wird nicht gebraucht.
func (g gitlab) ListRepos(ctx context.Context) ([]Repo, error) {
	var firsts, labels []string
	if len(g.Groups) == 0 {
		firsts = []string{g.APIURL + "/projects?membership=true&per_page=100&simple=false"}
		labels = []string{""}
	}
	for i, group := range g.Groups {
		// Verschachtelte Pfade ("a/b") müssen als %2F kodiert werden.
		firsts = append(firsts, g.APIURL+"/groups/"+url.PathEscape(group)+"/projects?include_subgroups=true&with_shared=false&per_page=100")
		// Die Position statt des Namens, Config-Werte stehen nicht in Meldungen.
		labels = append(labels, fmt.Sprintf("Gruppe #%d in groups: ", i+1))
	}
	return collect(firsts, labels, func(first string) ([]Repo, error) {
		return listPages(ctx, g.restClient, first, glProject.repo)
	})
}
