//go:build enbu_next_candidate

package cli

import (
	"context"
	"io"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
)

// Explicit experimental CLI root, never added to subcommands/main.
// Begin or resume consumes one bounded JSON tuple from stdin (file
// redirection supported). No plaintext/value flags, locators or keys.
// Use no Cobra flag parsing or subcommand lookup: even mistakenly
// supplied secret argv must not appear in a parser/error message.
func NewNextCandidateMemberCommand(w *app.NextCandidateMember) *cobra.Command {
	port := &desktop.NextCandidateMemberWorkspace{Workspace: w}
	c := &cobra.Command{Use: "enbu-next-candidate-member <begin|resume>", SilenceErrors: true, SilenceUsage: true, DisableFlagParsing: true, Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 1 || (args[0] != "begin" && args[0] != "resume") {
			return memberCLIInvalid()
		}
		return nil
	}, RunE: func(cmd *cobra.Command, args []string) error {
		if w == nil {
			return memberCLIInvalid()
		}
		raw, err := readCandidateMemberInput(cmd.Context(), cmd.InOrStdin())
		if err != nil {
			return err
		}
		defer clear(raw)
		var status desktop.NextCandidateMemberResult
		switch args[0] {
		case "begin":
			v, e := desktop.DecodeNextCandidateMemberBegin(raw)
			if e != nil {
				return memberCLIInvalid()
			}
			status, err = port.Begin(cmd.Context(), v)
		case "resume":
			pos, e := desktop.DecodeNextCandidateMemberResume(raw)
			if e != nil {
				return memberCLIInvalid()
			}
			status, err = port.Resume(cmd.Context(), pos)
		default:
			return memberCLIInvalid()
		}
		if err != nil {
			return err
		}
		return candidateMemberCLIOutcome(cmd, status)
	}}
	c.CompletionOptions.DisableDefaultCmd = true
	return c
}
func memberCLIInvalid() error {
	return apperr.New(apperr.CodeInvalidArgument, "candidate member stdin/argument invalid", nil)
}
func memberCLICancelled() error {
	return apperr.New(apperr.CodeUnavailable, "candidate member input interrupted", nil)
}
func readCandidateMemberInput(ctx context.Context, r io.Reader) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, memberCLICancelled()
	}
	type readResult struct {
		raw []byte
		err error
	}
	done := make(chan readResult)
	// Like readLine, generic blocking stdin cannot be interrupted
	// itself. Context cancellation returns immediately; process
	// lifetime owns the remaining read, never an operation callback.
	go func() {
		raw, e := io.ReadAll(io.LimitReader(r, desktop.NextCandidateMemberJSONMaxBytes+1))
		select {
		case done <- readResult{raw: raw, err: e}:
		case <-ctx.Done():
			clear(raw)
		}
	}()
	select {
	case v := <-done:
		if v.err != nil || len(v.raw) == 0 || len(v.raw) > desktop.NextCandidateMemberJSONMaxBytes {
			clear(v.raw)
			return nil, memberCLIInvalid()
		}
		if ctx.Err() != nil {
			clear(v.raw)
			return nil, memberCLICancelled()
		}
		return v.raw, nil
	case <-ctx.Done():
		return nil, memberCLICancelled()
	}
}
func candidateMemberCLIOutcome(cmd *cobra.Command, v desktop.NextCandidateMemberResult) error {
	if v.State == app.NextCandidateMemberCompleted || v.State == app.NextCandidateMemberNoPending {
		if v.Failure != "" {
			return memberCLIInvalid()
		}
		if err := writeJSON(cmd, v); err != nil {
			return apperr.New(apperr.CodeUnavailable, "candidate member result unavailable", nil)
		}
		return nil
	}
	switch v.State {
	case app.NextCandidateMemberPendingUnknown, app.NextCandidateMemberReviewRequired, app.NextCandidateMemberConflict, app.NextCandidateMemberStageUncertain:
		if !apperr.IsKnownCode(v.Failure) || len(v.Versions) != 0 {
			return memberCLIInvalid()
		}
		err := apperr.New(v.Failure, "candidate member operation not completed", nil)
		// One JSON failure envelope with typed non-success outcome and
		// nonzero error return, not OK:true. SilenceErrors/Usage prevent
		// Cobra echoing the input or printing a second message.
		if e := writeErrorJSON(cmd.OutOrStdout(), err, v); e != nil {
			return apperr.New(apperr.CodeUnavailable, "candidate member result unavailable", nil)
		}
		return err
	default:
		return memberCLIInvalid()
	}
}
