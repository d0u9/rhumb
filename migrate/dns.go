package migrate

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/engine"

	"github.com/d0u9/rhumb/inventory"
	"github.com/d0u9/rhumb/resolve"
)

// migrationDNSReview describes inventory evidence only. DNS zones and their
// current answers are external to conf, so every record action remains a check.
func migrationDNSReview(rep *migrationReport, before, after engine.Loaded, oldID, newID string, nodeChanged bool, instances []Rename) {
	// Facts are keyed by the instance's ID before the migration, so the
	// same service compares with itself across a node or instance rename.
	renamed := map[string]string{}
	for _, change := range instances {
		renamed[change.To] = change.From
	}
	reverse := map[string]string{}
	for _, node := range after.Inv.Nodes {
		if node.ID != newID {
			continue
		}
		for _, inst := range node.Instances {
			local := inventory.LocalName(inst.ID)
			if from := renamed[local]; from != "" {
				local = from
			}
			reverse[inst.ID] = oldID + inventory.QualifiedSep + local
		}
		for _, o := range node.Overrides {
			local := inventory.LocalName(o.ID)
			reverse[o.ID] = oldID + inventory.QualifiedSep + cmp.Or(renamed[local], local)
		}
		for _, p := range node.Processes {
			local := inventory.LocalName(p.ID)
			reverse[p.ID] = oldID + inventory.QualifiedSep + cmp.Or(renamed[local], local)
		}
	}
	oldFacts := migrationPublishedFacts(before.Resolved, nil)
	newFacts := migrationPublishedFacts(after.Resolved, reverse)
	keys := map[string]bool{}
	for key := range oldFacts {
		keys[key] = true
	}
	for key := range newFacts {
		keys[key] = true
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		old, hadOld := oldFacts[key]
		new, hasNew := newFacts[key]
		if !migrationDNSAffected(old, new, hadOld, hasNew, oldID, newID, nodeChanged) {
			continue
		}
		item := migrationDNSItem{Name: new.name, OldName: old.name, Service: new.service, HostBefore: old.host, HostAfter: new.host}
		if item.Name == "" {
			item.Name = old.name
		}
		item.Service = cmp.Or(item.Service, old.service)
		instance, port, _ := strings.Cut(key, ":")
		item.Service += "/" + inventory.LocalName(instance)
		item.Port = port
		if len(old.ingress) == 0 && len(new.ingress) == 0 {
			item.NoIngress = true
		} else {
			item.IngressBefore, item.IngressAfter = migrationIngressList(old.ingress), migrationIngressList(new.ingress)
		}
		for _, nodeID := range migrationDNSNodes(old, new, oldID, newID) {
			oldNode := migrationNode(before.Inv, nodeID, oldID, newID)
			newNode := migrationNode(after.Inv, nodeID, newID, oldID)
			label := nodeID
			if nodeID == oldID && oldID != newID {
				label = oldID + " → " + newID
			}
			role := "Ingress"
			if !migrationIngressOnNode(old.ingress, nodeID) && !migrationIngressOnNode(new.ingress, nodeID) &&
				!(nodeID == oldID && migrationIngressOnNode(new.ingress, newID)) {
				role = "Backend candidate"
			}
			item.Addresses = append(item.Addresses, migrationDNSAddress{Role: role, Node: label, Before: migrationAddresses(oldNode), After: migrationAddresses(newNode)})
		}
		rep.DNS = append(rep.DNS, item)
	}
}

type migrationPublishedFact struct {
	name, host, service string
	ingress             []migrationIngress
}

type migrationIngress struct{ route, node string }

func migrationPublishedFacts(g *resolve.Graph, reverse map[string]string) map[string]migrationPublishedFact {
	facts := map[string]migrationPublishedFact{}

	add := func(node, id, service string, ports inventory.Ports) {
		for portName, port := range ports {
			if port.Published == "" {
				continue
			}
			identity := id
			if old := reverse[identity]; old != "" {
				identity = old
			}
			fact := migrationPublishedFact{name: port.Published, host: node, service: service}
			for routeName := range g.Inventory().Routes {
				hops := g.Hops(routeName)
				if len(hops) == 0 {
					continue
				}
				entry := hops[0]
				if entry.Instance == "" {
					continue // inventory validation reports malformed hops
				}
				for _, hop := range hops {
					if hop.Instance != "" && hop.Instance == id && hop.Port == portName {
						entryNode := migrationEntryNode(g, entry.Instance)
						fact.ingress = append(fact.ingress, migrationIngress{route: routeName, node: entryNode})
						break
					}
				}
			}
			slices.SortFunc(fact.ingress, func(a, b migrationIngress) int { return cmp.Compare(a.route, b.route) })
			facts[identity+":"+portName] = fact
		}
	}
	for _, node := range g.Inventory().Nodes {
		for _, inst := range node.Instances {
			add(node.ID, inst.ID, inst.Service, inst.Ports)
		}
		for _, override := range node.Overrides {
			add(node.ID, override.ID, "", override.Ports)
		}
		for _, proc := range node.Processes {
			add(node.ID, proc.ID, proc.Service, proc.Ports)
		}
	}
	return facts
}

func migrationEntryNode(g *resolve.Graph, id string) string {
	if _, node, ok := g.Instance(id, resolve.IncludeBroken); ok {
		return node.ID
	}
	if _, node, ok := g.Override(id, resolve.IncludeBroken); ok {
		return node.ID
	}
	if _, node, ok := g.Process(id, resolve.IncludeBroken); ok {
		return node.ID
	}
	return ""
}

func migrationDNSAffected(old, new migrationPublishedFact, hadOld, hasNew bool, oldID, newID string, nodeChanged bool) bool {
	if hadOld != hasNew || old.name != new.name {
		return true
	}
	if !nodeChanged {
		return false
	}
	if old.host == oldID || new.host == newID {
		return true
	}
	return migrationIngressOnNode(old.ingress, oldID) || migrationIngressOnNode(new.ingress, newID)
}

func migrationPresent(value string) string {
	if value == "" {
		return "(absent)"
	}
	return value
}

func migrationIngressList(ingress []migrationIngress) string {
	if len(ingress) == 0 {
		return "none known"
	}
	parts := make([]string, 0, len(ingress))
	for _, item := range ingress {
		parts = append(parts, fmt.Sprintf("route `%s` via `%s`", item.route, migrationPresent(item.node)))
	}
	return strings.Join(parts, "; ")
}

func migrationIngressOnNode(ingress []migrationIngress, node string) bool {
	return slices.ContainsFunc(ingress, func(item migrationIngress) bool { return item.node == node })
}

func migrationDNSNodes(old, new migrationPublishedFact, oldID, newID string) []string {
	seen := map[string]bool{}
	for _, item := range slices.Concat(old.ingress, new.ingress) {
		if item.node != "" {
			seen[migrationCanonicalNode(item.node, oldID, newID)] = true
		}
	}
	if old.host != "" {
		seen[migrationCanonicalNode(old.host, oldID, newID)] = true
	}
	if new.host != "" {
		seen[migrationCanonicalNode(new.host, oldID, newID)] = true
	}
	if len(seen) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(seen))
}

func migrationCanonicalNode(id, oldID, newID string) string {
	if id == newID {
		return oldID
	}
	return id
}

func migrationNode(inv *inventory.Root, id, movedID, otherID string) *inventory.Node {
	lookup := id
	if id == otherID && movedID != otherID {
		lookup = movedID
	}
	for i := range inv.Nodes {
		if inv.Nodes[i].ID == lookup {
			return &inv.Nodes[i]
		}
	}
	return nil
}

func migrationAddresses(node *inventory.Node) string {
	if node == nil || len(node.Networks) == 0 {
		return "(none in inventory)"
	}
	names := slices.Sorted(maps.Keys(node.Networks))
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, "`"+name+" "+node.Networks[name]+"`")
	}
	return strings.Join(parts, ", ")
}
