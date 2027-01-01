# checkout-cli

Terminal-Tool zum Auschecken und Aktualisieren lokaler Git-Repositories von GitHub und GitLab.

> Status: in Entwicklung. Bisher umgesetzt sind das Grundgerüst, das Laden der Konfiguration und das Hauptmenü. „Repo-Liste pflegen“, „Auschecken / Aktualisieren“ und „Branches pflegen“ (erste Version: Branches löschen) und „Repository entfernen“ sind umgesetzt. Die Repos liegen im Ordner, in dem das Tool gestartet wird (Startordner).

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

Nach dem Start zeigt das Tool das Hauptmenü im Stil des Midnight Commander (blauer Doppelrahmen mit Titel, Tabelle *Nr.* / *Menüpunkt* mit farbigem Auswahlbalken, Startordner im Statusbereich unter der Tabelle, Tastenleiste unten; füllt das Terminal ab 80×24):

1. Repo-Liste pflegen
2. Auschecken / Aktualisieren
3. Branches pflegen
4. Repository entfernen
5. Beenden

| Taste | Wirkung |
|---|---|
| `↑` / `↓`, `k` / `j` | Auswahl bewegen |
| `Enter` | Ausgewählten Eintrag öffnen |
| `1` – `5` | Eintrag direkt wählen |
| `q`, `Esc` | Im Hauptmenü: beenden |
| `Esc` | In einer Ansicht: zurück ins Hauptmenü |
| `Ctrl+C` | Überall: beenden |

In den Ansichten beendet `q` das Tool nicht, weil dort Texteingaben (z. B. Filter) möglich sind.

### Repo-Liste pflegen

Die Ansicht lädt die Repos aller konfigurierten Provider (mit Hinweis „lädt…“). Fällt ein Provider aus, steht seine Fehlermeldung im Statusbereich unter der Tabelle, die übrigen Provider werden trotzdem angezeigt. Angehakt sind die Repos, die schon in der Repo-Liste (`repos:` der lokalen Config, siehe unten) stehen. Gespeicherte Repos, die der Provider nicht mehr liefert (oder deren Provider nicht mehr in der Config steht), bleiben angehakt und sind mit `[nicht gefunden]` markiert; du kannst sie abwählen. Fiel der Provider selbst aus, ist unbekannt, ob das Repo noch existiert, daher fehlt dann die Markierung. Weitere Hinweise: `archiviert`, `Fork`, `leer` (ohne Commits; Klonen ist erlaubt).

**Layout:** Die Ansicht nutzt das Midnight-Commander-Layout (siehe Hauptmenü): Tabelle mit den Spalten *Auswahl* (`[x]` / `[ ]`), *Repo*, *Provider* und *Hinweis* (die obigen Hinweise, mehrere durch Komma getrennt), die Zeile unter dem Cursor ist ein farbiger Balken. Unter der Tabelle steht der Statusbereich: Zähler („Angehakt: X von Y“), die Suche bzw. der Filter samt Stand von `A` und `F` (`Archivierte (A): aus · Forks (F): aus`), die Namensrückfrage, Meldungen und die Fehler der Provider. Die Tastenleiste unten zeigt die gerade gültigen Tasten; wegen der Breite von 80 Spalten fehlen dort `j`/`k` (wie `↑`/`↓`) sowie `A` und `F` (stehen im Statusbereich). Die Bedienung ist unverändert.

| Taste | Wirkung |
|---|---|
| `↑` / `↓`, `k` / `j` | Cursor bewegen (die Liste scrollt) |
| `Leertaste` | Repo an- bzw. abhaken |
| `a` / `n` | Alle **sichtbaren** (gefilterten) Repos an- bzw. abhaken |
| `/` | Suche öffnen: Text eintippen (Teiltext in Provider, Pfad und Name, ohne Groß-/Kleinschreibung), `Enter` übernimmt den Filter, `Esc` leert die Suche und schließt sie |
| `A` / `F` | Archivierte Repos / Forks ein- bzw. ausblenden (Standard: ausgeblendet) |
| `s` | Speichern (die Ansicht bleibt offen) |
| `Esc` | Zurück. Bei ungespeicherten Änderungen fragt das Tool: `s` speichern, `v` verwerfen, `Esc` abbrechen |

Zähler: „Angehakt: X von Y“ (Y alle bekannten Repos, auch ausgeblendete). Beim Speichern wird die Liste nach Provider und Pfad sortiert in die lokale Config geschrieben; der Ordnername (`dir`) ist der Repo-Name. **Namenskollision:** Beim Anhaken prüft das Tool den Ordnernamen. Er ist belegt, wenn ein anderes angehaktes Repo denselben Namen hat (ohne Beachtung der Groß-/Kleinschreibung) oder wenn `<startordner>/<dir>` schon existiert und kein Klon dieses Repos ist (kein eigenes Git-Repo oder `origin` stimmt weder mit der SSH- noch mit der HTTPS-URL überein; Groß-/Kleinschreibung, ein abschließendes `/` und `.git` zählen nicht). Dann fragt das Tool im Statusbereich nach einem anderen Verzeichnisnamen: Tippen, `Enter` prüft den Namen erneut (bei Ablehnung steht der Grund da, die Frage bleibt offen) und hakt das Repo mit dem neuen Namen an, der als `dir` gespeichert wird. `Esc` bricht ab, dann bleibt das Repo nicht angehakt. Ein vorhandener Klon dieses Repos ist als Name erlaubt. Bei `a` (alle sichtbaren anhaken) fragt das Tool nicht nach; Repos mit Namenskollision bleiben abgehakt und werden gezählt, hake sie einzeln mit der Leertaste an. Beim Verlassen bricht das Tool ein laufendes Laden ab. Ist die gespeicherte Repo-Liste ungültig, zeigt die Ansicht die Fehler, und nur `Esc` wirkt.

### Auschecken / Aktualisieren

Die Ansicht arbeitet immer die ganze Repo-Liste (`repos:`, siehe unten) ab. Vorher zeigt sie eine Übersicht: pro Eintrag, ob der Ordner `<startordner>/<dir>` ausgecheckt ist, der aktuelle Branch und ob es lokale Änderungen gibt. Ein Ordner ohne Git-Repo steht als „Ordner ohne Git-Repo“ da.

| Taste | Wirkung |
|---|---|
| `w` | Schalter „Vor dem Aktualisieren auf Default-Branch wechseln“ ein-/ausschalten (Standard aus; nur vor dem Start) |
| `Enter` | Alle Einträge auschecken bzw. aktualisieren (nur einmal pro Öffnen) |
| `↑` / `↓`, `k` / `j` | Cursor bewegen (die Liste scrollt) |
| `d` | Details zum Eintrag unter dem Cursor: der Text von git (nur bei Fehlern, nur auf Wunsch). `Esc` oder `d` schließt sie |
| `Esc` | Zurück. Wird gerade an Repos gearbeitet, fragt das Tool nach: `1` oder `Esc` arbeitet weiter, `2` bricht ab und verlässt die Ansicht |

**Abbrechen bei laufender Arbeit:** Nach der Bestätigung brechen laufende Klone und Fetches ab, wartende Repos starten nicht mehr. Hat ein Update schon begonnen (Stash, Branch-Wechsel, Pull), wird es noch beendet, ein Pull höchstens 10 Sekunden lang; erst dann schließt sich die Ansicht. Bleibt in einem Repo etwas zurück (Änderungen im Stash, Konflikt), bleibt sie offen und zeigt es. `Ctrl+C` beendet ohne Nachfrage, das Programm wartet danach ebenso auf begonnene Updates und gibt solche Hinweise im Terminal aus.

Pro Eintrag gilt:

- **Ordner fehlt:** `git clone` (Klon-URL und Transport nach dem `protocol` des Providers).
- **Ordner vorhanden:** `git fetch` (inkl. `git remote set-head origin --auto`), dann `git pull --rebase --autostash`. Lokale Änderungen bleiben dabei erhalten (`--autostash`), ohne Rückfrage; das Repo bleibt auf seinem Branch. Ist der Schalter an, wechselt ein Repo vorher auf den Default-Branch (lokal aus `origin/HEAD`, nach dem Fetch aufgefrischt), wenn es auf einem anderen Branch oder detached steht; das zählt als „aktualisiert“. Lässt sich der Default-Branch nicht ermitteln, ist das ein Fehler.
- **Schalter an, Repo muss wechseln und hat uncommittete Änderungen** (nur versionierte Dateien): Das Tool fragt pro Repo (die Fragen kommen nacheinander, die übrigen Repos laufen weiter; Antwort mit den Tasten `1`–`5`, `Esc` verlässt die Ansicht):
  1. **Überspringen:** Repo bleibt unverändert und wird nicht aktualisiert (der Fetch ist schon gelaufen). Ergebnis „übersprungen“.
  2. **Stashen:** `git stash`, auf den Default-Branch wechseln, aktualisieren. Der Stash bleibt liegen.
  3. **Stashen + zurückholen:** wie Stashen, danach `git stash pop` auf dem Default-Branch. Bei einem Konflikt fragt das Tool für dieses Repo (Tasten `1`/`2`, `Esc` verlässt die Ansicht): `1` **Nur melden** – der Konfliktzustand bleibt im Repo; `2` **Zurücksetzen + melden** – der Konflikt wird verworfen (`git reset --hard HEAD`, das Repo steht sauber auf dem Default-Branch). In beiden Fällen bleibt der Stash erhalten, und das Repo erscheint mit dem Ergebnis „Konflikt“ (Hinweis unter der Liste, Text von git per `d`). Bricht man danach den Vorgang ab, entfällt eine noch offene Konfliktfrage wie „Nur melden“. Ein Repo im Konfliktzustand lässt sich beim Zurücksetzen nach Abbruch nicht zurückwechseln (Fehler für dieses Repo, nichts wird erzwungen); nach „Zurücksetzen + melden“ gelingt es.
  4. **Nur aktualisieren:** nicht wechseln, den aktuellen Branch mit `git pull --rebase --autostash` aktualisieren.
  5. **Vorgang abbrechen:** Es starten keine weiteren Repos, offene Fragen entfallen. Bereits laufende Repos werden noch fertig bearbeitet. Die Zeilen der nicht bearbeiteten Repos zeigen „abgebrochen“. Danach fragt das Tool (sobald nichts mehr läuft):
     - `1` **Belassen:** Die Repos bleiben im aktuellen Zustand, die Zusammenfassung („Abgebrochen: …“) erscheint. `Esc` wirkt wie Belassen und verlässt die Ansicht.
     - `2` **Zurücksetzen:** Bei allen Repos, in denen das Tool etwas getan hat, werden Branch-Wechsel und Stashes rückgängig gemacht: Zurückgeholte Änderungen kommen wieder in den Stash, das Repo wechselt auf den ursprünglichen Branch (bei detached HEAD auf den ursprünglichen Commit), der Stash wird dort zurückgeholt. Bereits durchgeführte Klone und Updates (Pulls) bleiben erhalten. Die Zeile zeigt „zurückgesetzt“; scheitert das Zurücksetzen eines Repos (z. B. weil der ursprüngliche Branch nicht mehr existiert), steht dort „Zurücksetzen fehlgeschlagen“ mit der Fehlermeldung (Text von git per `d`), der Stash bleibt dann erhalten, und die übrigen Repos werden trotzdem zurückgesetzt. Die Zusammenfassung zählt die zurückgesetzten Repos und die Fehler.

  **Fehler nach dem Stashen:** Scheitert der Wechsel, oder bei „Stashen + zurückholen“ der Pull, stellt das Tool Branch und Änderungen wieder her. Geht das nicht (z. B. Konflikt beim Pull) oder war „Stashen“ gewählt, sagt die Fehlermeldung, dass die Änderungen noch im Stash liegen. Das Tool fasst nur seinen eigenen Stash an. Änderungen in Submodulen legt git nicht in den Stash, sie bleiben im Arbeitsverzeichnis.

  Das Tool merkt sich pro Repo, was es getan hat (Stash angelegt, Branch gewechselt, Stash zurückgeholt).
- **Ordner ohne Git-Repo, mit anderem `origin` als dem Eintrag (SSH- oder HTTPS-URL) oder mit unbekanntem Provider:** Fehler, der Ordner bleibt unverändert.

Die Einträge werden parallel bearbeitet, höchstens 8 gleichzeitig; die übrigen stehen auf „wartet“. Ein Fehler stoppt die anderen nicht. Am Ende zeigt jede Zeile ihr Ergebnis (`geklont`, `aktualisiert`, `unverändert`, `Fehler`, `Konflikt`), im Statusbereich steht die Zusammenfassung. „aktualisiert“ heißt, dass sich der Commit des Branches geändert hat. Bei einem Konflikt (Rebase oder Zurückholen der lokalen Änderungen) bricht das Tool nichts ab: Der Konfliktzustand bleibt im Repo, löse ihn dort von Hand. Im Statusbereich steht die kurze Fehlermeldung des Eintrags unter dem Cursor (nur Unterkommando und Exit-Code); den Text von git zeigt erst `d`. Ist die Repo-Liste leer oder ungültig, zeigt die Ansicht einen Hinweis, und nur `Esc` wirkt.

**Layout:** Die Ansicht nutzt das Midnight-Commander-Layout (siehe Hauptmenü): Tabelle mit den Spalten *Repo*, *Provider* und *Status* (vor dem Start der lokale Zustand, danach der Fortschritt bzw. das Ergebnis), die Zeile unter dem Cursor ist ein farbiger Balken. Unter der Tabelle steht der Statusbereich: Zusammenfassung, der Schalter „Vor dem Aktualisieren auf Default-Branch wechseln“ (`[x]` / `[ ]`) und darunter die Nachfrage mit ihren Antworten bzw. die Fehlermeldung des Eintrags unter dem Cursor. Die Tastenleiste unten zeigt die gerade gültigen Tasten (Übersicht: `↑↓/jk bewegen`, `w Default-Branch`, `Enter alle aktualisieren`, `Esc zurück`; bei einer Nachfrage `1-5 Antwort wählen`, bei der Konflikt- und der Abbruchfrage `1`/`2` einzeln). Die Details (`d`) füllen den Rahmen. Die Bedienung ist unverändert.

### Branches pflegen

Erste Version: gemergte lokale Branches **eines** Repos mit einer Aktion löschen. Das Löschen geht nie über mehrere Repos hinweg.

1. **Repo wählen:** Die Ansicht listet die Einträge der Repo-Liste (`repos:`), deren Ordner `<startordner>/<dir>` ausgecheckt ist (eigenes `.git`). Nicht ausgecheckte Einträge fehlen. Neben jedem Repo steht die Zahl seiner lokalen Branches ohne die gesperrten (Default-Branch, aktueller Branch), z. B. `(3 Branches)`. Die Zahlen werden beim Öffnen der Ansicht im Hintergrund geladen (bis dahin `(…)`), die Auswahl bleibt bedienbar; lässt sich eine Zahl nicht ermitteln (z. B. `origin/HEAD` fehlt), steht `(Anzahl unbekannt: …)`. Ist keiner ausgecheckt, steht ein Hinweis da, und nur `Esc` wirkt. Ist die Repo-Liste ungültig, zeigt die Ansicht die Fehler, und nur `Esc` wirkt.
2. **Branches ankreuzen:** Nach `Enter` zeigt die Ansicht die lokalen Branches des Repos (keine Remote-Branches). Der **Default-Branch** (lokal aus `origin/HEAD`) und der **aktuelle Branch** sind sichtbar, aber gesperrt (`[-]`, mit Grund) und nicht auswählbar. Steht das Repo auf keinem Branch (detached HEAD), ist nur der Default-Branch gesperrt. Lässt sich der Default-Branch nicht ermitteln (`origin/HEAD` fehlt), zeigt die Ansicht einen Fehler und löscht nichts; aktualisiere das Repo dann zuerst unter „Auschecken / Aktualisieren“.
3. **Bestätigen:** `Enter` fragt nach (nur mit mindestens einem angekreuzten Branch): `1` löscht, `2` oder `Esc` bricht ab (die Auswahl bleibt).
4. **Ergebnis:** Gelöscht wird mit `git branch -d`, also nur gemergte Branches, nacheinander. Die Ansicht zeigt pro Branch `gelöscht`, `nicht gelöscht: nicht gemergt` oder `Fehler: …`; ein Fehler stoppt die übrigen nicht. Ungemergte Branches bleiben bestehen.

| Taste | Wirkung |
|---|---|
| `↑` / `↓`, `k` / `j` | Cursor bewegen (die Liste scrollt) |
| `Enter` | Repo wählen / ausgewählte Branches zur Bestätigung vorlegen |
| `Leertaste` | Branch an- bzw. abhaken (gesperrte Branches nicht) |
| `1` / `2` | In der Nachfrage: löschen / abbrechen |
| `Esc` | Einen Schritt zurück: Ergebnis oder Branch-Liste → Repo-Auswahl → Hauptmenü |

**Layout (Prototyp):** Diese Ansicht ist die erste im Stil des Midnight Commander: blaues Farbschema, Doppelrahmen mit Titel und Tabellen mit senkrechten Spaltentrennern, die an Rahmen und Trennlinien anschließen (Repo-Auswahl: *Repo* / *Branches*, Branch-Liste: *Auswahl* / *Branch* / *Hinweis*, Ergebnis: *Branch* / *Ergebnis*). Unter der Tabelle steht, durch eine Trennlinie abgesetzt, der Statusbereich (Repo, Zähler, Nachfrage). Die Zeile unter dem Cursor ist ein farbiger Balken über die ganze Breite. Die Tastenleiste liegt als eigene Zeile unter dem Rahmen, die Felder stehen kompakt von links (Taste hell auf dunklem Grund, Beschriftung auf Cyan). Die Ansicht füllt das Terminal (ab 80×24) und passt sich bei Größenänderung an. Die Bedienung ist unverändert; in der Repo-Auswahl steht die Branch-Zahl ohne Klammern (`…` während des Ladens). Die übrigen Ansichten folgen nach Abnahme.

### Repository entfernen

Entfernt **ein** Repo pro Durchgang: Der Ordner `<startordner>/<dir>` wird gelöscht und der Eintrag aus `repos:` genommen.

1. **Repo wählen:** Die Ansicht listet alle Einträge der Repo-Liste; Einträge, deren Ordner fehlt, tragen den Status `nicht ausgecheckt`. Ist die Repo-Liste leer oder ungültig, zeigt die Ansicht einen Hinweis bzw. die Fehler, und nur `Esc` wirkt.
2. **Prüfen:** Nach `Enter` ermittelt das Tool die ungesicherte Arbeit (ohne Netzwerkzugriff, nach dem lokalen Stand der Remote-Branches): uncommittete Änderungen (auch untracked Files) und lokale Branches mit ungepushten Commits (kein Upstream und Commits, die in keinem Remote-Branch stehen, oder Commits vor dem Upstream), bei detached HEAD auch Commits, die in keinem Branch stehen. Stashes und ignorierte Dateien zählen nicht. `Esc` bricht die Prüfung ab. Lässt sie sich nicht durchführen (z. B. Ordner ohne eigenes Git-Repo), meldet die Ansicht den Grund und entfernt nichts.
3. **Bestätigen:** Das Tool fragt immer nach: `1` entfernt, `2` oder `Esc` bricht ab. Gibt es ungesicherte Arbeit, steht darüber im Statusbereich eine rot hinterlegte Warnung mit der Auflistung (Änderungen, Branches mit Anzahl der Commits); sind es mehr Branches, als der Statusbereich fasst, wird die Liste gekürzt („… und N weitere Branches“), die Nachfrage bleibt sichtbar. Fehlt der Ordner, wird nur der Listeneintrag entfernt.
4. **Ergebnis:** Zuerst wird der Ordner gelöscht, danach der Eintrag aus `.checkout-cli/config.yaml` genommen. Bei Erfolg kehrt die Ansicht direkt zur aktualisierten Repo-Auswahl zurück (der Cursor steht auf dem Nachbar-Eintrag) und zeigt im Statusbereich kurz `<repo> entfernt`; die Meldung verschwindet mit der nächsten Taste. Scheitert das Löschen, bleibt der Eintrag erhalten, scheitert das Schreiben der Liste, bleibt er in der Liste; in beiden Fällen zeigt die Ansicht den Fehler, und `Esc` führt zur Repo-Auswahl.

| Taste | Wirkung |
|---|---|
| `↑` / `↓`, `k` / `j` | Cursor bewegen (die Liste scrollt) |
| `Enter` | Repo wählen |
| `1` / `2` | In der Nachfrage: entfernen / abbrechen |
| `Esc` | Einen Schritt zurück: Nachfrage oder Fehlerergebnis → Repo-Auswahl → Hauptmenü |

**Layout:** Die Ansicht nutzt das Midnight-Commander-Layout (siehe Hauptmenü): Tabelle mit den Spalten *Repo*, *Provider* und *Status* (`ausgecheckt` / `nicht ausgecheckt`), die Zeile unter dem Cursor ist ein farbiger Balken. Die Tabelle bleibt in allen Schritten sichtbar, der Cursor steht auf dem gewählten Repo. Unter der Tabelle steht der Statusbereich: Repo-Auswahl-Hinweis, Prüfung, Warnung und Nachfrage bzw. Fehlerergebnis, nach dem Entfernen die Erfolgsmeldung. Die Tastenleiste unten zeigt die gerade gültigen Tasten (Auswahl: `↑↓/jk bewegen`, `Enter Repo entfernen`, `Esc zurück`; Nachfrage: `1 Entfernen`, `2 Abbrechen`, `Esc Abbrechen`).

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
| `providers[].name` | ja | Eindeutiger Name des Providers, 1–40 Zeichen aus Buchstaben, Ziffern, `-` und `_` (kein Token-Präfix wie `ghp_`). Andere Namen lehnt die Config ab („provider #N: name muss 1–40 Zeichen aus Buchstaben, Ziffern, - und _ sein“). Der Name steht in Meldungen, in der Ansicht und in der Repo-Liste. |
| `providers[].type` | ja | `github` oder `gitlab`. |
| `providers[].base_url` | ja | Adresse des Servers (Web-URL), bei beiden Providern ohne API-Pfad: GitHub `https://github.com` bzw. bei GitHub Enterprise Server z. B. `https://github.example.com`, GitLab `https://gitlab.com` oder eigener Server. Ein abschließender `/` wird entfernt. |
| `providers[].token_env` | ja | Name der Umgebungsvariable, die den Personal Access Token enthält. |
| `providers[].protocol` | ja | Klon-Protokoll: `ssh` oder `https`. |
| `providers[].orgs` | nein | Nur GitHub: Es werden nur Repos dieser Organisationen geladen. |
| `providers[].groups` | nein | Nur GitLab: Es werden nur Projekte dieser Gruppen geladen. |

Unbekannte Felder gelten als Fehler, damit Tippfehler auffallen. Alle Fehler werden gemeinsam gemeldet. Nur bei YAML-Syntaxfehlern bricht das Tool sofort ab. Eine Datei darf nur ein YAML-Dokument enthalten (kein `---`), und `name` darf pro Datei nur einmal vorkommen.

Alle Textfelder und Listeneinträge müssen YAML-Text sein. Zahlen, `true`/`false` und getaggte Werte wie `!!binary` werden als Typfehler gemeldet. Setze solche Werte in Anführungszeichen. Ein doppelter `name` wird gemeldet, der zweite Eintrag wird trotzdem vollständig geprüft.

**YAML-Anker und -Aliase:** Aliase auf Werte funktionieren (z. B. `base_url: &url https://github.com` und später `base_url: *url`, ebenso für Listen und ganze Provider-Einträge). Der YAML-Merge-Key `<<` wird bewusst **nicht** unterstützt und mit der Meldung „YAML-Merge-Key << wird nicht unterstützt“ abgelehnt. Gemeinsame Werte lassen sich stattdessen über Aliase auf einzelne Felder teilen.

`orgs` bei GitLab-Providern und `groups` bei GitHub-Providern sind ein Fehler, auch als leere Liste (`[]`).

Fehlermeldungen wiederholen keine Werte aus der Config, damit versehentlich eingetragene Tokens nirgends auftauchen. Stattdessen nennen sie das Feld, die Zeile und die erlaubten Werte. Das gilt auch für unbekannte Feldnamen (nur die Zeile wird genannt) und für `token_env` (die Meldung nennt nicht den Namen der Variable). Einzige Ausnahme ist der Providername. Er darf nur harmlos sein (höchstens 40 Zeichen, nur Buchstaben, Ziffern, `_` und `-`, kein Token-Präfix wie `ghp_` oder `github_pat_`), sonst lehnt die Config ihn ab; die Meldung nennt dann die Position des Providers, z. B. `provider #2`. Deshalb kann der Name unbedenklich in Meldungen und in der Repo-Liste stehen. `token_env` muss der Name einer Umgebungsvariable sein (kein Token-Präfix), und `base_url` darf keine Zugangsdaten (`user:passwort@`) enthalten.

#### `base_url`

`base_url` ist die Adresse, unter der du den Server im Browser erreichst. Die API-Adresse leitet das Tool daraus selbst ab. Einen API-Pfad wie `/api/v3` oder `/api/v4` darfst du **nicht** angeben, die Konfiguration wird sonst mit einem Fehler abgelehnt.

| Provider | `base_url` | API-Adresse (abgeleitet) |
|---|---|---|
| GitHub | `https://github.com` | `https://api.github.com` |
| GitHub Enterprise Server | `https://github.example.com` | `https://github.example.com/api/v3` |
| GitLab | `https://gitlab.com` oder eigener Server | `<base_url>/api/v4` |

**Verwende für echte Tokens immer eine `https://`-Adresse.** Bei `http://` sendet das Tool den Token unverschlüsselt über das Netz. Das Tool folgt außerdem keinen HTTP-Weiterleitungen der API (eine Weiterleitung wird als Fehler gemeldet), damit der Token nie an einen anderen Server geht; ein `http://`-Server, der auf `https://` umleitet, muss deshalb direkt mit `https://` konfiguriert werden.

`https://api.github.com` ist als `base_url` nicht erlaubt (auch nicht bei anderen Providern); verwende `https://github.com`. Ein abschließender `/` wird entfernt. Pfade ohne `api`-Segment, z. B. GitLab unter `https://example.com/gitlab`, sind erlaubt.

### Startordner

Die Repos liegen im Ordner, in dem das Tool gestartet wird (auch bei `--config`). Ein Feld `target_dir` gibt es nicht mehr. Steht es noch in einer Config, meldet das Tool „target_dir wird nicht mehr unterstützt; Repos liegen im Startordner“. Entferne es dann aus der Datei.

### Zusammenführen von Root-Config und lokaler Config

- Ein lokaler Provider mit demselben `name` ersetzt den Root-Eintrag vollständig. Einzelne Felder werden nicht übernommen.
- Lokale Provider mit neuem `name` werden ergänzt.

Beispiel: Die Root-Config enthält die Provider `github` und `sample-gitlab`. In einem Projektordner sollen für GitLab nur die Projekte der Gruppe `team-b` erscheinen:

```yaml
# <projektordner>/.checkout-cli/config.yaml
providers:
  - name: sample-gitlab
    type: gitlab
    base_url: https://gitlab.example.com
    token_env: GITLAB_TOKEN
    protocol: https
    groups: [team-b]
```

### Repo-Liste (`repos:`)

Welche Repos zu einem Startordner gehören, steht im Abschnitt `repos:` der lokalen Config (`<startordner>/.checkout-cli/config.yaml`). Diesen Abschnitt pflegt normalerweise das Tool („Repo-Liste pflegen“); du musst ihn nicht von Hand schreiben. Beim Speichern ersetzt das Tool nur diesen Abschnitt, der Rest der Datei und seine Kommentare bleiben erhalten. Fehlen Datei oder Ordner, werden sie angelegt.

```yaml
repos:
  - provider: github                       # Name des Providers aus der Config
    path: sample/foo                       # voller Pfad, bei GitLab auch gruppe/untergruppe/foo
    dir: foo                               # Ordnername im Startordner
    ssh_url: git@github.com:sample/foo.git
    https_url: https://github.com/sample/foo.git
```

Alle fünf Felder sind Pflicht. `dir` muss eindeutig sein (ohne Beachtung der Groß-/Kleinschreibung; Σ, σ und ς gelten als gleich, I und ı nicht) und ein einfacher Ordnername: nicht leer, nicht `.` oder `..`, ohne `/`, `\` und Steuerzeichen. Die URLs dürfen keine Zugangsdaten (`user:passwort@`, bei https auch kein `token@`), keine Query (`?`) und kein Fragment (`#`) enthalten; bei `ssh_url` ist `git@host:pfad` erlaubt. `https_url` darf in der Liste auch mit `http://` beginnen (selbst gehosteter GitLab), geklont wird bei `protocol: https` aber nur mit `https://`. Ungültige Einträge meldet das Tool mit ihrer Position (`repos #2`), ohne die Werte zu wiederholen. Ein Eintrag, dessen `provider` nicht (mehr) in der Config steht, ist kein Fehler; er bleibt erhalten und wird in der Ansicht markiert.

`repos:` ist nur in der lokalen Config erlaubt. Steht es in der Root-Config oder in einer mit `--config` angegebenen Datei, meldet das Tool einen Fehler. Ebenso lehnt das Tool ein `--config` ab, das auf `.checkout-cli/config.yaml` des Startordners zeigt („--config darf nicht auf .checkout-cli/config.yaml zeigen; ohne --config starten“). Beim Speichern prüft das Tool, dass die neue Datei wieder lesbar ist; sonst bleibt die alte unverändert.

### `--config`

```sh
checkout-cli --config /pfad/zur/config.yaml
```

Mit `--config` wird ausschließlich die angegebene Datei verwendet. Root-Config und lokale Config werden ignoriert, und es wird keine Beispiel-Config angelegt. Die Repo-Liste gehört trotzdem zum Startordner: Sie wird auch bei `--config` aus der lokalen Config `<startordner>/.checkout-cli/config.yaml` gelesen und dorthin geschrieben, nicht in die angegebene Datei.

## Git-Zugriff

Das Tool ruft die lokale `git`-CLI auf und schaltet ihre interaktiven Abfragen ab. Es soll keine Passwort-, Passphrase- oder Host-Key-Abfragen geben; fehlen Voraussetzungen, endet der Befehl in der Regel mit einem Fehler. Eine Garantie gibt das nicht, denn das Verhalten hängt auch von `git`, `ssh` und deiner Konfiguration ab. Bei jedem Aufruf gilt:

- Es werden keine Askpass-Programme benutzt (`GIT_ASKPASS`, `core.askPass`, `SSH_ASKPASS` sind abgeschaltet, `DISPLAY` und `WAYLAND_DISPLAY` werden nicht weitergegeben) und `GIT_TERMINAL_PROMPT=0` gesetzt. Setzt du diese Variablen schon in deiner Umgebung, überschreibt das Tool sie für `git`.
- **Credential-Helper des Systems werden nicht genutzt.** Das Tool leert die Helper-Liste (`credential.helper`) aus System-, Nutzer- und Repo-Config, also z. B. den macOS-Schlüsselbund (`osxkeychain`) oder den Git Credential Manager. Bei `protocol: https` kommt der Token ausschließlich aus der Umgebungsvariable aus `token_env`. Das Tool übergibt ihn beim Klonen, `fetch` und `pull` über einen eigenen Credential-Helper, nur für den Host aus `base_url`, und speichert ihn nicht in `.git/config`.
- Bei Befehlen, die ein Remote ansprechen, setzt das Tool `GIT_SSH_COMMAND` so, dass `-o BatchMode=yes` direkt hinter dem `ssh`-Programm und vor deinen eigenen Optionen steht. OpenSSH nimmt bei einer Option den ersten Wert; ein `-o BatchMode=no` von dir hat dadurch keine Wirkung. Dein `~/.ssh/config` bleibt wirksam. Als Grundlage dient dein `GIT_SSH_COMMAND`, sonst `core.sshCommand`, sonst `ssh`.
- Bei `protocol: https` startet das Tool `git` nur mit erlaubtem Protokoll https. Dafür setzt es `GIT_ALLOW_PROTOCOL=https` (hat laut git-Doku Vorrang vor allen `protocol.*.allow`-Einstellungen, auch `protocol.ssh.allow=always` in deiner Config, und überschreibt einen selbst gesetzten Wert) sowie `protocol.allow=never` und `protocol.https.allow=always`. Bei `ssh` bleibt ein von dir gesetztes `GIT_ALLOW_PROTOCOL` unverändert. Die SSH-Prüfungen unten entfallen dann, auch ein gesetztes `GIT_SSH` stört nicht. Dafür kann z. B. eine `url.<neu>.insteadOf`-Umschreibung in deiner Git-Config kein ssh starten, und Klartext-`http` ist ausgeschlossen. (Der Transport wird beim Klonen und bei `fetch`/`pull` aus dem `protocol` des Providers abgeleitet.)
- **Bei SSH (oder unbekanntem Protokoll) bricht das Tool ab, statt ohne BatchMode zu starten,** wenn es den `ssh`-Aufruf nicht sicher anpassen kann (Fehler „ssh-Aufruf lässt sich nicht mit BatchMode absichern“):
  - Es ist nur `GIT_SSH` gesetzt. Das wird nicht unterstützt; verwende `GIT_SSH_COMMAND` (z. B. `GIT_SSH_COMMAND="/pfad/zu/ssh -i ~/.ssh/schluessel"`).
  - `core.sshCommand` lässt sich nicht lesen (z. B. kaputte Git-Config).
  - `GIT_SSH_COMMAND` bzw. `core.sshCommand` ist nicht eindeutig auswertbar. Erlaubt ist ein Programm (ggf. in Anführungszeichen oder mit `~/`), gefolgt von Optionen. Nicht erlaubt sind z. B. Variablenzuweisungen (`FOO=bar ssh`), Wrapper (`env`, `exec`, `sudo`), Expansionen im Programmnamen (`$VAR`, Backticks) und Shell-Operatoren (`;`, `|`, `&&`, `>`). Das Programm muss `-o`-Optionen wie OpenSSH verstehen.

### SSH-Voraussetzungen (`protocol: ssh`)

1. **Schlüssel geladen:** Dein Schlüssel muss im `ssh-agent` bzw. unter macOS im Schlüsselbund geladen sein, weil das Tool keine Passphrase abfragen kann. Beispiel macOS: `ssh-add --apple-use-keychain ~/.ssh/id_ed25519`; in `~/.ssh/config` helfen `AddKeysToAgent yes` und `UseKeychain yes`. Unter Linux: `ssh-add ~/.ssh/id_ed25519`.
2. **Host-Key vorab bestätigen:** Verbinde dich einmal außerhalb des Tools, z. B. `ssh -T git@github.com`, und bestätige den Host-Key. Prüfe dabei den angezeigten Fingerprint gegen eine vertrauenswürdige Quelle, etwa die veröffentlichten Fingerprints des Anbieters oder die Angabe deines Server-Administrators bei eigenen Servern. Schalte die Host-Key-Prüfung **nicht** ab (`StrictHostKeyChecking no`), sonst ist die Verbindung gegen Man-in-the-Middle-Angriffe ungeschützt.

Typische Meldungen, wenn etwas fehlt:

| Meldung von git/ssh | Ursache |
|---|---|
| `Host key verification failed.` | Host-Key noch nicht bestätigt (oder geändert). Siehe Punkt 2. |
| `Permission denied (publickey).` | Kein passender Schlüssel im Agent geladen oder nicht beim Anbieter hinterlegt. Siehe Punkt 1. |
| `fatal: Could not read from remote repository.` | Folge der beiden obigen Fehler oder fehlender Rechte auf das Repo. |
| `fatal: could not read Username` / `terminal prompts disabled` | Bei HTTPS fehlt der Token (Umgebungsvariable nicht gesetzt oder ohne Rechte). |

Die Fehlermeldung des Tools nennt nur das git-Unterkommando und den Exit-Code, z. B. `git fetch fehlgeschlagen (Exit-Code 128)`. Den Text von git zeigt das Tool nur auf ausdrücklichen Wunsch an (Details), weil er trotz Maskierung von URL-Zugangsdaten nicht garantiert frei von Geheimnissen ist.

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

Meldet das Tool für eine Organisation aus `orgs` „Nicht gefunden“ (HTTP 404), existiert sie nicht, oder der Token hat dort keinen Zugriff (GitHub antwortet bei fehlendem Zugriff ebenfalls mit 404). Bei „Zugriff verweigert“ (HTTP 403) fehlen Rechte oder die SSO-Autorisierung.

#### GitLab

Personal Access Token (gitlab.com und eigene Server gleichermaßen):

| Scope | Wann |
|---|---|
| `read_api` | Immer, für die Projekt- und Gruppenliste |
| `read_repository` | Nur bei `protocol: https`, zum Klonen und Aktualisieren |

Schreibrechte (`api`, `write_repository`) werden nicht benötigt.

Ohne `groups` lädt das Tool alle Projekte, bei denen du Mitglied bist (`membership=true`). Mit `groups` lädt es die Projekte der Gruppen samt Untergruppen (nicht die nur mit der Gruppe geteilten Projekte); verschachtelte Gruppen gibst du mit Pfad an, z. B. `groups: [firma/team-a]`. Meldet das Tool für eine Gruppe „Nicht gefunden“ (HTTP 404), existiert sie nicht, oder du hast keinen Zugriff. Bei „Authentifizierung fehlgeschlagen“ (HTTP 401) ist der Token ungültig oder abgelaufen, bei „Zugriff verweigert“ (HTTP 403) fehlen ihm Rechte.

## License

[PolyForm Internal Use License 1.0.0](LICENSE.md) with an additional permission for personal use. In short:

- You may use checkout-cli for free, privately and within your company.
- You may modify it for your own use.
- You may not distribute it, neither the original nor a modified version, whether paid or free of charge.

Only the text in [LICENSE.md](LICENSE.md) is binding. This is a source-available project, not open source.
