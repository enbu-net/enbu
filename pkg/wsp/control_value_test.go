package wsp

// canonicalOf is c.canonical() for a Control that is not addressable.
func canonicalOf(c Control) Control { return c.canonical() }

// withEnvs is c listing each of resources.
func withEnvs(c Control, resources ...string) Control {
	for _, r := range resources {
		c = c.WithEnv(r)
	}
	return c
}

// applyDiff applies the change from base to next to base.
func applyDiff(base, next *Control) (Control, error) {
	b := diffControl(base, next)
	return applyControl(base, &b)
}
