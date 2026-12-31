package next

import (
	envelope "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

func (c *Client) save(st *journal) error {
	if len(st.Abandoned) > 4096 || len(st.Outbox) > 4096 || len(st.Rewrite) > 4096 {
		return ErrLimit
	}
	if err := c.writeLocal(journalName, journalDomain, st); err != nil {
		return err
	}
	c.state = *st
	return nil
}

func (c *Client) writeLocal(name, domain string, value any) error {
	raw, err := c.sign(domain, value, maxJournal)
	if err != nil {
		return err
	}
	defer clear(raw)
	sealed, err := envelope.EncryptForPublicKeys(raw, []string{c.card.Recipient})
	if err != nil {
		return err
	}
	if len(sealed) > maxJournal {
		return ErrLimit
	}
	return c.local.Write(name, sealed)
}

func (c *Client) readLocal(name, domain string, value any) error {
	enc, err := c.local.Read(name)
	if err != nil {
		return err
	}
	if len(enc) > maxJournal {
		return ErrLimit
	}
	b, err := envelope.Decrypt(enc, c.keys.Identity)
	if err != nil {
		return ErrInvalid
	}
	defer clear(b)
	var s signed
	if artifact.DecodeBounded(b, &s, maxJournal) != nil {
		return ErrInvalid
	}
	defer clear(s.Body)
	if signing.Verify(c.card.Key, domain, s.Body, s.Sig) != nil {
		return ErrInvalid
	}
	if artifact.DecodeBounded(s.Body, value, maxJournal) != nil {
		return ErrInvalid
	}
	return nil
}

func (c *Client) load(genesis ID) error {
	if err := c.readLocal(journalName, journalDomain, &c.state); err != nil {
		return err
	}
	if c.state.Device != c.id {
		return ErrInvalid
	}
	if genesis != (ID{}) && c.state.Genesis != genesis {
		return ErrFork
	}
	if c.state.Head != nil {
		var err error
		c.pinned, err = decodeHead(c.state.Head)
		if err != nil {
			return err
		}
	}
	c.loadPlan()
	return nil
}
