package config

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// CheckHTTPSURL, CheckHTTPURL and CheckSSHURL check clone URLs (the repo list
// and provider.Repo.CloneSpec use the same rules). They return "" or the reason
// for the rejection; the URL itself is never part of the reason, because it
// could contain credentials.
//
// Rejected are empty URLs, a leading "-" (option injection), whitespace and
// control characters as well as a query and a fragment. https URLs need the
// scheme https and a host, and must not contain userinfo (`user@`,
// `user:pass@`). ssh URLs are `ssh://` (without a password) or the form
// `[user@]host:path`.
func CheckHTTPSURL(raw string) string { return checkWebURL(raw, "https") }

// CheckHTTPURL is like CheckHTTPSURL, but also allows the scheme http. The repo
// list uses it for `https_url`, because a self-hosted GitLab can offer http;
// for the actual clone, provider.Repo.CloneSpec("https") still requires https.
func CheckHTTPURL(raw string) string { return checkWebURL(raw, "https", "http") }

func checkWebURL(raw string, schemes ...string) string {
	if reason := commonURLCheck(raw); reason != "" {
		return reason
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "invalid"
	case !slices.Contains(schemes, u.Scheme):
		return "not " + strings.Join(schemes, "/")
	case u.Hostname() == "":
		return "no host"
	case u.User != nil:
		return "contains credentials"
	}
	return ""
}

func CheckSSHURL(raw string) string {
	if reason := commonURLCheck(raw); reason != "" {
		return reason
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		switch {
		case err != nil:
			return "invalid"
		case u.Scheme != "ssh":
			return "not ssh"
		case u.Hostname() == "":
			return "no host"
		}
		if u.User != nil {
			if _, hasPassword := u.User.Password(); hasPassword {
				return "contains credentials"
			}
		}
		return ""
	}
	// "::" is git's helper syntax (`ext::...`), not an SCP form.
	if strings.Contains(raw, "::") || !scpLikeRe.MatchString(raw) {
		return "invalid"
	}
	return ""
}

// scpLikeRe matches the scp-like form `[user@]host:path`.
var scpLikeRe = regexp.MustCompile(`^([^@/\s:]+@)?[^@/\s:]+:[^\s]+$`)

func commonURLCheck(raw string) string {
	switch {
	case raw == "":
		return "missing"
	case strings.HasPrefix(raw, "-"):
		return "starts with -"
	case strings.ContainsAny(raw, "?#"):
		return "contains a query or fragment"
	}
	for _, c := range raw {
		if c <= ' ' || c == 0x7f {
			return "contains whitespace or control characters"
		}
	}
	return ""
}
