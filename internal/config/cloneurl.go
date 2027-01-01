package config

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// CheckHTTPSURL, CheckHTTPURL und CheckSSHURL prüfen Klon-URLs (Repo-Liste und
// provider.Repo.CloneSpec nutzen dieselben Regeln). Sie liefern "" oder den
// Grund der Ablehnung; die URL selbst steht nie im Grund, weil sie
// Zugangsdaten enthalten könnte.
//
// Abgelehnt werden leere URLs, ein führendes "-" (Optionsinjektion), Leer- und
// Steuerzeichen sowie Query und Fragment. https-URLs brauchen Schema https,
// einen Host und dürfen keine Userinfo (`user@`, `user:pass@`) enthalten.
// ssh-URLs sind `ssh://` (ohne Passwort) oder die Form `[user@]host:pfad`.
func CheckHTTPSURL(raw string) string { return checkWebURL(raw, "https") }

// CheckHTTPURL ist wie CheckHTTPSURL, erlaubt aber auch das Schema http. Die
// Repo-Liste nutzt sie für `https_url`, weil ein selbst gehosteter GitLab
// http anbieten kann; für den tatsächlichen Klon verlangt
// provider.Repo.CloneSpec("https") weiterhin https.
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
	// "::" ist die Helper-Syntax von git (`ext::...`), keine SCP-Form.
	if strings.Contains(raw, "::") || !scpLikeRe.MatchString(raw) {
		return "invalid"
	}
	return ""
}

// scpLikeRe erkennt die scp-ähnliche Form `[user@]host:pfad`.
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
