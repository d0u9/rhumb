package resolve

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// plainData is every inventory field that names nothing: values, numbers,
// parse bookkeeping, and facts Load computes from references declared in
// referenceKinds. A field naming another object belongs in referenceKinds.
var plainData = map[string]bool{
	"Node.Artifacts": true, "Artifact.Values": true, "Artifact.Exports": true,
	"Account.GID": true, "Account.Group": true, "Account.UID": true,
	"ContainerNetwork.Gateway": true, "ContainerNetwork.Name": true, "ContainerNetwork.Subnet": true,
	"NetworkJoin.IP": true, "NetworkJoin.IPv6": true, "NetworkJoin.MAC": true,
	"Credential.Note": true,
	"Endpoint.Self":   true, "Zone.Domain": true,
	"Endpoint.Address":      true,
	"Attachment.Interfaces": true, "Host.Alias": true,
	"Attached.Key": true, "Attached.Source": true, "Attached.Path": true, "Attached.Alias": true, "Attached.Zone": true,
	"Naming.Domain": true, "Naming.Zones": true, "Naming.Interfaces": true, "Naming.Match": true,
	"NamePatterns.Nodes": true, "NamePatterns.Hosts": true, "NamePatterns.Devices": true,
	"Interface.Addresses": true, "Interface.MAC": true,
	"InterfaceAddress.DHCPReservation": true, "InterfaceAddress.IP": true,
	"Program.Upstream": true, "ProcessDecl.Upstream": true, "ValueUpstream.Values": true,
	"Instance.Role":   true,
	"Network.Gateway": true, "Network.Name": true, "Network.Subnet": true,
	"NetworkMember.Address": true, "NetworkMember.AddressID": true, "NetworkMember.Owner": true,
	"NetworkMember.Interface": true, "NetworkMember.MAC": true,
	"NetworkMember.Network": true, "NetworkMember.Reservation": true, "NetworkMember.Source": true,
	"Node.Accounts": true, "Node.Broken": true, "Node.Containers": true, "Node.Download": true,
	"Node.Logging": true, "Node.Group": true, "Node.ID": true, "Node.Instances": true, "Node.Networks": true,
	"Node.Overrides": true, "Node.Path": true, "Node.Platform": true, "Node.ServiceManager": true,
	"Endpoint.From": true, "Node.Profiles": true, "Node.Reaches": true, "Node.Runtime": true,
	"Override.Bind": true, "Override.ID": true, "Override.Name": true, "Override.Path": true,
	"Override.Ports": true, "Override.Unpinned": true, "Program.ContainersDefaulted": true, "Override.Values": true,
	"Port.Description": true, "Port.Names": true, "Port.Number": true, "Port.Protocol": true,
	"Port.Proxy": true, "Port.Published": true, "Port.Title": true,
	"ProcessDecl.Deploy": true, "ProcessDecl.Limits": true, "ProcessDecl.Self": true, "ProcessDecl.Values": true,
	"Profile.Bind": true, "Profile.Deploy": true, "Profile.Limits": true, "Profile.Ports": true, "Profile.Values": true,
	"Program.Bind": true, "Program.Deploy": true, "Program.ID": true, "Program.Limits": true,
	"Program.Name": true, "Program.NetworkOf": true, "Program.Path": true, "Program.Ports": true, "Program.Runtime": true,
	"Program.Self": true, "Program.Values": true,
	"Root.Problems": true, "Root.Hosts": true, "Root.Devices": true, "Root.Naming": true, "Root.Links": true, "Root.NetworkInfo": true,
	"Root.Networks": true, "Root.Nodes": true, "Root.Routes": true, "Root.Users": true,
	"Dirs.Host": true, "Dirs.Container": true, "Dirs.Commands": true, "Node.Dirs": true,
	"SelfRef.Key": true, "SelfRef.Name": true,
	"User.Credentials": true, "User.Devices": true, "User.Username": true,
}

// TestEveryInventoryFieldIsClassified fails on an inventory field that is
// neither a declared reference kind nor plain data, so a new reference
// cannot be added without declaring how it resolves and renames.
func TestEveryInventoryFieldIsClassified(t *testing.T) {
	refs := map[string]bool{}
	for _, k := range referenceKinds {
		refs[string(k.Field)] = true
	}
	set := token.NewFileSet()
	pkgs, err := parser.ParseDir(set, "../inventory", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, pkg := range pkgs {
		ast.Inspect(pkg, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, f := range st.Fields.List {
				for _, name := range f.Names {
					field := spec.Name.Name + "." + name.Name
					seen[field] = true
					if spec.Name.IsExported() && name.IsExported() && !refs[field] && !plainData[field] {
						t.Errorf("%s is neither a reference kind nor plain data", field)
					}
				}
			}
			return true
		})
	}
	for field := range refs {
		if !seen[field] {
			t.Errorf("reference kind %s names no inventory field", field)
		}
	}
	for field := range plainData {
		if !seen[field] {
			t.Errorf("plain data %s names no inventory field", field)
		}
	}
}
