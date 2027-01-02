package next

// AtAnchor compares the visible environment with the most recent verified
// state on this device. It performs no I/O and confers no rights.
func (c *Client) AtAnchor(s Scope, anchor ID) bool {
	return anchor != (ID{}) && c.pinned.Scopes[s] == anchor
}
