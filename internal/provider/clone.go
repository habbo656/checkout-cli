package provider

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"checkout-cli/internal/git"
)

// Clone ist die Klon-Adresse eines Repos samt passendem git-Transport. Beides
// gehört zusammen: Der Transport gehört in git.Command.Transport, damit git bei
// https nur https zulässt und bei ssh BatchMode erzwingt.
type Clone struct {
	URL       string
	Transport git.Transport
}

// ErrInvalidCloneURL meldet eine fehlende oder unbrauchbare Klon-URL.
var ErrInvalidCloneURL = errors.New("keine brauchbare Klon-URL")

// TransportFor liefert den git-Transport zum konfigurierten `protocol`
// ("ssh" oder "https").
func TransportFor(protocol string) (git.Transport, error) {
	switch protocol {
	case "ssh":
		return git.TransportSSH, nil
	case "https":
		return git.TransportHTTPS, nil
	}
	return git.TransportUnknown, fmt.Errorf("unbekanntes Klon-Protokoll (erwartet ssh oder https)")
}

// CloneSpec wählt die Klon-URL zum konfigurierten `protocol` ("ssh" oder
// "https") und liefert sie zusammen mit dem Transport. Die URL wird geprüft:
// Sie darf nicht leer sein, nicht mit "-" beginnen (Optionsinjektion), keine
// Leer- oder Steuerzeichen und keine Zugangsdaten enthalten; https-URLs
// müssen das Schema https haben und dürfen weder Query noch Fragment enthalten, ssh-URLs `ssh://` oder die Form
// `user@host:pfad`. Fehlermeldungen geben die URL nicht aus.
func (r Repo) CloneSpec(protocol string) (Clone, error) {
	tr, err := TransportFor(protocol)
	if err != nil {
		return Clone{}, err
	}
	raw, check := r.HTTPSURL, checkHTTPSURL
	if tr == git.TransportSSH {
		raw, check = r.SSHURL, checkSSHURL
	}
	if reason := check(raw); reason != "" {
		return Clone{}, fmt.Errorf("%s: %w (%s, %s)", r.FullName(), ErrInvalidCloneURL, protocol, reason)
	}
	return Clone{URL: raw, Transport: tr}, nil
}

// scpLikeRe erkennt die scp-ähnliche Form `[user@]host:pfad`.
var scpLikeRe = regexp.MustCompile(`^([^@/\s:]+@)?[^@/\s:]+:[^\s]+$`)

func commonURLCheck(raw string) string {
	switch {
	case raw == "":
		return "fehlt"
	case strings.HasPrefix(raw, "-"):
		return "beginnt mit -"
	}
	for _, c := range raw {
		if c <= ' ' || c == 0x7f {
			return "enthält Leer- oder Steuerzeichen"
		}
	}
	return ""
}

func checkHTTPSURL(raw string) string {
	if reason := commonURLCheck(raw); reason != "" {
		return reason
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "ungültig"
	case u.Scheme != "https":
		return "kein https"
	case strings.ContainsAny(raw, "?#"):
		return "enthält Query oder Fragment"
	case u.Hostname() == "":
		return "ohne Host"
	case u.User != nil:
		return "enthält Zugangsdaten"
	}
	return ""
}

func checkSSHURL(raw string) string {
	if reason := commonURLCheck(raw); reason != "" {
		return reason
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		switch {
		case err != nil:
			return "ungültig"
		case u.Scheme != "ssh":
			return "kein ssh"
		case u.Hostname() == "":
			return "ohne Host"
		}
		if u.User != nil {
			if _, hasPassword := u.User.Password(); hasPassword {
				return "enthält Zugangsdaten"
			}
		}
		return ""
	}
	// "::" ist die Helper-Syntax von git (`ext::...`), keine SCP-Form.
	if strings.Contains(raw, "::") || !scpLikeRe.MatchString(raw) {
		return "ungültig"
	}
	return ""
}
