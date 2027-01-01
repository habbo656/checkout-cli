package provider

import (
	"errors"
	"net/url"
	"strings"
)

// errBaseURL deliberately has no value: base_url could contain credentials.
var errBaseURL = errors.New("base_url is not a usable server address")

// githubAPI is the API address of github.com.
const githubAPI = "https://api.github.com"

// serverRoot checks base_url and returns `scheme://host[:port]/path` without a
// trailing "/", query and fragment. Userinfo, schemes other than http/https and
// a missing host are errors.
func serverRoot(baseURL string) (u *url.URL, root string, err error) {
	u, err = url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return nil, "", errBaseURL
	}
	return u, u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"), nil
}

// GitHubAPIURL derives the API address from the server address (base_url):
// github.com (in any case, without a port or with port 443) yields
// https://api.github.com, any other address (GitHub Enterprise Server)
// `<base_url>/api/v3`. A trailing "/" is removed, and a subpath is kept for
// Enterprise servers; for github.com a path is an error. The API address
// api.github.com itself is an error as base_url (the config rejects it as
// well).
//
// GitHub Enterprise Cloud with data residency (`https://<name>.ghe.com`,
// exactly one subdomain, in any case) has its API at
// `https://api.<name>.ghe.com`. As with github.com, a path or another port is
// an error there, and so are `ghe.com` itself and multi-level subdomains. (If
// `/api/v3` were used, the server would answer with 200 and an empty list.)
func GitHubAPIURL(baseURL string) (string, error) {
	u, root, err := serverRoot(baseURL)
	if err != nil {
		return "", err
	}
	host := strings.TrimRight(u.Hostname(), ".")
	switch {
	case strings.EqualFold(host, "api.github.com"):
		return "", errors.New("base_url is the API address of GitHub; use https://github.com instead")
	case strings.EqualFold(host, "ghe.com") || strings.HasSuffix(strings.ToLower(host), ".ghe.com"):
		name := strings.TrimSuffix(strings.ToLower(host), ".ghe.com")
		switch {
		case strings.EqualFold(host, "ghe.com"), strings.Contains(name, "."):
			return "", errors.New("base_url for GitHub Enterprise Cloud must be https://<name>.ghe.com (exactly one subdomain)")
		case strings.Trim(u.Path, "/") != "" || (u.Port() != "" && u.Port() != "443"):
			return "", errors.New("base_url for <name>.ghe.com must not contain a path or port (https://<name>.ghe.com)")
		}
		return "https://api." + name + ".ghe.com", nil
	case strings.EqualFold(host, "github.com") && (u.Port() == "" || u.Port() == "443"):
		if strings.Trim(u.Path, "/") != "" {
			return "", errors.New("base_url for github.com must not contain a path (https://github.com)")
		}
		return githubAPI, nil
	}
	return root + "/api/v3", nil
}

// GitLabAPIURL derives the API address from the server address (base_url):
// `<base_url>/api/v4`. A trailing "/" is removed, a subpath (e.g.
// https://example.com/gitlab) is kept.
func GitLabAPIURL(baseURL string) (string, error) {
	_, root, err := serverRoot(baseURL)
	if err != nil {
		return "", err
	}
	return root + "/api/v4", nil
}
