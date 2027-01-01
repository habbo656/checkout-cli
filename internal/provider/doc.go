// Package provider loads repositories from GitHub and GitLab.
//
// # Overview
//
//   - Repo is the common model, Provider the interface (ListRepos).
//   - FromConfig/New create the providers from the config. Errors while
//     creating one (missing token, unusable base_url) are kept in the provider
//     and show up as that provider's error when loading; the others are not
//     affected.
//   - LoadAll loads all providers in parallel and returns one Result per
//     provider.
//   - Repo.CloneSpec returns the clone URL and the git.Transport that match the
//     configured `protocol`; CloneRepo uses the two together.
//   - GitHubAPIURL and GitLabAPIURL derive the API address from base_url.
//   - Error is the providers' common error type (category, HTTP status).
//
// # Contract for provider implementations (GitHub, GitLab)
//
//   - ListRepos follows the pagination to the end, respects ctx (abort from the
//     TUI) and returns no partial results on an error (nil, err). Archived
//     repos, forks and empty repos are loaded too and only marked.
//   - Repo.Provider is set to Info.Name by LoadAll.
//   - The token (Settings.Token) is only in the authentication header
//     (Authorization for GitHub, PRIVATE-TOKEN for GitLab). It must never end
//     up in error messages, URLs or logs. HTTP errors are built from status and
//     headers with NewHTTPError (without the response body), transport errors
//     with NewNetworkError. The messages of both repeat neither the URL nor the
//     token.
//   - Settings never prints itself with the token (%v, %+v, %#v, slog).
package provider
