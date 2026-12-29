package validate

import (
	"cmp"
	"fmt"
	"maps"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/derive"
	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

func ruleIdentifiers(c *checkContext) {
	for _, id := range c.duplicateNodes {
		c.add("node %q is defined more than once", id)
	}
	for _, ref := range c.invalidIDs {
		c.add("node %q: instance id %q may not contain %q or %q; the node is already part of its key", ref.nodeID, ref.inst.Name, inventory.QualifiedSep, ":")
	}
	for _, id := range c.duplicateInstances {
		c.add("instance %q is defined more than once, in %s", id, strings.Join(c.realPaths[id], ", "))
	}
	if c.inv.Universal != "" && !slices.Contains(c.inv.Networks, c.inv.Universal) {
		c.add("networks.yaml: universal %q does not name a network in the list", c.inv.Universal)
	}
	for _, id := range c.derivedIDs {
		cis := c.derivedByID[id]
		if len(cis) > 1 {
			routes := make([]string, len(cis))
			for i, ci := range cis {
				routes[i] = strings.Join(ci.Routes, "+")
			}
			c.add("instance %q is derived more than once, by routes %s", id, strings.Join(routes, ", "))
		}
		if r, ok := c.authored(id); ok {
			c.add("instance %q is both a real instance (on node %q) and a derived client instance", id, r.nodeID)
		}
	}
}

func checkServiceAndSecrets(c *checkContext) {
	c.reportUnresolved(resolve.TargetService, ownerSays("%s: service %q is not defined"), "Program.Service", "ProcessDecl.Service")
	for _, id := range c.realIDs {
		r, _ := c.authored(id)
		manifest, ok := c.manifests[r.inst.Service]
		if !ok {
			continue // reported above.
		}
		role := manifest
		// An instance's `self` declares the keys of the service's `set`
		// secrets. A name outside the service's declarations, or a key on
		// a name that is not a set, would be a credential sync generates
		// and nothing reads.
		for name := range r.inst.Self {
			decl, ok := role.Self[name]
			if !ok {
				c.add("instance %q: self %q is not one of %q's own secrets, which are %s",
					id, name, r.inst.Service, strings.Join(role.Self.Names(), ", "))
				continue
			}
			if !decl.Set && len(r.inst.Self[name]) > 0 {
				c.add("instance %q: self %q takes no keys, since %q does not declare it a set",
					id, name, r.inst.Service)
			}
		}
		// A port hands out the instance's own secrets by name, and a set
		// secret by <name>.<key>. A reference to something else is a value
		// the client never receives, and nothing in the rendered file says
		// it was meant to be there.
		for portName, port := range r.inst.Ports {
			for _, ref := range port.Self {
				sel := inventory.ParseSelfRef(ref)
				decl, ok := role.Self[sel.Name]
				if !ok {
					c.add("instance %q: port %q hands out %q, which is not one of %q's own secrets, which are %s",
						id, portName, sel.Name, r.inst.Service, strings.Join(role.Self.Names(), ", "))
					continue
				}
				if files := decl.Files(); len(files) > 0 {
					c.add("instance %q: port %q hands out %q, which is made of %s: a client asks for a certificate with upstream %q, and no port hands out its key",
						id, portName, ref, strings.Join(files, " and "), confgen.UpstreamCertificate)
					continue
				}
				switch {
				case decl.Set && sel.Key == "":
					c.add("instance %q: port %q hands out %q, which is a set: name one of its keys, as %s.<key>",
						id, portName, sel.Name, sel.Name)
				case !decl.Set && sel.Key != "":
					c.add("instance %q: port %q hands out %q, but %q is one value and takes no key",
						id, portName, ref, sel.Name)
				}
			}
		}
		// A service's exports are the directories under its own exports/,
		// so one that is listed and missing cannot happen. What can is a
		// directory holding a manifest that renders nothing.
		for _, name := range role.Exports {
			export, ok := c.exports[confgen.ExportKey(r.inst.Service, name)]
			if !ok {
				continue // its manifest is broken, which confgen reports itself.
			}
			if export.Template == "" {
				c.add("service %q: export %q declares no template, so it writes nothing", r.inst.Service, name)
			}
		}
		if c.principalOf(id) != "" && len(role.Upstream) == 0 && !c.g.StartsRoute(id) {
			c.add("instance %q: principal %q is unused because service %q declares no upstream", id, c.principalOf(id), r.inst.Service)
		}
	}
}

func ruleReservedPort(c *checkContext) {
	for _, id := range c.realIDs {
		inst, _, _ := c.g.Program(id, resolve.SkipBroken)
		if _, ok := inst.Ports["self"]; ok {
			c.add("instance %q: port \"self\" is reserved", id)
		}
	}
}

func ruleNodeFileAndAccount(c *checkContext) {
	for _, id := range c.nodeIDsInOrder {
		n := c.nodeByID[id]
		if n.ID == "" {
			c.add("node in %s requires a nonempty id", n.Path)
			continue
		}
		if base := strings.TrimSuffix(filepath.Base(n.Path), ".yaml"); n.Path != "" && base != n.ID {
			c.add("node %q is written in %s: name the file %s.yaml", n.ID, n.Path, n.ID)
		}
		for name, a := range n.Accounts {
			if a.UID <= 0 {
				c.add("node %q: account %q has no uid", n.ID, name)
			}
			if a.GID != nil && *a.GID < 0 {
				c.add("node %q: account %q: gid %d is negative", n.ID, name, *a.GID)
			}
		}
	}
}

func ruleBindConflicts(c *checkContext) {
	type bound struct {
		bind     string
		port     int
		protocol string
	}
	for _, nodeID := range c.nodeIDsInOrder {
		seen := map[bound][]string{}
		for _, inst := range c.nodeByID[nodeID].Instances {
			// A container with a network of its own binds inside its own
			// network namespace, where nothing else listens: what it holds
			// on the node is the host mapping derived for it.
			var mappings map[string]derive.Mapping
			if !inst.OnNodeNetwork() {
				mappings = c.model.Mappings(inst.ID)
			}
			for portName, port := range inst.Ports {
				binds := []string{inst.Bind}
				if mappings != nil {
					binds = mappings[portName].Addresses
				} else if inst.Containerised() && inst.Bind == "" {
					binds = c.model.Listens(inst.ID, portName)
				}
				for _, bind := range binds {
					for _, protocol := range c.protocols(inst.ID, portName, port) {
						b := bound{bind: canonicalAddress(bind), port: port.Number, protocol: protocol}
						seen[b] = append(seen[b], fmt.Sprintf("%s:%s", inst.ID, portName))
					}
				}
			}
		}
		bounds := slices.SortedFunc(maps.Keys(seen), func(a, b bound) int {
			return cmp.Or(cmp.Compare(a.bind, b.bind), cmp.Compare(a.port, b.port), cmp.Compare(a.protocol, b.protocol))
		})
		for _, b := range bounds {
			names := seen[b]
			slices.Sort(names)
			if len(names) > 1 {
				c.add("node %q: %s bind the same address, port and protocol (%s:%d/%s)", nodeID, strings.Join(names, ", "), b.bind, b.port, b.protocol)
			}
			// Empty binds keep service defaults. Only compare explicit addresses
			// within one family; IPv6 dual-stack socket policy is not modeled.
			ip, err := netip.ParseAddr(b.bind)
			if err != nil || ip.IsUnspecified() || ip.Zone() != "" {
				continue
			}
			wildcard := b
			wildcard.bind = "::"
			if ip.Is4() {
				wildcard.bind = "0.0.0.0"
			}
			if others := seen[wildcard]; len(others) > 0 {
				slices.Sort(others)
				c.add("node %q: %s and %s bind overlapping addresses on port %d/%s (%s and %s)",
					nodeID, strings.Join(names, ", "), strings.Join(others, ", "), b.port, b.protocol, b.bind, wildcard.bind)
			}
		}
	}
}
