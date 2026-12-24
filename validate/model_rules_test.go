package validate

import "slices"

// CheckModelRulesForTest isolates model diagnostics. End-to-end checks,
// including load, render roles and secrets, have their own CLI golden.
func CheckModelRulesForTest(in Input) []Issue {
	c := newCheckContext(in.Graph, in.Manifests, in.Exports, in.Model, in.Previous)
	c.deployments = in.Deployments
	for _, rule := range modelRules {
		rule.Check(c)
	}
	return c.issues
}

// CheckModelRulesReversedForTest runs the model rules last to first, to
// show that no rule depends on another having run before it.
func CheckModelRulesReversedForTest(in Input) []Issue {
	c := newCheckContext(in.Graph, in.Manifests, in.Exports, in.Model, in.Previous)
	c.deployments = in.Deployments
	for _, rule := range slices.Backward(modelRules) {
		rule.Check(c)
	}
	return c.issues
}
