//go:build linux || darwin

package git

import (
	"context"
	"os/exec"
	"syscall"
)

// beforeGroupKill wird unmittelbar vor jedem Signal an die Prozessgruppe
// aufgerufen. Tests prüfen damit, dass git zu diesem Zeitpunkt noch nicht
// eingesammelt ist.
var beforeGroupKill = func(pid int) {}

// killProcessGroup beendet alle Prozesse der Gruppe, deren Leiter git mit der
// Prozess-ID pid ist. Aufrufer müssen sicherstellen, dass git noch nicht
// eingesammelt (gereapt) wurde: Solange der Leiter als Zombie existiert,
// bleibt die Gruppen-ID reserviert und kann nicht von einem fremden Prozess
// wiederverwendet werden. Fehler (z. B. leere Gruppe) sind unerheblich.
func killProcessGroup(pid int) {
	beforeGroupKill(pid)
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

// runProcess startet cmd und wartet auf das Ende. git läuft in einer eigenen
// Sitzung (Setsid): Beim Abbruch wird die ganze Prozessgruppe beendet (git
// startet Hilfsprozesse wie ssh oder git-remote-https), und ohne
// Kontrollterminal können diese die TUI nicht mit Passwort- oder
// Host-Key-Abfragen stören.
//
// Die Prozessgruppe wird nur signalisiert, solange git nicht gereapt ist:
//
//  1. Ende von git abwarten, ohne es einzusammeln (waitid mit WNOWAIT).
//     Wird ctx vorher abgebrochen, geht das Signal an die Gruppe, git ist
//     dann ebenfalls noch nicht eingesammelt.
//  2. Danach (git ist ein Zombie, die Gruppen-ID gehört uns) die Gruppe
//     beenden, damit auch Helfer enden, die eine Pipe offen halten.
//  3. Erst dann cmd.Wait aufrufen, das git einsammelt.
//
// cmd darf nicht mit exec.CommandContext erzeugt sein, weil dessen Abbruch
// unabhängig davon signalisieren würde.
func runProcess(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := cmd.Process.Pid

	var waitErr error
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		waitErr = waitExit(pid)
	}()

	select {
	case <-exited:
	case <-ctx.Done():
		// git ist hier garantiert noch nicht eingesammelt (das passiert erst
		// in cmd.Wait unten).
		killProcessGroup(pid)
		<-exited
	}

	if waitErr != nil {
		// Das Ende von git ließ sich nicht sicher beobachten. Dann keine
		// Gruppen-Signale mehr, sondern nur über os/exec (das nur git selbst
		// und nur vor dem Einsammeln signalisiert).
		return waitOrKill(ctx, cmd)
	}
	killProcessGroup(pid)
	return cmd.Wait()
}

// waitExit wartet, bis der Kindprozess pid beendet ist, ohne ihn einzusammeln.
func waitExit(pid int) error {
	for {
		err := waitid(pid, optExited|optNoWait)
		if err != syscall.EINTR {
			return err
		}
	}
}

func waitOrKill(ctx context.Context, cmd *exec.Cmd) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return <-done
	}
}
