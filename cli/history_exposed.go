package cli

import (
	"strings"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newHistoryExposedCommand(a *app.App, env *string) *cobra.Command {
	exposedCmd := &cobra.Command{
		Use:   "exposed",
		Short: "List values a device that lost access could read",
		Long: "List the values of an environment, as they are now, that a removed device or a\n" +
			"member who may no longer read the environment could read before. Taking access\n" +
			"away does not make anyone forget: change these values where they come from (a\n" +
			"new API key, a new password), then push. A value leaves the list once it changes.\n" +
			"Only the retained history is checked: values that appeared only in revisions\n" +
			"removed by 'enbu history compact' are not listed.",
		Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			values, err := a.ExposedValues(cmd.Context(), *env)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				if values == nil {
					values = []app.ExposedValue{}
				}
				return writeJSON(cmd, map[string]any{
					keyEnvironment: resolvedEnvironmentName(cmd, a, *env),
					"exposed":      values,
				})
			}
			if len(values) == 0 {
				cmd.Println("No value here was readable by a device that lost access, as far as the retained history shows (revisions removed by compaction are not checked).")
				return nil
			}
			cmd.Println("A device that lost access could read these values. Change them where they come from, then push:")
			for _, v := range values {
				what := v.File
				if v.Variable != "" {
					what += "  " + v.Variable
				}
				devices := make([]string, len(v.Devices))
				for i, d := range v.Devices {
					devices[i] = exposedDeviceText(d)
				}
				cmd.Printf("  %s  (%s)\n", what, strings.Join(devices, ", "))
			}
			cmd.Println("Only the retained history was checked: a value seen only in revisions removed by compaction is not listed.")
			return nil
		},
	}
	return exposedCmd
}

// exposedDeviceText names a device the way the member list does, and says
// why it may no longer read.
func exposedDeviceText(d app.ExposedDevice) string {
	name := d.Fingerprint
	if d.Name != "" {
		name = d.Name + " " + d.Fingerprint
	}
	if d.Member {
		return name + ", may no longer read"
	}
	return name + ", removed"
}

type historyEntryResponse struct {
	Index     int       `json:"index"`
	Timestamp time.Time `json:"timestamp"`
	Tag       string    `json:"tag"`
	Author    string    `json:"author"`
	Latest    bool      `json:"latest"`
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
