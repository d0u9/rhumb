package inventory

import (
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLoadNamesOptionalAndStrict(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		broken        bool
	}{
		{name: "missing"},
		{name: "valid", content: "names: {service.example.com: host-a.dev.example.com}\n"},
		{name: "malformed", content: "names: [", broken: true},
		{name: "unknown field", content: "aliases: {}\n", broken: true},
		{name: "sequence", content: "names: [service.example.com]\n", broken: true},
		{name: "nested target", content: "names: {service.example.com: {target: host-a.dev.example.com}}\n", broken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.content != "" {
				writeFile(t, filepath.Join(root, NamesFilename), tc.content)
			}
			got, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if (parseProblem(got, NamesFilename) != "") != tc.broken {
				t.Fatalf("names.yaml problem = %q, want broken %v", parseProblem(got, NamesFilename), tc.broken)
			}
			if tc.name == "valid" && got.Names["service.example.com"] != "host-a.dev.example.com" {
				t.Fatalf("Names = %#v", got.Names)
			}
			if tc.name == "missing" && len(got.Names) != 0 {
				t.Fatalf("Names = %#v", got.Names)
			}
		})
	}
}

// A removed field is refused: names are computed, never written.
func TestLoadHostNamesFieldIsRefused(t *testing.T) {
	for _, doc := range []string{
		"hosts:\n  host-a:\n    names: {}\n",
		"hosts:\n  host-a:\n    interfaces:\n      en:\n        addresses:\n          v4: {network: home, ip: 10.0.0.10, names: [x.example.test]}\n",
	} {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, HostsFilename), doc)
		got, err := Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if parseProblem(got, HostsFilename) == "" {
			t.Fatalf("no problem for %q", doc)
		}
	}
}

// naming.yaml, hosts and devices load, and Attached sees hosts and
// devices alike: a device's alias is its key and its zone the device zone.
func TestLoadNamingAndAttached(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, NamingFilename), "domain: example.com\nzones: {dev: {}, idev: {}}\ndevice_zone: idev\ninterfaces: [en10g, en]\n")
	writeFile(t, filepath.Join(root, HostsFilename), `hosts:
  host-a:
    alias: alpha
    zone: dev
    primary: en10g
    interfaces:
      en10g:
        mac: "02:00:00:00:00:01"
        addresses:
          lan-v4: {network: lan, ip: 192.0.2.10, dhcp_reservation: true}
devices:
  switch-1:
    primary: en
    interfaces:
      en:
        mac: "02:00:00:00:00:AA"
        addresses:
          lan-v4: {network: lan, ip: 192.0.2.20}
`)
	got, err := Load(root)
	if err != nil || parseProblem(got, HostsFilename) != "" || parseProblem(got, NamingFilename) != "" {
		t.Fatal(err, parseProblem(got, HostsFilename), parseProblem(got, NamingFilename))
	}
	if got.Naming.DeviceZone != "idev" || got.Naming.Domain != "example.com" {
		t.Fatalf("naming = %+v", got.Naming)
	}
	all := got.Attached()
	if len(all) != 2 || all[0].Alias != "alpha" || all[0].Zone != "dev" || all[0].Primary != "en10g" ||
		all[1].Alias != "switch-1" || all[1].Zone != "idev" || all[1].Source != "hosts.yaml: devices.switch-1" {
		t.Fatalf("attached = %+v", all)
	}
	members := got.NetworkMembers()
	if len(members) != 2 || members[0].Owner != "host-a" || !members[0].Reservation ||
		members[1].MAC != "02:00:00:00:00:aa" || members[1].Source != "hosts.yaml: devices.switch-1.interfaces.en.addresses.lan-v4.ip" {
		t.Fatalf("members = %+v", members)
	}
	data, err := yaml.Marshal(got.Hosts["host-a"])
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip Host
	if err := yaml.Unmarshal(data, &roundtrip); err != nil || !reflect.DeepEqual(roundtrip, got.Hosts["host-a"]) {
		t.Fatalf("roundtrip = %#v %v", roundtrip, err)
	}
}

func TestNamingZoneFormat(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, NamingFilename)
	writeFile(t, path, "domain: example.com\nzones: {dev: {}, public: {domain: example.net}}\n")
	naming, problem, err := loadNaming(root)
	if err != nil || problem != "" {
		t.Fatalf("loading naming: %v %s", err, problem)
	}
	for zone, want := range map[string]string{"dev": "host-a.dev.example.com", "public": "host-a.public.example.net"} {
		if got, err := naming.Name("host-a", zone); err != nil || got != want {
			t.Errorf("%s: %q, %v", zone, got, err)
		}
	}
	writeFile(t, path, "zones: [dev]\n")
	if _, problem, _ := loadNaming(root); problem == "" {
		t.Fatal("accepted legacy sequence")
	}
}
