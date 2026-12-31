package next

import (
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// DraftInfo describes one entry in this device's protected journal. Deleted
// entries have no value to export. Never look up names in the current shared
// environment: a former member can still recover their own local work.
type DraftInfo struct {
	Pending
	Names      []string
	Deletions  int
	Unreadable bool
	Remote     bool
	Paused     bool
}

// Drafts reads only the metadata needed to select a draft for export.
// One damaged entry must not hide other drafts or block a workspace.
func (c *Client) Drafts() []DraftInfo {
	pending := c.Pending()
	list := make([]DraftInfo, len(pending))
	for i, q := range c.state.Outbox {
		list[i] = draftInfo(q, pending[i])
	}
	return list
}

func draftInfo(q *queued, p Pending) DraftInfo {
	info := DraftInfo{Pending: p, Paused: !q.Sent && !q.Attempted}
	ch, err := wire.DecodeChangesPayload(q.Draft, budget())
	if err != nil {
		info.Unreadable = true
		return info
	}
	defer clearEdits(ch.Edits)
	for i := range ch.Edits {
		v := ch.Edits[i].Value
		if v == nil {
			info.Deletions++
			continue
		}
		info.Names = append(info.Names, v.Metadata.Name)
		if len(q.Parts) == 0 && len(chunks(q.Scope, v)) > 0 {
			info.Remote = true
		}
	}
	return info
}
