package provider

import (
	"context"
	"fmt"
)

// Result is the result of loading one provider: either repos or an error.
type Result struct {
	Info  Info
	Repos []Repo
	// Err is the loading error; Repos is nil then.
	Err error
}

// LoadAll loads all providers in parallel. An error in one provider does not
// block the others. The result has the order of providers; Repo.Provider is set
// to Info.Name. On an error, Result contains no partial results.
//
// If ctx is cancelled, LoadAll returns immediately: providers that have
// finished keep their result, all others get an error that wraps ctx.Err()
// (errors.Is(err, context.Canceled)). Providers should respect ctx; one that
// ignores it runs to its end in the background, and its result is dropped. A
// panic in a provider is reported as an error (without the panic value, which
// could contain secrets).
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
		// Get Info() once up front (protected against panics); the abort path
		// does not call it again.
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
			// Keep results that are already there.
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

// safeInfo calls p.Info(); on a panic, ok is false and Info has only the
// position as its label.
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
