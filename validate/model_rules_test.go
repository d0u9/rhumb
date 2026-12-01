package validate

// CheckModelRulesForTest isolates model diagnostics. End-to-end checks,
// including load, render roles and secrets, have their own CLI golden.
func CheckModelRulesForTest(in Input) []Issue {
	c := newCheckContext(in.Graph, in.Manifests, in.Exports, in.Model, in.Previous)
	for _, rule := range rules {
		if rule.modelRule {
			rule.Check(c)
		}
	}
	return c.issues
}
