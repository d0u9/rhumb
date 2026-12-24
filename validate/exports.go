package validate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleExportsAndProfiles(c *checkContext) {
	servicesReached := c.model.ExportServices()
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
			if slices.Contains(c.manifests[service].Exports, export) {
				return
			}
		}
		if len(names) > 0 {
			c.add("%s: export %q is not one of the ways %s is written out", subject, export, strings.Join(names, ", "))
		}
	}
	for _, nodeID := range c.nodeIDsInOrder {
		n := c.nodeByID[nodeID]
		checkExport(fmt.Sprintf("node %q", nodeID), n.Export, servicesReached[nodeID])
		c.checkProfiles(n, servicesReached[nodeID], checkExport)
	}
	for _, key := range c.userKeys {
		// A person's own `export` narrows the files they carry themselves,
		// which anyone may have: it is the credentials no device of theirs
		// names, not a property of having no devices at all.
		checkExport(fmt.Sprintf("user %q", key), c.inv.Users[key].Export, servicesReached[key])
	}
	c.reportUnresolved(resolve.TargetService, ownerSays("%s: runs names service %q, which is not defined"), "Profile.Runs")
}

func (c *checkContext) checkProfiles(n inventory.Node, services map[string]bool, checkExport func(string, string, map[string]bool)) {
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
	owner, ownerKnown := c.inv.Users[n.Owner]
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
		case p.Runs == "" && p.Limits != nil:
			c.add("%s: limits are for a program that runs, and this profile runs none", subject)
		case p.Runs == "" && p.Deploy != nil:
			c.add("%s: deploy is for a program that runs, and this profile runs none", subject)
		case p.Runs == "" && (p.Bind != "" || len(p.Ports) > 0):
			c.add("%s: bind and ports are where a program listens; a profile that runs none has its listener in values", subject)
		case p.Export == inventory.ExportNone:
			c.add("%s: export none writes nothing; remove the profile instead", subject)
		case p.Runs == "":
			checkExport(subject, p.Export, services)
		}

		c.checkRunMode(subject, p.Deploy, []string{"dir", "account"})
		c.checkHostDir(subject, p.Deploy)
		c.checkHostAccount(subject, n, p.Deploy)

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
