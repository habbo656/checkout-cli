# checkout-cli

Terminal-Tool zum Auschecken und Aktualisieren lokaler Git-Repositories von GitHub und GitLab.

> Status: in Entwicklung. Bisher umgesetzt sind das Grundgerüst, das Laden der Konfiguration und das Hauptmenü. Die Ansichten dahinter sind noch Platzhalter.

## Voraussetzungen

- Go 1.27 oder neuer
- `git` im `PATH`

## Starten

```sh
go run ./cmd/checkout-cli
```

Oder als Programmdatei bauen:

```sh
go build -o checkout-cli ./cmd/checkout-cli
./checkout-cli
```

## Bedienung

Nach dem Start zeigt das Tool das Hauptmenü (mit dem konfigurierten Zielverzeichnis in der Kopfzeile):

1. Auschecken
2. Aktualisieren
3. Branches löschen
4. Beenden

| Taste | Wirkung |
|---|---|
| `↑` / `↓`, `k` / `j` | Auswahl bewegen |
| `Enter` | Ausgewählten Eintrag öffnen |
| `1` – `4` | Eintrag direkt wählen |
| `q`, `Esc` | Im Hauptmenü: beenden |
| `Esc` | In einer Ansicht: zurück ins Hauptmenü |
| `Ctrl+C` | Überall: beenden |

In den Ansichten beendet `q` das Tool nicht, weil dort Texteingaben (z. B. Filter) möglich sind. Auschecken, Aktualisieren und Branches löschen zeigen bisher nur den Hinweis „Noch nicht umgesetzt“.

## Konfiguration

Die Konfiguration ist eine YAML-Datei. Es gibt zwei Ebenen, die zusammengeführt werden.

| Ebene | Pfad | Zweck |
|---|---|---|
| Root-Config | `$XDG_CONFIG_HOME/checkout-cli/config.yaml`, ohne gesetztes `$XDG_CONFIG_HOME`: `~/.config/checkout-cli/config.yaml` | Gemeinsame Einstellungen, z. B. alle Provider |
| Lokale Config | `.checkout-cli/config.yaml` im Ordner, in dem das Tool gestartet wird | Abweichungen für diesen Ordner |

So können in verschiedenen Ordnern unterschiedliche Konfigurationen gelten.

### Erster Start

Gibt es weder eine Root-Config noch eine lokale Config, legt das Tool eine Beispiel-Config als Root-Config an. Es gibt den Pfad aus und beendet sich. Passe die Datei an, setze die Token-Umgebungsvariablen und starte das Tool erneut.

### Aufbau

```yaml
# Ordner für alle Checkouts. Jedes Repo landet als <target_dir>/<repo> darin.
target_dir: ~/Projects

providers:
  - name: github                  # eindeutiger Name, wird in Meldungen angezeigt (siehe unten)
    type: github                  # github | gitlab
    base_url: https://github.com  # Server-Adresse, ohne API-Pfad
    token_env: GITHUB_TOKEN       # Name der Umgebungsvariable mit dem Token
    protocol: ssh                 # ssh | https
    orgs: [meine-org]             # optional, nur für github

  - name: sample-gitlab
    type: gitlab
    base_url: https://gitlab.example.com
    token_env: GITLAB_TOKEN
    protocol: https
    groups: [team-a]              # optional, nur für gitlab
```

### Felder

| Feld | Pflicht | Beschreibung |
|---|---|---|
| `target_dir` | ja | Ordner für alle Checkouts. Erlaubt sind `~` und Pfade relativ zur Config-Datei. Der Ordner muss existieren. |
| `providers[].name` | ja | Eindeutiger Name des Providers. Erscheint in Meldungen, wenn er harmlos ist (siehe oben). |
| `providers[].type` | ja | `github` oder `gitlab`. |
| `providers[].base_url` | ja | Adresse des Servers (Web-URL), bei beiden Providern ohne API-Pfad: GitHub `https://github.com` bzw. bei GitHub Enterprise Server z. B. `https://github.example.com`, GitLab `https://gitlab.com` oder eigener Server. Ein abschließender `/` wird entfernt. |
| `providers[].token_env` | ja | Name der Umgebungsvariable, die den Personal Access Token enthält. |
| `providers[].protocol` | ja | Klon-Protokoll: `ssh` oder `https`. |
| `providers[].orgs` | nein | Nur GitHub: Es werden nur Repos dieser Organisationen geladen. |
| `providers[].groups` | nein | Nur GitLab: Es werden nur Projekte dieser Gruppen geladen. |

Unbekannte Felder gelten als Fehler, damit Tippfehler auffallen. Alle Fehler werden gemeinsam gemeldet. Nur bei YAML-Syntaxfehlern bricht das Tool sofort ab. Eine Datei darf nur ein YAML-Dokument enthalten (kein `---`), und `name` darf pro Datei nur einmal vorkommen.

Alle Textfelder und Listeneinträge müssen YAML-Text sein. Zahlen, `true`/`false` und getaggte Werte wie `!!binary` werden als Typfehler gemeldet. Setze solche Werte in Anführungszeichen. Ein doppelter `name` wird gemeldet, der zweite Eintrag wird trotzdem vollständig geprüft.

**YAML-Anker und -Aliase:** Aliase auf Werte funktionieren (z. B. `base_url: &url https://github.com` und später `base_url: *url`, ebenso für Listen und ganze Provider-Einträge). Der YAML-Merge-Key `<<` wird bewusst **nicht** unterstützt und mit der Meldung „YAML-Merge-Key << wird nicht unterstützt“ abgelehnt. Gemeinsame Werte lassen sich stattdessen über Aliase auf einzelne Felder teilen.

`orgs` bei GitLab-Providern und `groups` bei GitHub-Providern sind ein Fehler, auch als leere Liste (`[]`). Ein explizit leeres `target_dir` ist ebenfalls ein Fehler, auch in der lokalen Config.

Fehlermeldungen wiederholen keine Werte aus der Config, damit versehentlich eingetragene Tokens nirgends auftauchen. Stattdessen nennen sie das Feld, die Zeile und die erlaubten Werte. Das gilt auch für unbekannte Feldnamen (nur die Zeile wird genannt) und für `token_env` (die Meldung nennt nicht den Namen der Variable). Einzige Ausnahme ist der Providername: Er steht in den Meldungen, wenn er harmlos ist (höchstens 40 Zeichen, nur Buchstaben, Ziffern, `_` und `-`, und kein Token-Präfix wie `ghp_` oder `github_pat_`). Sonst nennt die Meldung die Position des Providers, z. B. `provider #2`. `token_env` muss der Name einer Umgebungsvariable sein (kein Token-Präfix), und `base_url` darf keine Zugangsdaten (`user:passwort@`) enthalten.

#### `base_url`

`base_url` ist die Adresse, unter der du den Server im Browser erreichst. Die API-Adresse soll das Tool daraus selbst ableiten (geplant, noch nicht implementiert; bisher wird `base_url` nur geladen und geprüft). Einen API-Pfad wie `/api/v3` oder `/api/v4` darfst du **nicht** angeben, die Konfiguration wird sonst mit einem Fehler abgelehnt.

| Provider | `base_url` | API-Adresse (geplante Ableitung) |
|---|---|---|
| GitHub | `https://github.com` | `https://api.github.com` |
| GitHub Enterprise Server | `https://github.example.com` | `https://github.example.com/api/v3` |
| GitLab | `https://gitlab.com` oder eigener Server | `<base_url>/api/v4` |

`https://api.github.com` ist als `base_url` nicht erlaubt (auch nicht bei anderen Providern); verwende `https://github.com`. Ein abschließender `/` wird entfernt. Pfade ohne `api`-Segment, z. B. GitLab unter `https://example.com/gitlab`, sind erlaubt.

### Relative Pfade in `target_dir`

Relative Pfade beziehen sich auf den Ordner der Config-Datei. In einer lokalen Config (`<startordner>/.checkout-cli/config.yaml`) bedeutet daher `target_dir: ..` den Startordner.

### Zusammenführen von Root-Config und lokaler Config

- Ein `target_dir` aus der lokalen Config überschreibt das aus der Root-Config.
- Ein lokaler Provider mit demselben `name` ersetzt den Root-Eintrag vollständig. Einzelne Felder werden nicht übernommen.
- Lokale Provider mit neuem `name` werden ergänzt.

Beispiel: Die Root-Config enthält die Provider `github` und `sample-gitlab`. In einem Projektordner sollen die Repos in diesem Ordner landen, und für GitLab sollen nur die Projekte der Gruppe `team-b` erscheinen:

```yaml
# <projektordner>/.checkout-cli/config.yaml
target_dir: ..
providers:
  - name: sample-gitlab
    type: gitlab
    base_url: https://gitlab.example.com
    token_env: GITLAB_TOKEN
    protocol: https
    groups: [team-b]
```

### `--config`

```sh
checkout-cli --config /pfad/zur/config.yaml
```

Mit `--config` wird ausschließlich die angegebene Datei verwendet. Root-Config und lokale Config werden ignoriert, und es wird keine Beispiel-Config angelegt.

## Tokens

Tokens stehen nie in der Config, sondern nur in Umgebungsvariablen. Die Config enthält in `token_env` nur den Namen der Variable:

```sh
export GITHUB_TOKEN=ghp_...
export GITLAB_TOKEN=glpat-...
```

Für jeden Provider, dessen Variable nicht gesetzt ist, meldet das Tool beim Start einen Fehler.

### Benötigte Rechte

Das Tool liest die Repo-Liste über die API. Bei `protocol: https` nutzt es den Token außerdem zum Klonen und Aktualisieren. Bei `protocol: ssh` laufen Klonen und Aktualisieren über deinen SSH-Key, der Token wird dann nur für die API gebraucht.

#### GitHub

**Fine-grained Personal Access Token** (empfohlen):

| Einstellung | Wert |
|---|---|
| Resource owner | Dein Account oder die Organisation, deren Repos geladen werden sollen. Pro Organisation ist ein eigener Token nötig, und die Organisation muss fine-grained Tokens erlauben. |
| Repository access | „All repositories“ oder die gewünschten Repos |
| Repository permissions → Metadata | Read-only (wird automatisch gesetzt) |
| Repository permissions → Contents | Read-only, **nur bei `protocol: https`** |

**Classic Personal Access Token**:

| Scope | Wann |
|---|---|
| `repo` | Für private Repositories (Liste und Klonen per HTTPS). Für ausschließlich öffentliche Repos reicht `public_repo`. |
| `read:org` | Wenn `orgs` gesetzt ist bzw. Repos von Organisationen geladen werden sollen. |

Nutzt eine Organisation SAML-SSO, muss der Token zusätzlich für diese Organisation autorisiert werden („Configure SSO“ beim Token).

#### GitLab

Personal Access Token (gitlab.com und eigene Server gleichermaßen):

| Scope | Wann |
|---|---|
| `read_api` | Immer, für die Projekt- und Gruppenliste |
| `read_repository` | Nur bei `protocol: https`, zum Klonen und Aktualisieren |

Schreibrechte (`api`, `write_repository`) werden nicht benötigt.
