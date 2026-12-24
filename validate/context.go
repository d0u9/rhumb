package validate

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

type checkContext struct {
	g                                                         *resolve.Graph
	inv                                                       *inventory.Root
	manifests                                                 map[string]confgen.Manifest
	exports                                                   map[string]confgen.Export
	model                                                     *derive.Model
	previous                                                  map[string]time.Time
	deployments                                               map[string]confgen.Deployment
	secrets                                                   *SecretsView
	issues                                                    []Issue
	nodeByID                                                  map[string]inventory.Node
	nodeIDsInOrder, userKeys, realIDs, routeNames, derivedIDs []string
	derivedByID                                               map[string][]derive.ExportInstance
	realPaths                                                 map[string][]string
	overridesByNode                                           map[string][]inventory.Override
	duplicateNodes, duplicateInstances                        []string
	invalidIDs                                                []instRef
	downstreamsOf                                             map[string][]downstream
	fanOutIDs                                                 []string
}

func newCheckContext(g *resolve.Graph, manifests map[string]confgen.Manifest, exports map[string]confgen.Export, model *derive.Model, previous map[string]time.Time) *checkContext {
	c := &checkContext{
		g: g, inv: g.Inventory(), manifests: manifests, exports: exports, model: model, previous: previous,
		nodeByID: map[string]inventory.Node{}, realPaths: map[string][]string{},
		overridesByNode: map[string][]inventory.Override{}, derivedByID: map[string][]derive.ExportInstance{},
	}
	c.indexPrograms()
	c.nodeIDsInOrder = slices.Sorted(maps.Keys(c.nodeByID))
	c.userKeys = slices.Sorted(maps.Keys(c.inv.Users))
	c.routeNames = slices.Sorted(maps.Keys(c.inv.Routes))
	c.realIDs = slices.Sorted(maps.Keys(c.realPaths))
	for ci := range model.ExportInstances() {
		c.derivedByID[ci.ID] = append(c.derivedByID[ci.ID], ci)
	}
	c.derivedIDs = slices.Sorted(maps.Keys(c.derivedByID))
	return c
}

func (c *checkContext) indexPrograms() {
	for _, n := range c.inv.Nodes {
		if n.Broken != "" {
			continue
		}
		if _, dup := c.nodeByID[n.ID]; dup {
			c.duplicateNodes = append(c.duplicateNodes, n.ID)
		}
		c.nodeByID[n.ID] = n
		c.overridesByNode[n.ID] = append(c.overridesByNode[n.ID], n.Overrides...)
		for inst := range c.g.Programs(n) {
			if strings.ContainsAny(inst.Name, inventory.QualifiedSep+":") {
				c.invalidIDs = append(c.invalidIDs, instRef{n.ID, *inst})
			}
			if len(c.realPaths[inst.ID]) > 0 {
				c.duplicateInstances = append(c.duplicateInstances, inst.ID)
			}
			where := inst.Path
			if where == "" {
				where = "node " + strconv.Quote(n.ID)
			}
			c.realPaths[inst.ID] = append(c.realPaths[inst.ID], where)
		}
	}
	slices.Sort(c.duplicateInstances)
}

func (c *checkContext) principalOf(id string) string {
	if inst, _, ok := c.g.Instance(id, resolve.SkipBroken); ok {
		return inst.Principal
	}
	return ""
}

func (c *checkContext) authored(id string) (instRef, bool) {
	inst, node, ok := c.g.Program(id, resolve.SkipBroken)
	if !ok {
		return instRef{}, false
	}
	return instRef{nodeID: node.ID, inst: *inst}, true
}

func (c *checkContext) add(format string, args ...any) {
	c.issues = append(c.issues, Issue{fmt.Sprintf(format, args...)})
}

// sortIssues orders a check's own diagnostics, leaving earlier checks untouched.
func sortIssues(issues []Issue) {
	slices.SortFunc(issues, func(a, b Issue) int {
		return cmp.Compare(a.Message, b.Message)
	})
}

// container is the container section of service's deploy.yaml.
func (c *checkContext) container(service string) (confgen.Container, bool) {
	if section := c.deployments[service].Container; section != nil {
		return *section, true
	}
	return confgen.Container{}, false
}
