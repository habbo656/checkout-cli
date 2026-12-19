package provider

import (
	"errors"
	"net/url"
	"strings"
)

// errBaseURL ist bewusst ohne Wert: base_url könnte Zugangsdaten enthalten.
var errBaseURL = errors.New("base_url ist keine verwendbare Server-Adresse")

// githubAPI ist die API-Adresse von github.com.
const githubAPI = "https://api.github.com"

// serverRoot prüft base_url und liefert `scheme://host[:port]/pfad` ohne
// abschließenden "/", Query und Fragment. Userinfo, andere Schemata als
// http/https und fehlender Host sind Fehler.
func serverRoot(baseURL string) (u *url.URL, root string, err error) {
	u, err = url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return nil, "", errBaseURL
	}
	return u, u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"), nil
}

// GitHubAPIURL leitet die API-Adresse aus der Server-Adresse (base_url) ab:
// github.com (Groß-/Kleinschreibung egal, ohne oder mit Port 443) ergibt
// https://api.github.com, jede andere Adresse (GitHub Enterprise Server)
// `<base_url>/api/v3`. Ein abschließender "/" wird entfernt, ein Unterpfad bei
// Enterprise-Servern bleibt erhalten; bei github.com ist ein Pfad ein Fehler.
// Die API-Adresse api.github.com selbst ist als base_url ein Fehler (die Config
// lehnt sie ebenfalls ab).
//
// GitHub Enterprise Cloud mit Datenresidenz (`https://<name>.ghe.com`, genau
// eine Subdomain, Groß-/Kleinschreibung egal) hat die API unter
// `https://api.<name>.ghe.com`. Dort ist wie bei github.com ein Pfad oder ein
// anderer Port ein Fehler, ebenso `ghe.com` selbst und mehrstufige Subdomains.
// (Würde `/api/v3` verwendet, antwortete der Server mit 200 und leerer Liste.)
func GitHubAPIURL(baseURL string) (string, error) {
	u, root, err := serverRoot(baseURL)
	if err != nil {
		return "", err
	}
	host := strings.TrimRight(u.Hostname(), ".")
	switch {
	case strings.EqualFold(host, "api.github.com"):
		return "", errors.New("base_url ist die API-Adresse von GitHub; stattdessen https://github.com verwenden")
	case strings.EqualFold(host, "ghe.com") || strings.HasSuffix(strings.ToLower(host), ".ghe.com"):
		name := strings.TrimSuffix(strings.ToLower(host), ".ghe.com")
		switch {
		case strings.EqualFold(host, "ghe.com"), strings.Contains(name, "."):
			return "", errors.New("base_url für GitHub Enterprise Cloud muss https://<name>.ghe.com lauten (genau eine Subdomain)")
		case strings.Trim(u.Path, "/") != "" || (u.Port() != "" && u.Port() != "443"):
			return "", errors.New("base_url für <name>.ghe.com darf keinen Pfad und keinen Port enthalten (https://<name>.ghe.com)")
		}
		return "https://api." + name + ".ghe.com", nil
	case strings.EqualFold(host, "github.com") && (u.Port() == "" || u.Port() == "443"):
		if strings.Trim(u.Path, "/") != "" {
			return "", errors.New("base_url für github.com darf keinen Pfad enthalten (https://github.com)")
		}
		return githubAPI, nil
	}
	return root + "/api/v3", nil
}

// GitLabAPIURL leitet die API-Adresse aus der Server-Adresse (base_url) ab:
// `<base_url>/api/v4`. Ein abschließender "/" wird entfernt, ein Unterpfad
// (z. B. https://example.com/gitlab) bleibt erhalten.
func GitLabAPIURL(baseURL string) (string, error) {
	_, root, err := serverRoot(baseURL)
	if err != nil {
		return "", err
	}
	return root + "/api/v4", nil
}
