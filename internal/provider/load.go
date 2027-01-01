package provider

import (
	"context"
	"fmt"
)

// Result ist das Ladeergebnis eines Providers: entweder Repos oder ein Fehler.
type Result struct {
	Info  Info
	Repos []Repo
	// Err ist der Ladefehler; dann ist Repos nil.
	Err error
}

// LoadAll lädt alle Provider parallel. Ein Fehler eines Providers blockiert
// die anderen nicht. Das Ergebnis hat die Reihenfolge von providers; Repo.Provider
// ist auf Info.Name gesetzt. Bei einem Fehler enthält Result keine
// Teilergebnisse.
//
// Wird ctx abgebrochen, kehrt LoadAll sofort zurück: Bereits fertige Provider
// behalten ihr Ergebnis, alle übrigen erhalten einen Fehler, der ctx.Err()
// umhüllt (errors.Is(err, context.Canceled)). Provider sollen ctx beachten;
// einer, der es ignoriert, läuft im Hintergrund zu Ende, sein Ergebnis wird
// verworfen. Ein Panic in einem Provider wird als Fehler gemeldet (ohne den
// Panic-Wert, der Geheimnisse enthalten könnte).
func LoadAll(ctx context.Context, providers []Provider) []Result {
	results := make([]Result, len(providers))
	infos := make([]Info, len(providers))
	got := make([]bool, len(providers))
	type indexed struct {
		i int
		r Result
	}
	ch := make(chan indexed, len(providers))
	remaining := 0
	for i, p := range providers {
		// Info() einmal vorab erfassen (mit Panic-Schutz); der Abbruchpfad
		// ruft es nicht erneut auf.
		info, ok := safeInfo(p, i+1)
		infos[i] = info
		if !ok {
			results[i] = Result{Info: info, Err: fmt.Errorf("%s: internal error while loading", info.Label)}
			got[i] = true
			continue
		}
		remaining++
		go func() { ch <- indexed{i, load(ctx, p, info)} }()
	}

	take := func(d indexed) { results[d.i], got[d.i] = d.r, true }
	for ; remaining > 0; remaining-- {
		select {
		case d := <-ch:
			take(d)
		case <-ctx.Done():
			// Schon fertige Ergebnisse behalten.
			for drained := false; !drained; {
				select {
				case d := <-ch:
					take(d)
				default:
					drained = true
				}
			}
			for i := range providers {
				if !got[i] {
					results[i] = Result{Info: infos[i], Err: fmt.Errorf("%s: aborted: %w", infos[i].Label, ctx.Err())}
				}
			}
			return results
		}
	}
	return results
}

// safeInfo ruft p.Info() auf; bei einem Panic ist ok false und Info nur die
// Position als Bezeichnung.
func safeInfo(p Provider, pos int) (info Info, ok bool) {
	defer func() {
		if recover() != nil {
			info, ok = Info{Label: fmt.Sprintf("#%d", pos)}, false
		}
	}()
	return p.Info(), true
}

func load(ctx context.Context, p Provider, info Info) (res Result) {
	res.Info = info
	defer func() {
		if recover() != nil {
			res = Result{Info: res.Info, Err: fmt.Errorf("%s: internal error while loading", res.Info.Label)}
		}
	}()
	repos, err := p.ListRepos(ctx)
	if err != nil {
		res.Err = err
		return res
	}
	for i := range repos {
		repos[i].Provider = res.Info.Name
	}
	res.Repos = repos
	return res
}
