// Package provider lädt Repositories von GitHub und GitLab.
//
// # Überblick
//
//   - Repo ist das einheitliche Modell, Provider das Interface (ListRepos).
//   - FromConfig/New erzeugen aus der Config die Provider. Fehler beim
//     Erzeugen (fehlender Token, unbrauchbare base_url) stecken im Provider
//     und erscheinen beim Laden als Fehler dieses Providers, die anderen
//     bleiben unberührt.
//   - LoadAll lädt alle Provider parallel und liefert je Provider ein Result.
//   - Repo.CloneSpec liefert zum konfigurierten `protocol` die passende
//     Klon-URL und den git.Transport; das Klon-Ticket nutzt beides gemeinsam.
//   - GitHubAPIURL und GitLabAPIURL leiten die API-Adresse aus base_url ab.
//   - Error ist der gemeinsame Fehlertyp der Provider (Kategorie, HTTP-Status).
//
// # Vertrag für Provider-Implementierungen (GitHub, GitLab)
//
//   - ListRepos arbeitet die Pagination vollständig ab, beachtet ctx
//     (Abbruch aus der TUI) und liefert bei einem Fehler keine Teilergebnisse
//     (nil, err). Archivierte Repos, Forks und leere Repos werden mitgeladen
//     und nur markiert.
//   - Repo.Provider wird von LoadAll auf Info.Name gesetzt.
//   - Der Token (Settings.Token) steht nur im Authorization-Header. Er darf
//     nie in Fehlermeldungen, URLs oder Logs landen. HTTP-Fehler werden mit
//     NewHTTPError aus Status und Headern gebildet (ohne Response-Body),
//     Transportfehler mit NewNetworkError. Beide Meldungen wiederholen weder
//     URL noch Token.
//   - Settings gibt sich nie mit Token aus (%v, %+v, %#v, slog).
package provider
