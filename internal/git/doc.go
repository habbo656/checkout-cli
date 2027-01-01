// Package git kapselt Aufrufe der lokalen git-CLI.
//
// # Nicht-interaktive Ausführung
//
// Runner.Run startet git so, dass es nie nach Eingaben fragt und die Ausgabe
// stabil ist. Dafür gelten feste Regeln, die Aufrufer nicht ändern können:
//
//   - Umgebung: GIT_TERMINAL_PROMPT=0, GIT_PAGER=cat, LC_ALL=C,
//     GIT_ASKPASS= (leer, das schaltet auch core.askPass und den Rückfall auf
//     SSH_ASKPASS ab) und SSH_ASKPASS_REQUIRE=never. SSH_ASKPASS, DISPLAY und
//     WAYLAND_DISPLAY werden aus der Umgebung des Kindprozesses entfernt.
//     Diese Namen sind "geschützte Variablen". Geerbte Werte aus der
//     Programmumgebung werden still entfernt bzw. überschrieben. Setzt
//     Runner.Env oder Command.Env eine geschützte Variable ausdrücklich, ist
//     das ein Fehler (ErrProtectedEnv, nennt nur den Namen); alle anderen
//     Namen werden übernommen.
//   - Repo: Geerbte Variablen, die git auf ein anderes Repo lenken (GIT_DIR,
//     GIT_WORK_TREE, GIT_INDEX_FILE usw.), werden entfernt. Maßgeblich ist
//     Command.Dir.
//   - Credential-Helper: Jedem Aufruf wird `-c credential.helper=` vorangestellt.
//     Das leert die Liste der Helper aus System-, Nutzer- und Repo-Config
//     (z. B. osxkeychain, Git Credential Manager). Es werden also keine
//     gespeicherten Zugangsdaten des Systems benutzt.
//   - SSH: Bei Command.Subcommand clone, fetch, pull, push, ls-remote, remote
//     und submodule wird GIT_SSH_COMMAND gesetzt, sodass `-o BatchMode=yes`
//     direkt hinter dem ssh-Programm und vor allen Nutzeroptionen steht. Bei
//     OpenSSH gewinnt der erste Wert einer Option, ein `-o BatchMode=no` des
//     Nutzers bleibt damit wirkungslos. Die Basis ist, in dieser Reihenfolge,
//     GIT_SSH_COMMAND aus der Umgebung (Runner.Env/Command.Env oder
//     Programmumgebung), `core.sshCommand` aus der git-Config, sonst `ssh`;
//     ~/.ssh/config bleibt wirksam. Wer einen eigenen ssh-Aufruf braucht,
//     setzt ihn über GIT_SSH_COMMAND in Command.Env bzw. Runner.Env (nicht
//     über `-c core.sshCommand=`, das GIT_SSH_COMMAND nicht überstimmen
//     könnte). Fehlerfälle siehe "SSH: fail-closed".
//   - Transport: Command.Transport kann TransportHTTPS sein. Dann entfällt die
//     SSH-Absicherung (auch ein gesetztes GIT_SSH stört nicht), und für den
//     Aufruf sind alle Protokolle außer https verboten. Verbindlich ist
//     GIT_ALLOW_PROTOCOL=https: Laut git-Doku hat die Variable Vorrang vor
//     allen protocol.*.allow-Einstellungen (auch `protocol.ssh.allow=always`
//     in der Nutzer-Config oder in GlobalArgs) und überschreibt einen
//     geerbten Wert. Zusätzlich stehen `-c protocol.allow=never -c
//     protocol.https.allow=always` nach GlobalArgs. So kann z. B.
//     `url.<neu>.insteadOf` kein ssh starten, auch Klartext-http ist
//     ausgeschlossen. GIT_ALLOW_PROTOCOL ist eine geschützte Variable:
//     ausdrücklich in Runner.Env/Command.Env gesetzt ist sie immer ein Fehler
//     (ErrProtectedEnv). Ein geerbter Wert bleibt bei TransportUnknown,
//     TransportSSH und Unterkommandos ohne Remote unverändert. Bei TransportUnknown (Standard) und
//     TransportSSH gilt die SSH-Absicherung samt "SSH: fail-closed". Beim
//     Klonen (provider.CloneRepo) kommt der Transport aus dem konfigurierten
//     `protocol` des Providers (`https` oder `ssh`), beim Aktualisieren
//     (FetchRepo, PullRepo) aus der URL, die git für das Remote benutzt:
//     `origin` beim Fetch, das Remote des aktuellen Branches beim Pull.
//   - Prozess: git läuft in einer eigenen Sitzung ohne Kontrollterminal. Beim
//     Abbruch bekommt die Prozessgruppe SIGTERM und nach einer kurzen Frist
//     SIGKILL; nach dem Ende von git werden übrige Hilfsprozesse beendet. Die
//     Gruppe wird nur signalisiert, solange git noch nicht eingesammelt ist
//     (siehe runProcess), damit nie eine wiederverwendete Gruppen-ID eines
//     fremden Prozesses getroffen wird.
//
// # SSH: fail-closed
//
// Lässt sich BatchMode nicht sicher setzen, wird der Befehl nicht gestartet
// und Run liefert ErrSSHSetup (nur bei Unterkommandos mit Remote und nicht bei
// TransportHTTPS). Ein Abbruch des Kontexts währenddessen bleibt ein
// Kontextfehler (errors.Is(err, context.Canceled) bzw. DeadlineExceeded):
//
//   - Nur GIT_SSH ist gesetzt (weder GIT_SSH_COMMAND noch core.sshCommand).
//     GIT_SSH wird nicht unterstützt, stattdessen GIT_SSH_COMMAND verwenden.
//   - core.sshCommand lässt sich nicht lesen (anderer Fehler als "nicht
//     gesetzt").
//   - Das erste Shell-Wort der Basis ist nicht eindeutig bestimmbar:
//     Anführungszeichen ohne Ende, Expansionen wie `$VAR` oder Backticks,
//     Variablenzuweisung wie `FOO=bar ssh`, Wrapper wie `env`, `exec`, `sudo`
//     oder Shell-Operatoren wie `;`, `|`, `&&`, `>`. Gültig ist ein Programm
//     (ggf. in Anführungszeichen oder mit `~/`) gefolgt von Optionen. Es muss
//     `-o`-Optionen wie OpenSSH verstehen.
//
// # Befehle
//
// Ein Aufruf besteht aus `git [GlobalArgs] Subcommand Args` (Command). Das
// Unterkommando steht ausdrücklich in Command.Subcommand und muss dem Muster
// `^[a-z][a-z-]*$` entsprechen. Es wird nicht aus den Argumenten erraten.
// Nur dieses Feld erscheint in Fehlermeldungen und entscheidet über die
// SSH-Absicherung. Globale Optionen mit Wert (`--git-dir <wert>`, `-C <pfad>`,
// `-c k=v`) gehören in GlobalArgs und tauchen nie in Meldungen auf.
//
// # Token für HTTPS
//
// Runner.Clone, Runner.Fetch und Runner.Pull übergeben den Token bei HTTPS,
// ohne ihn zu speichern und ohne ihn in Argumente zu schreiben (Credential).
// Dafür hängen sie nach dem geleerten
// Helper-Eintrag einen eigenen Helper an und liefern den Token über eine frei
// benannte Variable in Command.Env. Der Helper gilt nur für Schema und Host
// der `base_url` des Providers (`credential.<schema>://<host>.helper`). Das
// Prinzip:
//
//	Command{
//		GlobalArgs: []string{
//			"-c", `credential.helper=!f() { echo username=x-access-token; echo "password=$CHECKOUT_CLI_TOKEN"; }; f`,
//		},
//		Subcommand: "fetch",
//		Env:        []string{"CHECKOUT_CLI_TOKEN=" + token},
//	}
//
// Git wertet `-c`-Einträge in der Reihenfolge der Argumente aus. Der
// vorangestellte leere Eintrag gilt daher zuerst und der eigene Helper danach.
// GIT_ASKPASS ist dafür nicht verfügbar: Es ist geschützt und bleibt leer.
//
// # Fehlermeldungen
//
// Fehler nennen höchstens das Unterkommando und den Exit-Code, nie Argumente,
// Umgebung oder die Ausgabe von git (siehe ExitError.Details).
package git
