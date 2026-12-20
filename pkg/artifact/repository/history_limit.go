package repository

import "errors"

// MaxReceipts is how many accepted Artifact updates one cut can carry. Every
// cut copies the causal receipt of each update ever accepted in the scope,
// including superseded ones, into one page tree of at most pageLimit entries.
// The count only grows. Intake never accepts past it (see Register.ReplayWithin),
// even from a writer that skips the check before publishing, so a cut always
// fits and an administrator can still admit or remove a device, rotate keys
// or prune.
const MaxReceipts = pageLimit

// receiptReserve keeps room under MaxReceipts for writes accepted
// concurrently on other devices, so that honest writes from several devices
// are not dropped at intake after local writes stop.
const receiptReserve = 1 << 12

// ReceiptWarning is the share of MaxReceipts, in percent, from which callers
// should warn that the scope is filling up.
const ReceiptWarning = 80

// ErrHistoryFull reports that the accepted history no longer fits a cut, or
// that a new write would leave too little room for one.
var ErrHistoryFull = errors.New("accepted history is too long for a key rotation")

// Receipts is how many accepted Artifact updates the next cut has to carry.
func (w *Workspace) Receipts() int { return w.register.ReceiptCount() }

// checkWriteRoom refuses a write that would leave no room for the next cut.
func checkWriteRoom(accepted, edits int) error {
	if accepted+edits > MaxReceipts-receiptReserve {
		return ErrHistoryFull
	}
	return nil
}

// checkCutRoom refuses a cut that cannot carry every receipt, before any
// Keys or Checkpoint object is published.
func checkCutRoom(accepted int) error {
	if accepted > MaxReceipts {
		return ErrHistoryFull
	}
	return nil
}
