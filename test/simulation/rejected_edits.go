package simulation

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func (w *World) RejectedEdits(ctx context.Context) error {
	for _, d := range w.Devices {
		// The retained history has exactly one version. Bad indexes must not
		// publish anything, alter a checkpoint, or clear the existing secret map.
		for _, index := range []int{-1, 0, 2, 1 << 30} {
			_, err := d.App.DiffHistory(ctx, "default", index, 1)
			if check := requireCode(err, apperr.CodeInvalidArgument); check != nil {
				return check
			}
			if err := w.Tape.Observe("invalid-diff", index, ErrorCode(err)); err != nil {
				return err
			}
			err = d.App.RestoreHistory(ctx, "default", index)
			if check := requireCode(err, apperr.CodeInvalidArgument); check != nil {
				return check
			}
			if err := w.Tape.Observe("invalid-restore", index, ErrorCode(err)); err != nil {
				return err
			}
		}
	}
	return w.Check(ctx, "default")
}
