package validate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

func ruleExportsAndProfiles(c *checkContext) {
	userKeys := c.userKeys
	nodeIDsInOrder := c.nodeIDsInOrder
	nodeByID := c.nodeByID
	manifests := c.manifests
	inv := c.inv
	servicesReached := c.servicesReached()
	// An `export` narrows to one of the ways the services this device
	// reaches offer. It names a directory under one of those services'
	// exports/, and the same name under two services is the point: a device
	// saying "link" takes each service's own link. Naming one none of them
	// offers writes nothing at all, silently, which is the failure this
	// reports.
	checkExport := func(subject, export string, services map[string]bool) {
		if export == "" || export == inventory.ExportNone {
			return
		}
		names := slices.Sorted(maps.Keys(services))
		for _, service := range names {
			if slices.Contains(manifests[service].Exports, export) {
				return
			}
		}
		if len(names) > 0 {
			c.add("%s: export %q is not one of the ways %s is written out", subject, export, strings.Join(names, ", "))
		}
	}
	for _, nodeID := range nodeIDsInOrder {
		n := nodeByID[nodeID]
		checkExport(fmt.Sprintf("node %q", nodeID), n.Export, servicesReached[nodeID])
		c.checkProfiles(n, servicesReached[nodeID], checkExport)
	}
	for _, key := range userKeys {
		// A person's own `export` narrows the files they carry themselves,
		// which anyone may have: it is the credentials no device of theirs
		// names, not a property of having no devices at all.
		checkExport(fmt.Sprintf("user %q", key), inv.Users[key].Export, servicesReached[key])
	}

}

func (c *checkContext) servicesReached() map[string]map[string]bool {
	authored := c.authored
	userKeys := c.userKeys
	nodeIDsInOrder := c.nodeIDsInOrder
	nodeByID := c.nodeByID
	g := c.g
	inv := c.inv
	servicesReached := map[string]map[string]bool{}
	reach := func(who, service string) {
		if servicesReached[who] == nil {
			servicesReached[who] = map[string]bool{}
		}
		servicesReached[who][service] = true
	}
	for _, key := range userKeys {
		for _, routeName := range inv.Users[key].Access {
			route, ok := inv.Routes[routeName]
			if !ok || len(route.Hops) == 0 {
				continue
			}
			if _, origin := g.Origin(routeName); origin {
				continue // Reported by resolution.
			}
			hop, _ := g.Entry(routeName)
			if hop.Instance == "" {
				continue
			}
			entry, ok := authored(hop.Instance)
			if !ok {
				continue
			}
			// A credential narrowed to fewer routes does not reach what
			// those other routes enter, and neither does the device
			// carrying it.
			for _, credential := range inv.Users[key].CredentialNames() {
				if inv.Users[key].OpensRoute(credential, routeName) {
					reach(key, entry.inst.Service)
					break
				}
			}
			for _, nodeID := range nodeIDsInOrder {
				n := nodeByID[nodeID]
				if n.Owner == key && inv.Users[key].OpensRoute(n.CredentialOr(), routeName) {
					reach(nodeID, entry.inst.Service)
				}
			}
		}
	}
	return servicesReached
}

func (c *checkContext) checkProfiles(n inventory.Node, services map[string]bool, checkExport func(string, string, map[string]bool)) {
	manifests := c.manifests
	inv := c.inv
	nodeID := n.ID
	if len(n.Profiles) == 0 {
		return
	}
	// A device with profiles is written out once per profile, and each
	// profile's own `export` takes the device's place. One written
	// beside them would be read by nothing.
	if n.Export != "" {
		c.add("node %q: export and profiles are not written together; give each profile its own export", nodeID)
	}
	// Profiles are ways a device is written out. A node nobody owns is
	// a machine running services, and nothing is written out for it.
	if n.Owner == "" {
		c.add("node %q: profiles belong to a device, and this node has no owner", nodeID)
		return
	}
	owner, ownerKnown := inv.Users[n.Owner]
	for _, name := range n.ProfileNames() {
		p := n.Profiles[name]
		subject := fmt.Sprintf("node %q: profile %q", nodeID, name)
		// The name ends a file name, so it cannot hold a path separator.
		if name == "" || strings.ContainsAny(name, "/\\ \t") {
			c.add("%s: a profile name ends a file name, so it cannot be empty or hold a slash or a space", subject)
		}
		// A profile that runs a program is one process, rendered by the
		// program's service from its bind, ports and routes; a profile
		// for a person is files, one per route, in an export's format.
		switch {
		case p.Runs != "" && p.Export != "":
			c.add("%s: runs %s, whose own service writes its configuration; export is for a profile a person carries, so remove it", subject, p.Runs)
		case p.Runs == "" && (p.Bind != "" || len(p.Ports) > 0):
			c.add("%s: bind and ports are where a program listens; a profile that runs none has its listener in values", subject)
		case p.Export == inventory.ExportNone:
			c.add("%s: export none writes nothing; remove the profile instead", subject)
		case p.Runs == "":
			checkExport(subject, p.Export, services)
		}
		if _, ok := manifests[p.Runs]; p.Runs != "" && !ok {
			c.add("%s: runs names service %q, which is not defined", subject, p.Runs)
		}
		// A profile chooses among the routes the device's credential
		// opens, as a credential chooses among its owner's.
		if !ownerKnown {
			continue
		}
		var opens []string
		for _, routeName := range owner.Access {
			if owner.OpensRoute(n.CredentialOr(), routeName) {
				opens = append(opens, routeName)
			}
		}
		for _, routeName := range p.Access {
			if !slices.Contains(opens, routeName) {
				c.add("%s: access names route %q, which this device's credential does not open; it opens %s",
					subject, routeName, strings.Join(opens, ", "))
			}
		}
	}
}
