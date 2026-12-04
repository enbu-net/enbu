package app

import (
	"context"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

// RunNames adds names to the variables this device lets `enbu run` pass from
// p's environment, and returns every name it lets pass, upper-cased: names
// compare case-insensitively, as Windows does. A name a teammate adds later
// passes only once the person here lets it. The names belong to the trust
// root too: a workspace founded again under the same ID starts with none.
func (a *App) RunNames(ctx context.Context, p *PulledEnvironment, add []string) (names map[string]bool, err error) {
	defer apperr.NormalizeInto(&err)
	key := p.genesis + " " + p.resource
	err = a.updateLocalState(ctx, p.workspace, func(local *config.LocalConfig) error {
		known := local.RunNames[key]
		grown := slices.Clone(known)
		for _, name := range add {
			if upper := strings.ToUpper(name); !slices.Contains(grown, upper) {
				grown = append(grown, upper)
			}
		}
		names = make(map[string]bool, len(grown))
		for _, name := range grown {
			names[name] = true
		}
		if len(grown) == len(known) {
			return errNoChange
		}
		slices.Sort(grown)
		if local.RunNames == nil {
			local.RunNames = map[string][]string{}
		}
		local.RunNames[key] = grown
		return nil
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}
