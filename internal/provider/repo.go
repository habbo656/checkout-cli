package provider

// Repo is a repository in the common model of both providers.
type Repo struct {
	// Name is the repository name without the namespace (for GitLab the project
	// path, e.g. "app"). It determines the directory name when cloning.
	Name string
	// Owner is the owner or namespace: for GitHub the user or organisation, for
	// GitLab the group path, possibly nested ("group/subgroup").
	Owner string
	// SSHURL and HTTPSURL are the clone URLs. They never contain credentials.
	SSHURL   string
	HTTPSURL string
	// WebURL is the address in the browser (optional).
	WebURL string
	// DefaultBranch is the default branch; empty if the provider returns none
	// (e.g. for empty repos).
	DefaultBranch string
	// Provider is the name of the provider from the config
	// (Config.Providers[].Name).
	Provider string

	Archived bool
	Fork     bool
	// Empty marks a repo without commits. Cloning it is allowed.
	Empty bool
}

// FullName is "Owner/Name", e.g. "org/repo" or "group/subgroup/app".
func (r Repo) FullName() string {
	if r.Owner == "" {
		return r.Name
	}
	return r.Owner + "/" + r.Name
}
