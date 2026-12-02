package cli

import (
	"io"
	"os"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newPolicyCommand(a *app.App) *cobra.Command {
	cmd := &cobra.Command{Use: "policy", Short: "Show or replace the policy that decides who may do what", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error { return renderHelp(cmd) }}
	cmd.AddCommand(newPolicyShowCommand(a), newPolicyCheckCommand(a), newPolicySetCommand(a))
	return cmd
}

func newPolicyShowCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "show", Short: "Print the workspace policy (Rego)", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			source, err := a.Policy(cmd.Context())
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"policy": string(source)})
			}
			_, err = cmd.OutOrStdout().Write(source)
			return err
		}}
}

func newPolicyCheckCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "check FILE", Short: "Show who would gain or lose what under a policy, changing nothing", Args: appArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			source, err := readPolicyFile(cmd, args[0])
			if err != nil {
				return err
			}
			change, err := a.CheckPolicy(cmd.Context(), source)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"change": change})
			}
			printPolicyChange(cmd, change)
			return nil
		}}
}

func newPolicySetCommand(a *app.App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{Use: "set FILE", Short: "Replace the workspace policy", Args: appArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes && jsonEnabled(cmd) {
				return invalidArgument("--yes is required with --json", nil)
			}
			// The confirmation reads stdin too, so a policy from stdin
			// leaves nothing to answer it with.
			if !yes && args[0] == "-" {
				return invalidArgument("--yes is required when the policy comes from stdin", nil)
			}
			source, err := readPolicyFile(cmd, args[0])
			if err != nil {
				return err
			}
			if !yes {
				change, err := a.CheckPolicy(cmd.Context(), source)
				if err != nil {
					return err
				}
				printPolicyChange(cmd, change)
				ok, err := confirm(cmd, "Replace the workspace policy?")
				if err != nil {
					return err
				}
				if !ok {
					return cancelled(cmd)
				}
			}
			change, err := a.SetPolicy(cmd.Context(), source)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{keyAction: "policy_set", "change": change})
			}
			cmd.Println("Replaced the workspace policy")
			if len(change.Lost) != 0 {
				cmd.Println("Whoever lost access keeps what it already read: `enbu history exposed --env <environment>` lists the values to change.")
			}
			return nil
		}}
	cmd.Flags().BoolVarP(&yes, flagYes, "y", false, "Skip showing the changes and the confirmation")
	return cmd
}

// readPolicyFile reads a policy module from path, or stdin for "-".
func readPolicyFile(cmd *cobra.Command, path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(cmd.InOrStdin())
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return nil, invalidArgument("cannot read the policy file", err)
	}
	return source, nil
}

func printPolicyChange(cmd *cobra.Command, change *app.PolicyChange) {
	if len(change.Gained) == 0 && len(change.Lost) == 0 {
		cmd.Println("Nobody gains or loses anything")
		return
	}
	for _, list := range []struct {
		title  string
		access []app.Access
	}{{"Gains:", change.Gained}, {"Loses:", change.Lost}} {
		if len(list.access) == 0 {
			continue
		}
		cmd.Println(list.title)
		for _, x := range list.access {
			cmd.Printf("  %s  %s  %s\n", x.Fingerprint, x.Action, accessTarget(x))
		}
	}
}

func accessTarget(x app.Access) string {
	return joinDetail(x.Env, x.Device, x.Role)
}
