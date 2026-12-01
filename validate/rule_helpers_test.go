package validate

import (
	"maps"
	"slices"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func processIssues(inv *inventory.Root, manifests map[string]confgen.Manifest) []string {
	g := resolve.Resolve(inv)
	c := newCheckContext(g, manifests, nil, derive.Empty(g, manifests), nil)
	ruleProcesses(c)
	return messages(c.issues)
}

func linkIssues(g *resolve.Graph, manifests map[string]confgen.Manifest) []string {
	c := newCheckContext(g, manifests, nil, derive.Empty(g, manifests), nil)
	ruleLinkEnds(c)
	ruleLinkPortExclusive(c)
	ruleLinkUnambiguous(c)
	return messages(c.issues)
}

func networkIssues(g *resolve.Graph, model *derive.Model, nodeByID map[string]inventory.Node) []string {
	c := newCheckContext(g, nil, nil, model, nil)
	c.nodeByID = nodeByID
	c.nodeIDsInOrder = slices.Sorted(maps.Keys(nodeByID))
	ruleNetworksHostsAndDNS(c)
	ruleDialTargets(c)
	return messages(c.issues)
}

func hostIssues(inv *inventory.Root) []string {
	c := &checkContext{inv: inv}
	checkHosts(c)
	return messages(c.issues)
}
