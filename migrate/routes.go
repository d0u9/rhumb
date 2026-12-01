package migrate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/d0u9/rhumb/inventory"
)

func renameMigrationRoutes(inv *inventory.Root, changes []Rename) (map[string][]string, error) {
	refs := map[string][]string{}
	if len(changes) == 0 {
		return refs, nil
	}
	byName := map[string]string{}
	for _, change := range changes {
		if _, ok := inv.Routes[change.From]; !ok {
			return nil, fmt.Errorf("route %q does not exist", change.From)
		}
		if _, ok := inv.Routes[change.To]; ok {
			return nil, fmt.Errorf("route %q already exists", change.To)
		}
		byName[change.From] = change.To
		refs[change.From] = append(refs[change.From], "routes.yaml: routes."+change.From)
	}
	copyOf := cloneRoutes(inv.Routes)
	for from, to := range byName {
		route := copyOf[from]
		route.Scope, _ = inventory.RouteScope(to)
		delete(copyOf, from)
		copyOf[to] = route
	}
	inv.Routes = copyOf
	renameIn := func(list []string, where string) {
		for i, name := range list {
			if to := byName[name]; to != "" {
				list[i] = to
				if where != "" {
					refs[name] = append(refs[name], where)
				}
			}
		}
	}
	if len(inv.Sets) > 0 {
		sets := make(map[string][]string, len(inv.Sets))
		for name, members := range inv.Sets {
			members = append([]string(nil), members...)
			renameIn(members, "users.yaml: sets."+name)
			sets[name] = members
		}
		inv.Sets = sets
	}
	inv.Users = cloneUsersForRoutes(inv.Users)
	for _, user := range inv.Users {
		renameIn(user.AccessWritten, "")
		for _, credential := range user.Credentials {
			renameIn(credential.AccessWritten, "")
		}
	}
	for key, user := range inv.Users {
		for i, name := range user.Access {
			if to := byName[name]; to != "" {
				user.Access[i] = to
				refs[name] = append(refs[name], "users.yaml: users."+key+".access")
			}
		}
		for credentialName, credential := range user.Credentials {
			for i, name := range credential.Access {
				if to := byName[name]; to != "" {
					credential.Access[i] = to
					refs[name] = append(refs[name], "users.yaml: users."+key+".credentials."+credentialName+".access")
				}
			}
			user.Credentials[credentialName] = credential
		}
		inv.Users[key] = user
	}
	for i := range inv.Nodes {
		if len(inv.Nodes[i].Profiles) == 0 {
			continue
		}
		profiles := map[string]inventory.Profile{}
		for name, profile := range inv.Nodes[i].Profiles {
			profile.Access = append([]string(nil), profile.Access...)
			profile.AccessWritten = append([]string(nil), profile.AccessWritten...)
			renameIn(profile.AccessWritten, "")
			for j, route := range profile.Access {
				if to := byName[route]; to != "" {
					profile.Access[j] = to
					refs[route] = append(refs[route], inv.Nodes[i].Path+": profiles."+name+".access")
				}
			}
			profiles[name] = profile
		}
		inv.Nodes[i].Profiles = profiles
	}
	for from := range refs {
		slices.Sort(refs[from])
	}
	return refs, nil
}

func cloneUsersForRoutes(users map[string]inventory.User) map[string]inventory.User {
	copyOf := make(map[string]inventory.User, len(users))
	for key, user := range users {
		user.Access = append([]string(nil), user.Access...)
		user.AccessWritten = append([]string(nil), user.AccessWritten...)
		credentials := make(map[string]inventory.Credential, len(user.Credentials))
		for name, credential := range user.Credentials {
			credential.Access = append([]string(nil), credential.Access...)
			credential.AccessWritten = append([]string(nil), credential.AccessWritten...)
			credentials[name] = credential
		}
		user.Credentials = credentials
		copyOf[key] = user
	}
	return copyOf
}

// Target resolves a plain new route name within the source route's scope.
func (c Rename) Target() string {
	if !strings.Contains(c.To, inventory.QualifiedSep) {
		if scope, _ := inventory.RouteScope(c.From); scope != "" {
			return scope + inventory.QualifiedSep + c.To
		}
	}
	return c.To
}
