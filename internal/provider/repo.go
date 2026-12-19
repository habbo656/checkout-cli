package provider

// Repo ist ein Repository im einheitlichen Modell beider Provider.
type Repo struct {
	// Name ist der Repository-Name ohne Namespace (bei GitLab der Projektpfad,
	// z. B. "app"). Er bestimmt den Verzeichnisnamen beim Klonen.
	Name string
	// Owner ist der Eigentümer bzw. Namespace: bei GitHub User oder
	// Organisation, bei GitLab der Gruppenpfad, ggf. verschachtelt
	// ("gruppe/untergruppe").
	Owner string
	// SSHURL und HTTPSURL sind die Klon-URLs. Sie enthalten nie Zugangsdaten.
	SSHURL   string
	HTTPSURL string
	// WebURL ist die Adresse im Browser (optional).
	WebURL string
	// DefaultBranch ist der Standard-Branch; leer, wenn der Provider keinen liefert (z. B. leere Repos).
	DefaultBranch string
	// Provider ist der Name des Providers aus der Config (Config.Providers[].Name).
	Provider string

	Archived bool
	Fork     bool
	// Empty kennzeichnet ein Repo ohne Commits. Klonen ist erlaubt.
	Empty bool
}

// FullName ist "Owner/Name", z. B. "org/repo" oder "gruppe/untergruppe/app".
func (r Repo) FullName() string {
	if r.Owner == "" {
		return r.Name
	}
	return r.Owner + "/" + r.Name
}
