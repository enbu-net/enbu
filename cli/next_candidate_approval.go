//go:build enbu_next_candidate

package cli

import (
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
)

// Explicit experimental CLI root. Never added to subcommands or main.
// The entire human review/number selection/comparison happens in one
// invocation; no token, locator or key is accepted through argv or saved.
func NewNextCandidateApprovalCommand(w *app.NextCandidateApprovalWorkspace) *cobra.Command {
	root := &cobra.Command{Use: "enbu-next-candidate-approval", SilenceErrors: true, SilenceUsage: true}
	root.AddCommand(&cobra.Command{Use: artifactStatusCommand, Args: appArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		if w == nil {
			return candidateApprovalCLIInvalid()
		}
		state, err := w.Status(cmd.Context())
		if err != nil {
			return err
		}
		return writeJSON(cmd, state)
	}})
	root.AddCommand(&cobra.Command{Use: "recovery", Args: appArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		if w == nil {
			return candidateApprovalCLIInvalid()
		}
		state, err := w.RecoveryStatus(cmd.Context())
		if err != nil {
			return err
		}
		return writeJSON(cmd, state)
	}})
	for _, pending := range []bool{false, true} {
		name := "approve"
		if pending {
			name = "retry"
		}
		root.AddCommand(&cobra.Command{Use: name + " <join-id>", Args: appArgs(cobra.ExactArgs(1)), RunE: func(cmd *cobra.Command, args []string) error {
			return candidateApprovalInteractive(cmd, w, args[0], pending)
		}})
	}
	return root
}

func candidateApprovalCLIInvalid() error {
	return apperr.New(apperr.CodeInvalidArgument, "interactive candidate approval input invalid", nil)
}
func candidateApprovalCLIConflict() error {
	return apperr.New(apperr.CodeConflict, "candidate approval state changed", nil)
}

func candidateApprovalCLIRead(cmd *cobra.Command, limit int64) (string, error) {
	// Never accept EOF as confirmation, even if some text preceded it.
	// Limiting the read also bounds pasted input at each interactive prompt.
	line, err := readLine(cmd.Context(), io.LimitReader(cmd.InOrStdin(), limit))
	if err != nil {
		return "", candidateApprovalCLIInvalid()
	}
	if err = cmd.Context().Err(); err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func candidateApprovalInteractive(cmd *cobra.Command, w *app.NextCandidateApprovalWorkspace, join string, pending bool) error {
	if w == nil || !interactive(cmd) {
		return candidateApprovalCLIInvalid()
	}
	var id [32]byte
	if len(join) != hex.EncodedLen(len(id)) {
		return candidateApprovalCLIInvalid()
	}
	if n, err := hex.Decode(id[:], []byte(join)); err != nil || n != len(id) {
		return candidateApprovalCLIInvalid()
	}
	recovery, err := w.RecoveryStatus(cmd.Context())
	if err != nil {
		return err
	}
	if recovery.Pending != pending {
		if recovery.Pending {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "A checked approval is pending. Use retry and re-review the original Join.")
		}
		return candidateApprovalCLIConflict()
	}
	review, err := w.Review(cmd.Context(), id, pending)
	if err != nil {
		return err
	}
	if review.LocalGeneration != recovery.LocalGeneration {
		return candidateApprovalCLIConflict()
	}
	if _, err = fmt.Fprintf(cmd.ErrOrStderr(), "Join request: %s\nNew device: %s\nObserved comparison code: %s\n", strconv.Quote(review.DisplayName), hex.EncodeToString(review.Device[:]), review.ComparisonCode); err != nil {
		return err
	}
	request, err := candidateApprovalCLIRequest(cmd, w, &review, pending)
	if err != nil {
		return err
	}

	issue := w.Approve
	if pending {
		issue = w.Retry
	}
	status, err := issue(cmd.Context(), request)
	if err != nil {
		return candidateApprovalCLIInterrupted(cmd, w, err)
	}
	return writeJSON(cmd, status)
}

func candidateApprovalCLIRequest(cmd *cobra.Command, w *app.NextCandidateApprovalWorkspace, review *app.NextCandidateJoinReview, pending bool) (app.NextCandidateApprovalRequest, error) {
	selected, err := candidateApprovalCLIChoose(cmd, w, pending, review.LocalGeneration)
	if err != nil {
		return app.NextCandidateApprovalRequest{}, err
	}
	selection, err := w.Select(cmd.Context(), selected, pending)
	if err != nil {
		return app.NextCandidateApprovalRequest{}, err
	}
	if selection.Device != selected || selection.LocalGeneration != review.LocalGeneration {
		return app.NextCandidateApprovalRequest{}, candidateApprovalCLIConflict()
	}
	if _, err = fmt.Fprint(cmd.ErrOrStderr(), "Enter the code shown independently on the new device to approve (empty cancels): "); err != nil {
		return app.NextCandidateApprovalRequest{}, err
	}
	comparison, err := candidateApprovalCLIRead(cmd, 128)
	if err != nil {
		return app.NextCandidateApprovalRequest{}, err
	}
	if comparison == "" || !strings.EqualFold(comparison, review.ComparisonCode) {
		return app.NextCandidateApprovalRequest{}, candidateApprovalCLIInvalid()
	}
	if err = cmd.Context().Err(); err != nil {
		return app.NextCandidateApprovalRequest{}, err
	}
	return app.NextCandidateApprovalRequest{ReviewToken: review.Token, SelectionToken: selection.Token, ComparedCode: comparison, DisplayName: review.DisplayName, LocalGeneration: review.LocalGeneration}, nil
}

func candidateApprovalCLIChoose(cmd *cobra.Command, w *app.NextCandidateApprovalWorkspace, pending bool, generation uint64) ([32]byte, error) {
	page := 0
	for {
		view, err := w.RosterPage(cmd.Context(), page, pending)
		if err != nil {
			return [32]byte{}, err
		}
		if view.LocalGeneration != generation || view.Page != page || view.TotalPages <= page {
			return [32]byte{}, candidateApprovalCLIConflict()
		}
		devices, err := candidateApprovalCLIPrintPage(cmd.ErrOrStderr(), &view)
		if err != nil {
			return [32]byte{}, err
		}

		line, err := candidateApprovalCLIRead(cmd, 64)
		if err != nil {
			return [32]byte{}, err
		}
		switch strings.ToLower(line) {
		case "n":
			if page+1 >= view.TotalPages {
				return [32]byte{}, candidateApprovalCLIInvalid()
			}
			page++
			continue
		case "p":
			if page == 0 {
				return [32]byte{}, candidateApprovalCLIInvalid()
			}
			page--
			continue
		case "q", "":
			return [32]byte{}, candidateApprovalCLIInvalid()
		}
		i, err := strconv.Atoi(line)
		if err != nil || i < 1 || i > len(devices) {
			return [32]byte{}, candidateApprovalCLIInvalid()
		}
		return devices[i-1], nil
	}
}

func candidateApprovalCLIPrintPage(out io.Writer, view *app.NextCandidateRosterPage) ([][32]byte, error) {
	if _, err := fmt.Fprintf(out, "Existing devices (page %d/%d):\n", view.Page+1, view.TotalPages); err != nil {
		return nil, err
	}
	devices := make([][32]byte, 0)
	for _, row := range view.Choices {
		right := "read"
		if row.Writer {
			right = "write"
		}
		for _, device := range row.Devices {
			devices = append(devices, device)
			if _, err := fmt.Fprintf(out, "  %d. %s [%s] %s\n", len(devices), strconv.Quote(row.Name), right, hex.EncodeToString(device[:])); err != nil {
				return nil, err
			}
		}
	}
	if _, err := fmt.Fprint(out, "Device number, n/p next/previous page, q cancel: "); err != nil {
		return nil, err
	}
	return devices, nil
}

func candidateApprovalCLIInterrupted(cmd *cobra.Command, w *app.NextCandidateApprovalWorkspace, err error) error {
	state, check := w.RecoveryStatus(cmd.Context())
	if check == nil && state.Pending {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Approval is pending. Re-run retry with the original Join and compare again; no completion is claimed.")
	} else if check != nil {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Approval outcome is not verified. Inspect recovery before attempting another operation.")
	} else {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "No pending approval was observed. Re-open the current state before a new approval.")
	}
	return err
}
