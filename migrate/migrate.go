// Package migrate plans inventory changes, edits YAML, applies validated plans,
// and reports impact, checklists, DNS, routes and secret changes. It accepts
// ordinary values and writes reports to a caller-supplied writer.
package migrate

// Rename changes one ID or name: a node, a network, an instance or a route.
type Rename struct{ From, To string }

// Options describes one migration and its local inputs.
type Options struct {
	Root, Secrets  string
	Node           Rename
	Networks       []Rename
	Instances      []Rename
	Routes         []Rename
	Published      []PublishedChange
	Hosts          []HostChange
	Scenario       string
	ExpectedInputs string
	// Confirm approves the prepared preview before any write; nil declines.
	Confirm func(prompt string) (bool, error)
}
