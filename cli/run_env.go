package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/runenv"
	"github.com/spf13/cobra"
)

// passed are the variables run gives the command: the names this device let
// pass for the environment (app.RunNames), and the ones --allow names. At a
// terminal it asks about names it has not let pass yet; elsewhere it leaves
// them out. A loader variable passes only when --allow names it, and is
// never remembered.
func (f *runFlags) passed(cmd *cobra.Command, a *app.App, pulled *app.PulledEnvironment) (map[string]string, error) {
	allowed := map[string]bool{}
	for _, name := range f.allow {
		allowed[strings.ToUpper(name)] = true
	}
	known, err := a.RunNames(cmd.Context(), pulled, nil)
	if err != nil {
		return nil, err
	}
	var add, fresh, loaders []string
	for _, name := range slices.Sorted(maps.Keys(pulled.Variables)) {
		upper := strings.ToUpper(name)
		switch {
		case runenv.IsLoaderVariable(name):
			if !allowed[upper] {
				loaders = append(loaders, name)
			}
		case known[upper]:
		case allowed[upper]:
			add = append(add, name)
		default:
			fresh = append(fresh, name)
		}
	}
	ok, err := askToPass(cmd, fresh)
	if err != nil {
		return nil, err
	}
	if ok {
		add, fresh = append(add, fresh...), nil
	}
	if len(add) > 0 {
		if known, err = a.RunNames(cmd.Context(), pulled, add); err != nil {
			return nil, err
		}
	}
	if len(fresh) > 0 {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: not passed to the command, since you have not let them pass on this computer: %s (run enbu run at a terminal, or pass --allow NAME)\n", strings.Join(fresh, ", "))
	}
	if len(loaders) > 0 {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: not passed to the command, since they can change what programs load or which settings or account they use: %s (pass --allow NAME for each one you expect)\n", strings.Join(loaders, ", "))
	}
	return runenv.Passed(pulled.Variables, allowed, known), nil
}

// askToPass asks at a terminal whether run may pass the names fresh, now and
// from now on.
func askToPass(cmd *cobra.Command, fresh []string) (bool, error) {
	if len(fresh) == 0 || !interactive(cmd) {
		return false, nil
	}
	cmd.PrintErrln("The environment has variables you have not passed to commands on this computer:")
	for _, name := range fresh {
		cmd.PrintErrf("  %s\n", name)
	}
	return confirmCancellable(cmd, "Pass them, now and from now on?")
}

// confirmCancellable is confirm that gives up when the command's context
// ends, as Ctrl-C ends it, so the command it asked about never starts.
func confirmCancellable(cmd *cobra.Command, question string) (bool, error) {
	type answer struct {
		ok  bool
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		ok, err := confirm(cmd, question)
		answered <- answer{ok, err}
	}()
	select {
	case a := <-answered:
		return a.ok, a.err
	case <-cmd.Context().Done():
		cmd.PrintErrln()
		return false, cancelled(cmd)
	}
}
