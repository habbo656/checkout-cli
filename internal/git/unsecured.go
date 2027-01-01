package git

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// UnpushedBranch ist ein lokaler Branch mit Commits, die nirgends im Remote
// liegen.
type UnpushedBranch struct {
	// Name ist der Branch-Name, z. B. "feature/x".
	Name string
	// NoUpstream ist true, wenn der Branch keinen Upstream hat (oder dieser im
	// Remote gelöscht wurde). Dann ist Ahead die Zahl der Commits, die in
	// keinem Remote-Branch enthalten sind.
	NoUpstream bool
	// Ahead ist die Zahl der Commits vor dem Upstream bzw. (bei NoUpstream)
	// vor allen Remote-Branches. Immer > 0.
	Ahead int
}

// Unsecured ist die ungesicherte Arbeit eines Repos: Sie geht verloren, wenn
// der Ordner gelöscht wird. Stashes zählen nicht dazu.
type Unsecured struct {
	// Changes ist true bei uncommitteten Änderungen, auch untracked Files.
	Changes bool
	// Branches sind die lokalen Branches mit ungepushten Commits, nach Namen
	// sortiert.
	Branches []UnpushedBranch
	// Detached ist bei detached HEAD die Zahl der Commits, die in keinem
	// lokalen Branch und in keinem Remote-Branch stehen.
	Detached int
}

// Any meldet, ob etwas Ungesichertes vorliegt.
func (u Unsecured) Any() bool { return u.Changes || len(u.Branches) > 0 || u.Detached > 0 }

var aheadRe = regexp.MustCompile(`ahead (\d+)`)

// UnsecuredWork ermittelt die ungesicherte Arbeit in dir, ohne Netzwerkzugriff
// (maßgeblich ist der lokale Stand der Remote-Branches).
//
// Ein Branch zählt als ungesichert, wenn er Commits vor seinem Upstream hat
// oder ohne Upstream (bzw. mit gelöschtem Upstream) Commits enthält, die in
// keinem Remote-Branch stehen. Ein Branch ohne Upstream, dessen Commits schon
// alle im Remote liegen, ist nicht ungesichert.
func (r *Runner) UnsecuredWork(ctx context.Context, dir string) (Unsecured, error) {
	var u Unsecured

	// Beide Optionen ausdrücklich: Die Config des Nutzers
	// (status.showUntrackedFiles, *.ignoreSubmodules) darf nichts verstecken.
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "status", Args: []string{"--porcelain", "--untracked-files=normal", "--ignore-submodules=none"}})
	if err != nil {
		return Unsecured{}, err
	}
	u.Changes = strings.TrimSpace(res.Stdout) != ""

	res, err = r.Run(ctx, Command{Dir: dir, Subcommand: "for-each-ref", Args: []string{
		"--format=%(refname:lstrip=2)%09%(upstream)%09%(upstream:track,nobracket)", "refs/heads",
	}})
	if err != nil {
		return Unsecured{}, err
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, rest, _ := strings.Cut(line, "\t")
		upstream, track, _ := strings.Cut(rest, "\t")

		b := UnpushedBranch{Name: name}
		if upstream != "" && track != "gone" {
			if m := aheadRe.FindStringSubmatch(track); m != nil {
				b.Ahead, _ = strconv.Atoi(m[1])
			}
		} else {
			b.NoUpstream = true
			b.Ahead, err = r.countCommits(ctx, dir, "refs/heads/"+name, "--not", "--remotes")
			if err != nil {
				return Unsecured{}, err
			}
		}
		if b.Ahead > 0 {
			u.Branches = append(u.Branches, b)
		}
	}

	// Auf einem Branch ist das Ergebnis immer 0. Ohne Commit (leeres Repo,
	// abgebrochener Klon) gibt es nichts zu zählen.
	head, err := r.Head(ctx, dir)
	if err != nil {
		return Unsecured{}, err
	}
	if head != "" {
		u.Detached, err = r.countCommits(ctx, dir, head, "--not", "--branches", "--remotes")
		if err != nil {
			return Unsecured{}, err
		}
	}
	return u, nil
}

// countCommits zählt die Commits, die `git rev-list revs...` auswählt.
func (r *Runner) countCommits(ctx context.Context, dir string, revs ...string) (int, error) {
	res, err := r.Run(ctx, Command{Dir: dir, Subcommand: "rev-list", Args: append([]string{"--count"}, revs...)})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(res.Stdout))
}
