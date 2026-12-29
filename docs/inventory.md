# Configuration: Inventory

The inventory is the set of facts `rhumb` renders from: which machines exist,
which services run on them, who is allowed to reach what, and which chains relay
through which. [`export.md`](export.md) describes the renderer and what it
writes. This page describes what it reads.

## Why it exists

Before the inventory, a service's values file carried three different kinds of
information at once:

```yaml
port: 1080                    # the shape of this service's configuration
server: 203.0.113.30          # where the upstream is
secret_server: exit-jp        # which credential opens it
```

Only the first line belongs to the service. The other two are facts about the
world, copied by hand into every values file that needs them, and copied again
into the server on the other end. Three things follow from that, and they are
what this page removes:

- **An address is written in many places.** A machine changing address means
  finding every values file that names it.
- **A credential is written twice and must match.** Adding a person means one
  edit on the server and one on their device, with the password typed into both.
- **Nothing knows what runs where.** Which instances share a machine can only be
  guessed from their names.

The inventory states each of these once. The renderer derives the rest.

## The model

| Term | What it is |
| --- | --- |
| **node** | A machine or device: a server, a home server, a laptop, a phone. |
| **network** | A named network that nodes belong to, such as `home` or `internet`. |
| **service** | One program a node deploys, with its template, defaults and output name: `ssserver`, `sslocal`, `hysteria2`, `microbin`. |
| **export** | One way of handing a credential to a person: a share URI, a JSON configuration, a QR code. Deployed nowhere. |
| **instance** | One service running on one node: its own ports, grants and values. Ordinarily one process and one rendered file. |
| **process** | One running program on a node, when it runs several instances: one rendered file, one container or unit. See [Processes](#processes). |
| **port** | A named listening port of an instance. Every port an instance listens on is named; an instance that listens on nothing has none. |
| **route** | An ordered list of hops, from where traffic enters to where it leaves. |
| **link** | A session one instance opens to another instance's port on another node, which route traffic may travel inside, with or against the direction it was opened. See [links.md](links.md). |
| **hop** | One step of a route, written `<node>/<instance>:<port>`. |
| **user** | A logical identity: a person, not a Linux account and not a password. |
| **credential** | One of a person's identities. A device names which one it uses; two naming the same one share a secret. |
| **group** | The directory a node's file sits in: whose machines these are — a person, or whoever hosts them. |
| **Access** | A credential for one party to reach one port, with the sources that grant it. Derived, never written. |
| **secret** | One credential value, one file. |

Two terms describe things the reader never writes. An **Access** is derived
from five sources: a user's access list (`route-user`), a route's hops
(`route-hop`), a portless route origin (`route-origin`), a link (`link`) or a dial into a port that authenticates
(`dial`); one Access keeps every source that gives it. A **principal** is
whatever holds one
— one of a person's credentials, or an upstream instance. They are named here
because the secrets layout and the rendered account tables are organised by
them.

A principal is never a device. How many credentials someone keeps is theirs to
decide: one password across a laptop and a phone is as real as one per machine,
and a model that made the device the identity could write down only the second.
A device names one of its owner's credentials instead, so both are one shape.

`connection` is deliberately absent. In an earlier design a connection was
something written by hand for every client reaching every server, which is the
N×M table this model exists to avoid. What remains of it is the route, which is
written once per chain, and the grant, which is derived.

Once the inventory is loaded, the resolve stage indexes its instances,
builds each declared process from its members, and parses hop, link and
dial references once. Derivation and validation read
that shared graph. Resolve records broken references, and derivation
computes addresses and the connections that can be made.

These fields name another object. Renaming a node, an instance, a network
or a route with `rhumb migrate` rewrites every field naming it:

| Names | Fields |
| --- | --- |
| an instance | route `hops`, link `from` and `to`, an instance's `dials`, `active_ingress`, `ingress_source` and `backend_for` |
| a network | `universal`; a host's `reaches`, `endpoints` keys, a name's `endpoint` and an address's `network`; a credential's `reaches`; keys of a node's `uplinks` and an instance's `networks` |
| a route or `@set` | `sets` members; the `access` of a user, a credential and a profile |

Renaming a declared process rewrites its `processes` key and its members'
`process` references. The rest are checked but not renamed: an instance's
`principal` and a node's `owner` (a user), a node's
`credential` (its owner's credential), `host`, `containers` keys (a container
network), `service` and a profile's `runs` (a service), `export`, a port's
`self`, a host name's `interface` and `address`, and a `names.yaml` alias's
target.

## Fixed names and example names

Everything on this page is written in terms of one worked inventory, and most of
the words in it are that inventory's, not the model's. An implementation that
recognises `ssserver`, `sslocal` or `internet` has hard-coded someone's
data.

**Fixed.** rhumb knows these and nothing else:

| What | The names |
| --- | --- |
| Files | `services/`, `services/<service>/exports/`, `nodes/`, `users.yaml`, `routes.yaml`, `links.yaml`, `networks.yaml`, `hosts.yaml`, `names.yaml`, `confgen.yaml`, `defaults.yaml`, `deploy.yaml`, `services/<service>/bin/` |
| Node keys | `id`, `host`, `owner`, `export`, `profiles`, `credential`, `runtime`, `logging`, `platform`, `service_manager`, `download`, `dirs`, `containers`, `uplinks`, `accounts`, `processes`, `instances` |
| Container network keys | `name`, `subnet`, `gateway`, `router`, per entry of a node's `containers` |
| Network membership keys | `ip`, `mac`, per entry of an instance's `networks` |
| Profile keys | `export`, `values`, `access`, `runs`, `bind`, `ports`, `limits`, `deploy` |
| Process keys | `service`, `values`, `deploy`, `limits`, per entry of a node's `processes` |
| Instance keys | `id`, `service`, `ports`, `process`, `runtime`, `bind`, `containers`, `network_of`, `networks`, `self`, `values`, `deploy`, `limits`, `dials`, `active_ingress`, `ingress_source`, `backend_for` |
| Port keys | `port`, `protocol`, `self`, `published` (a string or a list), when a port is written as a mapping rather than a bare number |
| User keys | `username`, `devices`, `export`, `credentials`, `access` |
| Credential keys | `note`, `access`, `reaches` |
| Route keys | `hops` |
| Network keys | `networks`, `universal`; per network `name`, `subnet`, `gateway` |
| Host keys | `hosts`; per host `interfaces`, `endpoints`, `reaches` |
| Interface keys | `mac`, `addresses`; named address `network`, `ip`, `dhcp_reservation` |
| Endpoint keys | exactly one of `address` or `from`; `from` has `interface`, `address` |
| Service manifest keys | `secret`, `auth`, `template`, `defaults`, `output`, `rotation`, `self`, `upstream`, `limits` |
| Limits keys | `memory`, `swap`, `cpus`, `pids`, `open_files` |
| Self declaration keys | `set`, `fields`, `kind`, `bytes` |
| Export manifest keys | `template`, `defaults`, `output`, `upstream` |
| Enumerated values | `devices: none`; `auth: per-principal`, `none`; `defaults: document`, `element`; `export: none`; `rotation: disruptive`; `protocol: tcp`, `udp`; `kind: printable`, `base64`, `uuid`, `certificate`, `opaque`; `upstream: shared`, `values`, `certificate`; `unlimited`, for any limit |
| Reserved words | `self`, as a port name and as a secrets path segment |
| Defaulted names | `default`, the credential a person has when they declare none and a device uses when it names none |
| Secrets path segments | `self`, and the `.previous` suffix |
| Selector fields | `node`, `user`, `service`, `export`, `profile`, `instance`, `route` |
| The loopback address | `127.0.0.1`, for two hops on one node |

**An example.** Every one of these is a name the inventory's author chose, and
the model attaches no meaning to any particular spelling:

| What | As written here |
| --- | --- |
| Service names | `ssserver`, `sslocal`, `hy2client`, `hysteria2`, `microbin`, `httpproxy` |
| Export names | `link`, `json`, `shadowrocket` |
| Network names | `home`, `internet` |
| Port names | `main`, `alt`, `proxy`, `local`, `web`, `socks`, `http` |
| Node, instance, user and route identifiers | `u-node-group-09-01`, `ss-sea01`, `dana`, `jp` |
| Host identifiers and dial names | `nas`, `printer`, `rss` |
| Names of an instance's own secrets | `auth_password`, `server_password`, `psk`, `tls_key` |
| Keys and fields of one of them | `main`, `backup`, `username`, `password` |
| Everything inside `values` | `masquerade`, `fast_open`, `public_path` — a template's own, not rhumb's |
| Output file names | `config.json`, `share.txt` |

`ssserver` is in the second table and not the first. No rule keys off it: a
service authenticates because it says `auth: per-principal`, and is reached
because something names it, not because of what it is called. The same is true
of `internet`, which is the universal network only because `networks.yaml` says
so.

## Files

```text
~/confgen/                    the generator root
├── services/<service>/       a program a node deploys
│   └── exports/<export>/     a way of handing that service's credential over
├── nodes/<group>/*.yaml      a machine, its networks, its instances or instance directory
├── nodes/<group>/*.instances/*.yaml  optional instance files
├── users.yaml                people and what they may reach
├── routes.yaml               chains
├── links.yaml                sessions between two instances that routes ride
├── networks.yaml             networks, their preference order and address ranges
├── hosts.yaml                hosts and devices: interfaces, IPs, reservations, endpoints
├── naming.yaml               optional naming rules: DNS domain, zones, interface keys, identifier patterns
└── names.yaml                optional DNS aliases

~/confgen-secrets/            the secrets root
```

The secrets tree is a separate root rather than a directory inside the generator root (`--root`).
A directory that is not under the repository cannot be committed by accident,
which a `.gitignore` entry only promises.

Everything except the secrets tree belongs in version control. Reviewing a
change to `users.yaml` is the audit: it says, in one diff, who gained or lost
access to what. The secret values are random bytes with no history worth
keeping — see [Secrets](#secrets).

### Starting a generator root

```bash
rhumb init [<dir>] [--secrets <dir>] [--gitignore]
```

`<dir>` is the generator root to create, and defaults to the generator root (`--root`). The
secrets root is a separate root, so it comes from `--secrets` or the secrets root (`--secrets`)
rather than from the same path, and is skipped when neither gives one.
`--gitignore` writes one into the secrets root as well, for the case where it
does sit somewhere a repository can see.

**It writes a scaffold, not an example.** Each file is a valid, empty one
carrying the comments that say what belongs in it, so `rhumb check` is
clean the moment it finishes and nothing has to be deleted before real content
goes in. A worked inventory to copy from is [`examples/conf/`](../examples/conf)
instead — an example written into someone's own root is a machine that does
not exist, and deleting it is a step the scaffold should not create.

**It never overwrites.** A root half-built by hand, or built by an earlier
version of this command, gains what it is missing and keeps what it has; the
report says which files were which. Running it twice is the same as running it
once.

`nodes/` and `services/` get a `README.md` each rather than being left empty,
since an empty directory does not survive version control, and the file
explaining what goes in the directory is the one that should be sitting there
when someone opens it.

## Nodes

A node is a machine or a device. Servers and phones are the same kind of thing
here, which is why the word is `node` rather than `host`.

Node files sit one level down, in a directory naming whose machines these are:

```text
nodes/
├── cloud/u-node-group-09-01.yaml
├── cloud/mn-ume-vps-linux-01.yaml
├── home/server.yaml
├── home/nas.yaml
└── dana/phone.yaml
```

The directory is the **group**: it sorts files, and rhumb reads nothing
further into it. A group named after a user does not make that user the owner;
a device names its `owner` in its own file.
Only one level is read: a directory is a group, never a path. A file written
straight into `nodes/` has no group, which is a group of one rather than a
special case.

```yaml
# hosts.yaml
hosts:
  u-node-group-09-01:
    endpoints:
      internet:
        address: 203.0.113.10
---
# nodes/cloud/u-node-group-09-01.yaml

# nodes/<group>/u-node-group-09-01.yaml
id: u-node-group-09-01
instances:
  - id: ss-sea01
    service: ssserver
    process: ss-main
    ports:
      users: 38250
  - id: ss-sea01-relay
    service: ssserver
    process: ss-main
    ports:
      relays: 49217
  - id: hy2-sea01
    service: hysteria2
    ports:
      users: {port: 443, protocol: udp}
host: u-node-group-09-01
```

Instances may live in the node file as above, or in a directory beside it when
the list makes the node file hard to read. The node file remains the source of
the machine's identity and networks:

```text
nodes/home/
├── server.yaml
└── server.instances/
    ├── http-home.yaml
    └── ss-home.yaml
```

```yaml
# hosts.yaml
hosts:
  home-server:
    endpoints:
      home:
        address: 10.0.1.10
---
# nodes/<group>/home-server.yaml
# nodes/home/server.yaml
id: home-server
instances:
  directory: server.instances
host: home-server
```

```yaml
# nodes/home/server.instances/http-home.yaml
id: http-home
service: httpproxy
bind: "0.0.0.0"
ports:
  proxy: 8118
```

The directory name is a single relative name beside the node file. Only its
direct `*.yaml` files are read, sorted by filename. Each file contains one
complete instance mapping, including its `id`, or a list of related instances
(for example, two MeTube instances). List entries keep their written order.
Other files, such as a README, are ignored. A node uses either an inline
`instances` list or a directory reference. A missing directory or malformed
instance file makes the node
**broken**, with the offending path in the error, rather than silently dropping
an instance. Instance IDs retain the same inventory-wide uniqueness rule.

A machine that both serves and reaches out is not a special kind of node. The
home server below answers requests on one instance, relays through a client
instance beside it, and hosts a service of its own:

```yaml
# hosts.yaml
hosts:
  home-server:
    endpoints:
      home:
        address: 10.0.1.10
---
# nodes/home/server.yaml

# nodes/<group>/home-server.yaml
id: home-server
instances:
  - id: http-home
    service: httpproxy
    bind: "0.0.0.0"
    ports:
      proxy: 8118
  - id: ss-home
    service: ssserver
    bind: 127.0.0.1
    ports:
      local: 1080
  - id: bin-home
    service: microbin
    bind: "0.0.0.0"
    ports:
      web: 8080
host: home-server
```

It has no address on `internet`, and does not need one: it reaches out through
NAT, and nothing connects to it from outside. `networks` says where a node can
be reached, not where it can reach — see
[below](#networks-and-how-an-address-is-chosen).

A node hosting no services needs only two lines:

```yaml
# hosts.yaml
hosts:
  dana-macbook:
    reaches:
      - home
---
# nodes/dana/macbook.yaml

# nodes/<group>/dana-macbook.yaml
id: dana-macbook
owner: dana
host: dana-macbook
```

`owner` is always written; the directory never supplies it. A node that hosts
services has none.

`credential` names which of its owner's credentials this device authenticates
with, and defaults to `default` — see [Users](#users). Two devices naming the
same one hold one secret between them.

A device has no `networks` at all: nothing connects *to* a phone, so it has no
address to advertise. `reaches` is how it says it can use the home network when
it is there.

Device network facts live in [device network inventory](#device-network-inventory).
A node writes `host: <id>` to bind them explicitly. Node `networks` and `reaches`
are computed values for algorithms/templates, not accepted YAML fields.

### Networks and how an address is chosen

```yaml
# networks.yaml

networks:
  - name: home
    subnet: 10.0.0.0/8
    gateway: 10.0.0.1
  - name: internet
universal: internet
```

`networks` is a preference order, most preferred first. `universal` names the one
network every node can reach without saying so, and may be omitted, in which case
nothing is implicit and every node states what it reaches.

**A network may say what range it covers.** `subnet` is a CIDR prefix, and
`gateway` the router's address inside it. Both are optional, and both are
written only for a network someone administers: the internet has no subnet
worth checking. A network with a `subnet` has every literal address on it —
a [host interface's](#device-network-inventory) — checked to fall inside it, and every address
on it checked to be written once. Nothing is inferred from the prefix: rhumb
does not pick addresses, and a network without one is the same network,
unchecked.

One network is one layer-2 segment, the range its members' masks say. A
virtual machine bridged onto it is a member with an address in that range,
even when the address looks like another subnet: `10.0.31.31` on a `/8` is
on `home`, and writing it as its own network would claim a router between
the two that is not there.

Neither name is known to rhumb. `home` and `internet` are this inventory's
names, and the rule that one network is reachable from everywhere is expressed
by `universal` naming it rather than by the renderer recognising a word.

### Reached, and reaching

A node says two different things about networks, and NAT is why they cannot be
one field:

- **Host `endpoints`** maps a network to this node's connection target. It says where
  others can reach this node.
- **Host `reaches`** lists additional networks this node can open a connection on. It says
  nothing about being reachable.

A node reaches every network it has an endpoint on, and every node reaches the
`universal` network, so `reaches` is written only for a network a node can use
but has no address on: a phone on the home LAN, or a laptop there. A home server
behind NAT writes neither — its `home` address covers the LAN, and the universal
network is implicit.

Host `endpoints` is where others reach this node, which is not always what its own
interfaces hold. A machine published through a forwarded port writes the address
others dial, not the private one it is configured with; the field answers "where
do I send a packet for this node", and a reader copying an interface address into
it has answered a different question.

A node sitting on two networks writes both, and that is the whole of an edge
host in front of a private subnet:

```yaml
# hosts.yaml
hosts:
  edge-fra:
    endpoints:
      backend:
        address: 10.0.0.1
      internet:
        address: 203.0.113.40
---
# nodes/<group>/edge-fra.yaml
id: edge-fra
host: edge-fra
```

Backends on that subnet have a `backend` address and no `internet` one. They
still reach the internet, because reaching and being reached are separate
fields and `universal` covers the first — they fetch updates and send mail as
before. Nothing outside can open a connection to them, because nothing outside
has an address to dial. The separation that exists for NAT does this second job
unchanged, which is why a private subnet needs nothing new here.

### Choosing an address

The address at either end of a hop is never written down. It is chosen from the
two nodes involved:

It is the downstream's address in the innermost scope the two ends share.
Scopes nest: the networks in `networks.yaml`, then one node's loopback, then
the [container networks](#container-networks) on that node.

| The two ends | The address used |
| --- | --- |
| Two instances sharing a container network | The downstream instance's name on the first they share, and the downstream port |
| The same node, the upstream on [the node's network](#a-container-on-its-nodes-network) | `127.0.0.1` and the downstream port |
| The same node, the upstream a container with a network of its own, the downstream on the node's network | The `gateway` of the first container network the upstream joins that writes one, and the downstream port. An error when none does |
| The same node, two containers sharing no container network | An error: loopback inside the container is the container itself |
| The downstream has an address on a network the upstream reaches | That address, on the first such network in preference order |
| The upstream ends a link whose other end is on the downstream's node | The downstream's address as the link's far end dials it, by the same-node rows |
| Neither | An error naming both nodes and what each one reaches |

The rule is one-directional on purpose. A client reaching a server needs the
server to be reachable and the client only to be able to reach; requiring both
to be addressable would rule out every machine behind NAT, which is most of
them.

A machine changing address edits its named interface IP or literal host endpoint. References follow named IP edits;
changing an endpoint selection does not change either interface IP.

### A node's accounts

A node may list its POSIX accounts, for services that write numeric owners:

```yaml
accounts:
  svcuser: {uid: 1000}
  bob: {uid: 3003, gid: 65533, group: nogroup}
```

An unwritten `gid` is the uid, an unwritten `group` the account's name. A
template reads them as `(node).accounts.<name>` — `name`, `uid`, `gid`,
`group` — and an instance names an account rather than repeating its
numbers: a file on a volume keeps the number, so it is written once. A container and
[a process of the machine](export.md#whom-a-program-runs-as) run as the `account` of
their `deploy`. Leaving `gid` out follows the many systems that give each user a group
of its own with the same number; where users share one, as on macOS, write it.

## Hosts

`hosts.yaml` owns interfaces, named IPs, DHCP reservation intent, the rules
names are computed by, and connection endpoints. Deployment nodes reference
hosts explicitly. Appliances nothing is deployed to — switches, printers,
boards — are `devices`, a collection of their own keyed by alias: they have
interfaces of the same shape, a `primary`, and no endpoints or `reaches`, and
take part in DNS tables and reservations as hosts do. A device and a host
never share a key. There is one format and no conversion
or historical-compatibility reader.

## Device network inventory

`hosts.yaml` separates actual interface addresses from connection targets. A host
can have many interfaces/MACs and each interface can have many named IPs. A host
needs no deployment node, and a domain-only endpoint needs no invented interface.

```yaml
hosts:
  host-a:
    interfaces:
      wired:
        mac: "02:00:00:00:00:11"
        addresses:
          home-v4:
            network: home
            ip: 10.0.0.10
            dhcp_reservation: true
          extra-v4:
            network: home
            ip: 10.0.0.12
      wifi:
        mac: "02:00:00:00:00:12"
        addresses:
          home-v4:
            network: home
            ip: 10.0.0.11
            dhcp_reservation: true
    endpoints:
      home:
        from: {interface: wired, address: home-v4}
      internet:
        address: host-a.example.net
    reaches: [backend]
```

`home`, `internet` and `backend` must be declared networks. A deployment node
writes `id: node-1` and `host: host-a`, with no inline `networks` or `reaches`.
Binding is explicit and one-to-one; matching identifiers alone do not bind.
Runtime, ownership, accounts, containers, profiles and instances stay on the node.

| Field | Meaning and default |
| --- | --- |
| `interfaces` | Map of local stable interface identifiers; empty by default |
| `interfaces.<id>.mac` | Optional MAC, normalized to lower-case colon form; empty by default |
| `interfaces.<id>.addresses` | Named interface IP declarations; empty by default |
| `addresses.<id>.network` | Required declared network scope |
| `addresses.<id>.ip` | Required unscoped literal IP; not a domain |
| `addresses.<id>.dhcp_reservation` | Explicit MAC–IPv4 reservation; false by default |
| `alias` | DNS label the host's names are built from; empty publishes no name |
| `zone` | One of `zones` in `naming.yaml`; required with `alias` |
| `primary` | Interface carrying the host's own name; required with `alias` and interfaces |
| `endpoints` | One explicit connection target per network scope; empty by default |
| `endpoints.<network>.from` | Reference to this host's `interface` and named `address` |
| `endpoints.<network>.address` | Literal unscoped IP or bare ASCII DNS hostname, including an optional trailing dot |
| `endpoints.<network>.self` | `true`: the host's own `<alias>.<zone>.<domain>`; needs `alias` and `zone` |
| `reaches` | Additional outbound scopes; empty by default |

Host, interface and address keys start with an ASCII letter/digit and continue
with letters, digits, hyphens or underscores. They are inventory identities, not
OS names. Inventory YAML must contain exactly one mapping document; null roots,
extra documents, unknown keys, removed fields and null record mappings are
rejected. YAML merges are checked after applying explicit-key and first-merge
precedence, including root-level merges. An endpoint has exactly one of `from`, literal `address` and `self`. A reference
must resolve in the same host and network. Endpoints cannot reference endpoints.

Actual interface IPs are owned once per network. A MAC is counted once per
participating interface/network, regardless of the number of its IPs. Different
interfaces claiming the same MAC in that scope conflict. One MAC/network can
reserve at most one IPv4; additional static IPs remain valid. A MAC-only interface
creates no reservation. Reservation rows identify `host/interface/address`, or
`node/instance` for [a container on a network](#a-container-on-a-network), which is always reserved,
independently of node identity or the number of interfaces. IPv6 literals do not enable DHCPv6.

A referenced IP change affects its endpoint, host DNS and reservation. Switching
an endpoint reference leaves both interface IPs unchanged. Interfaces do not
publish endpoints or add outbound scopes implicitly. Effective connectivity
continues to use endpoints, explicit `reaches`, `universal` and network priority.
Public endpoints are not local IP ownership claims or proof of a local bind IP.
Existing listener/container-publication behavior is unchanged.

Names are computed from `alias`, `zone` and `primary`; see
[names on a network](#names-on-a-network). No host identifier becomes a DNS
name by itself. Service `ports.published` remains with services and
retains proxy-ingress derivation. Domain endpoints are used for dialing and as
external CNAME targets for published service names; they are never resolved
during loading. An endpoint alone generates no DNS record.
A name holds at most one A and one AAAA record in one scope; no DNS
balancing, PTR or general RRsets are added.

### Existing machine moves

Migration planning, YAML edits, apply, impact analysis and checklists live in
the `migrate` package. `cli.Migrate` wires flags and confirmation to that
package.
A front end's migrate flow can edit current Host fields for machine moves.
Interface-IP, MAC, literal endpoint and endpoint-selection edits are separate
intents. It does not convert configuration formats. Plans record the source host
in one current schema; there is no older-plan adapter.

Reviewed reports retain an input digest. Changed host/service/network inputs
refuse application. Replacement YAML loads and validates in a temporary tree
before application; existing originals are backed up and restored on handled
failure. This is not multi-file crash atomicity and applies no real DHCP, DNS,
OS networking or deployment changes.

## Instances and ports

An instance is one service running on one node. Unless it names a
[process](#processes), it is also one program and one rendered configuration
file. Its `id` is unique within its node, and does not repeat the node: the
instance is written under its node already, so a site code in its name would
say the same thing twice and change twice when the service moves.

Across the inventory an instance is `<node>/<id>`, and that is its key. A
route's hops are written that way, as is a selector that has to tell two
nodes' instances apart. A [dial](#dialling-a-service-that-is-not-on-a-route)
may leave the node out when its target is on the caller's own node. Secrets
are filed under the same two segments, `<node>/<id>/...`, in the store.

What the rendered files see is the `id` alone: it names the container, the
export directory and the host name on a container network, all of which live
on one node.

### Naming

The convention is `<service>-<index>`: `ss-01`, `hy2-01`, `caddy-01`. Two
instances of one service on one node take the next index, or a purpose suffix
when the difference is worth reading: `ss-pub` beside `ss-fam`.

Node names carry the site. The site codes are IATA, which are unique worldwide:
no two airports share one, and airport and city codes are assigned from the
same namespace, so `sea` and `nrt` cannot mean two places. That uniqueness is
worth having, and it holds only while one scheme is used throughout. Three
things break it:

- **Mixing schemes.** An invented abbreviation for a place with no airport is
  registered nowhere, so two of them will eventually collide. A site near an
  airport takes that code with a suffix — `sea-home` — rather than a new code.
- **Cloud region names.** `us-east-1`, `nyc3` and `ap-northeast` mean different
  places at different providers and are not comparable between them. They are
  not site codes.
- **Reading, not collision.** `SJC` and `SJO` are distinct codes for San José in
  California and in Costa Rica, and city names repeat across countries where the
  codes do not.

Node names keep their country prefix, which is redundant for uniqueness and
worth its three characters for reading a list of machines.

None of this is enforced, and it cannot be: no checker knows which scheme a name
came from. What is enforced is that instance identifiers are unique, so the cost
of getting a name wrong is an error that names both instances, not a
configuration that renders two things over each other.

### Dialling an upstream as a principal

An instance may name an optional `principal`: a user key from `users.yaml`
whose credential the instance carries when it dials its upstream.

```yaml
  - id: sslocal-nce01-01
    service: sslocal
    principal: cn-repeater
    bind: 127.0.0.1
    ports:
      socks: 1080
```

This does not grant access. The named user's `default` credential must already
open every route the instance enters; `users.yaml` remains the one grant table
and therefore the audit of who gained or lost access. It is always that one
credential: an instance carries a program's identity, and a program has one,
so there is nothing here to choose between. The service must declare `upstream`, since
otherwise no rendered file would consume the selected credential.

Usually `principal` is not written. When a service declares `upstream`, the
instance enters at least one route, and exactly one user's `default` credential
opens every route it enters, rhumb fills that user in: `users.yaml` already names
the only identity the instance could be carrying. With no such user, or with
several, the instance dials as itself unless it writes `principal`. A filled
principal is never written back by `rhumb migrate`.

This is separate from a device's `credential`: that key chooses which of a
person's credentials a device carries, while `principal` chooses which person
a service instance dials as. A server hosting a client process is not made that
person's device.

### Ports

**Every port an instance listens on is named**, including the only one:

```yaml
  - id: hy2-tzr01
    service: hysteria2
    ports:
      main: 443
```

There is no scalar `port:` shorthand. The alternative — a shorthand whose secret
paths are one level shallower — makes adding a second port to an existing
instance a migration of every secret file under it, where a silently missed file
is regenerated as a new random value and breaks the peer that still holds the
old one. One extra line per instance buys one shape everywhere: in hops, in
secret paths, in validation and in the renderer.

An instance that listens on nothing has no `ports` at all. A phone client that
runs as a system tunnel has no local port to declare, and inventing one would be
a number in a file that nothing reads. The argument for naming ports is about
secret paths splitting when a second port appears, and an instance with no ports
has no secret paths under it to split.

**A port may say its transport.** A bare number is TCP, which is what a reader
assumes when nothing says otherwise. A port on anything else is written as a
mapping instead, and the other ports of the same instance are untouched:

```yaml
  - id: hy2-sea01
    service: hysteria2
    ports:
      users: {port: 443, protocol: udp}

  - id: caddy-sea01
    service: caddy
    ports:
      https: 443
```

Two ports collide only when they share an address, a number **and** a
transport. A QUIC service on 443/udp beside a web server on 443/tcp is two real
listeners, and a check that knew only the number would call one machine bound
twice.

**Name a port after what arrives on it**, not after its position. A port is the
unit an account table belongs to, so `users` and `relays` say what a reader
needs — which of an instance's two tables this is — where `main` and `alt` say
only which was written first:

```yaml
  - id: ss-sea01
    service: ssserver
    ports:
      users: 38250
      relays: 52146
```

**Several ports of one program are one instance.** An instance is one rendered
configuration file, and one program reads one file, so the ports a single
program listens on belong together. Each port still has its own principals, its
own grants and its own account table; what they share is the file they are
written into, and whichever of the instance's own secrets each of them hands
out — see [a secret several people hold](#a-secret-several-people-hold):

```yaml
  - id: ss-sea01
    service: ssserver
    ports:
      users:  {port: 38250, self: [psk.main]}
      relays: {port: 52146, self: [psk.backup]}
```

**Two instances for one program.** A second server of the same service, with
its own configuration and its own values, is a second instance. When one
program serves both, each still names it as its `process`, and the node
declares the process with the service whose template writes the program's one
file:

```yaml
processes:
  ss-multi:
    service: ssserver

instances:
  - id: ss-sea01
    service: ssserver
    process: ss-multi
    ports:
      users: 38250

  - id: ss-sea01-legacy
    service: ssserver
    process: ss-multi
    ports:
      users: 38260
```

What [Processes](#processes) describes follows from that.

### Processes

**An instance is what the model reasons about; a process is what runs.** Routes,
grants, links, account tables and validation are all per instance, and an
instance naming no `process` is a process of its own, which is the ordinary
case. A node's `processes` declares a program that runs several instances as
one: one configuration file, one container or unit.

```yaml
processes:
  xray-nce:
    service: xray
    values: {}
    deploy: {}
```

`service` is the program: its template renders the process, and its deploy
directory, when it has one, deploys it. `values` and `deploy` are the
program's own, as an instance's are, and so is `self`: it narrows the
secrets the service declares for itself to the ones this process holds,
exactly as [an instance's](#a-services-own-secrets) does. A process using
none of an optional feature names the keys it does use, and is not asked
for that feature's:

```yaml
processes:
  proxy-a:
    service: proxy
    self:
      tunnel_key:      # holds this one; the service's other own keys are not implied
```

**The members keep everything that is theirs.** Each member's service still
decides what it is: whether it terminates, forwards or fans out, how it
authenticates, which ends of a link it may be. A program offering two modes is
two services, one per mode, and one process running an instance of each — a
relay that is both a tunnel's near end and a reverse proxy's portal is the case
this exists for. A member's service may then be a manifest alone, with no
template: it renders nothing of its own.

**The process is the target.** It is listed, selected and rendered in its
members' place, and it belongs to every route its members do. Its template
reads each member with [`members`](#the-render-context). Its ports are its
members', published as theirs are. The name a port is published at stays the
member's.

What one program shares, its members share: what runs it, its bind and its
container networks. Its [`limits`](#what-a-program-may-use) are written on the
process. Port names and numbers are distinct across them, since they listen in
one place.

`bind` is optional and defaults from the service's defaults file. A server binds
every interface; a client's local listener binds loopback.

Rule 14 normalizes explicit IP binds and rejects equal addresses or a wildcard
overlapping a specific address in the same IP family, on the same node, port
and protocol. It also checks derived host mappings for containers. It does not
resolve service defaults: two empty binds retain the existing duplicate-bind
check, but an empty bind is not assumed to cover an explicit address. IPv6
dual-stack socket options and runtime listeners are outside this check.

A port named `self` is rejected; see [Secrets](#secrets).

### The name a port is published at

**A port reached from a browser says the name it answers to**, as a bare
hostname:

```yaml
  - id: vault-fra
    service: vaultwarden
    bind: 127.0.0.1
    ports:
      web: {port: 8222, published: vault.example.com}
```

It is written on the port rather than on the route because three different
readers need it, and only one of them is the proxy. A reverse proxy in front
matches its site block on it. **The service behind it needs the same string in
its own configuration** — Vaultwarden builds absolute URLs, a cookie domain and
a WebAuthn relying-party identifier out of it, and a value that disagrees with
what the proxy serves breaks sign-in rather than the page. And a person types it
into a browser.

A route could carry it instead, and then the second reader could not have it. An
instance's render context is a local view — its node, itself, its upstream, its
principals, its own secrets — and a value living on another hop of a route that
merely ends here is a backwards lookup. Reaching it would mean handing every
instance the route table, which is the one shape [the render
context](#the-render-context) is arranged to avoid.

A bare hostname, not a URL: the proxy's site block wants the name alone, and a
template that needs `https://vault.example.com` writes the scheme itself, where
the other direction would have every template take a URL apart.

A template reads its own port's name with `published "<port>"`, the way it
reads an account table with `principals "<port>"`. A proxy reads the names of
the ports it fronts from [`downstreams`](#the-render-context) instead, because
those belong to other instances.

A client reads the name of the port it dials as `(upstream).Published`. The
services on a node can answer to a name other than the node's — one shared, or
one each — while the node keeps its own address in `networks`, and an exported
link or configuration writes the service's name rather than the node's.
`(upstream).Address` is still the node's address chosen by the rule above, so
which of the two a file carries is the template's choice, usually
`or (upstream).Published (upstream).Address`.

The name is given only on an edge resolved on the `universal` network, which is
where a name is taken to resolve. An edge between two ends on one node, or one
resolved on a private network such as `home`, was chosen an address that
network needs — loopback, a LAN address — and a public name would send the
client out and back in, or nowhere. On those edges `(upstream).Published` is
absent, and `or (upstream).Published (upstream).Address` falls back to the
address the rule chose. An inventory with no `universal` network gives no
names this way.

`published` stands on its own. A service reached from a browser on its own
address, with no proxy anywhere, still has a name it answers to and still has to
render it into its own configuration. It is a property of the port, which is why
a port is where it is written.

**Sharing a primary name.** Two ports can share a primary name on one
node if they have different numbers or transports and neither is fronted by a
proxy that dispatches by name. See [rule 18](#validation). A port may also
declare several names as described under [names on a network](#names-on-a-network).

### What a proxy is told

A reverse proxy renders one site per downstream, and what it needs to know
about each is the downstream's, not its own:

- **Scheme** is the proxy port the route enters: a route entering at `http`
  is a plain-text site, at `https` one with a certificate.
- **`title` and `description`** on a port are what a page listing the proxy's
  sites shows for it.
- **`proxy`** in a service manifest is what a proxy in front of it must do —
  `forward_remote_addr: true`, `max_body: 128MB` — by the name the proxy's
  template reads. A port's own `proxy` overrides it key by key.

```yaml
ports:
  web:
    port: 8080
    published: clip.example.org
    title: Clip
    description: Paste bin.
    proxy: {max_body: 128MB}
```

A template reads them as `.Entry`, `.Title`, `.Description` and `.Proxy` on
each downstream. Moving a service behind another proxy moves none of it.

### An instance's own values

`id`, `service`, `bind` and `ports` are what rhumb itself needs: enough to
place an instance, find its template, and resolve every address and secret
around it. They are not enough to configure a service — Hysteria2 needs a
masquerade target, Shadowsocks a `fast_open` flag, an nginx server block
whatever an nginx server block needs — and none of that is a network fact, a
listening port, or shared by every instance of a service. `values` is where it
goes:

```yaml
  - id: bin-sea01
    service: microbin
    bind: 127.0.0.1
    ports:
      web: 8080
    values:
      public_path: https://paste.example.com/
      upload_enabled: true
```

`values` is opaque: rhumb parses it as YAML and nothing more. It does not
validate its shape and does not know what any key means. Where it reaches the
template follows from the service's defaults kind, and from nothing else: with
`document` defaults it merges over the whole defaults document, key by key,
and the instance wins; with `element` defaults it reaches the template
unmerged, and the template does the merging it wants. Either way a template
also reads it by name, as `(instance).values`. See
[two kinds of defaults](export.md#two-kinds-of-defaults).

**Only `values` merges.** `id`, `service`, `runtime`, `deploy`, `bind` and `ports` are rhumb's own and
stay out of the document: they are read through the instance function, so a
service's settings have one place a node file may write them, and a document
never grows a key no service declared.
This is deliberate, not a gap left for later: a masquerade target is Hysteria2's
concept, not the inventory's, and adding a typed field for every service's own
parameters would mean this page growing a section per service forever. What
belongs in the inventory is what routing, address resolution and secrets need to
work; what one instance of one service is configured to do belongs to that
service, expressed however its template wants it.

**A value that does not vary between instances of a service belongs in the
service's `defaults.yaml` instead.** A masquerade target chosen once and reused by every
Hysteria2 server is a default, not a value — `values` is for what a second
instance of the same service would need to say differently, MicroBin's public path
being the clear case: two MicroBin instances cannot share one.

An authored override on a client node carries `values` the same way it carries
`ports` and `bind`; see [what is derived](#what-is-derived).

### Dialling a service that is not on a route

A route is a chain someone chooses to use: a person picks it in a client, or a
program's single upstream follows it. Programs also call each other in
passing — a digest reading a feed reader's API, a feed reader fetching from a
feed generator — and those calls are neither a choice anyone makes nor an
entrance anything listens on.

Where the two run decides how such a call is written:

| The call | Written as |
| --- | --- |
| To a program on the same node, straight to it | `dials` |
| To another node | a [route that starts at the program](#route-origins) |
| Through a proxy or a relay, on whichever node | a route that starts at the program |
| To a server the caller knows by its [certificate](#what-a-service-needs-from-its-upstream) | a route that starts at the program, on one node too |

A dial knows its two ends and nothing between them. A call that leaves the node
has a path: the network it crosses, the proxy it enters by, the link it rides,
the port that must be open for it. A route is where a path is written. A dial to
another node is an error, and the message says to start a route there.

`dials` names the calls within a node, on the caller:

```yaml
  - id: digest-01
    service: ai-digest
    runtime: docker
    dials:
      rss: freshrss-01:web
```

Each key is the caller's own name for the dependency, and each value a hop,
`<instance>:<port>`. A template reads
it with `dial "<name>"`, which returns the same shape a proxy's
[`downstreams`](#the-render-context) entry has: the target's `Instance` and
`Port`, its `Number`, the `Address` chosen by [the usual rule](#choosing-an-address),
and its `Published` name when it has one:

```text
{{ with dial "rss" }}http://{{ .Instance }}:{{ .Number }}{{ end }}
```

`Address` is right for whichever of the two is a container: see
[choosing an address](#choosing-an-address).

A dial is not an edge. It plays no part in rule 8, and no route ever rides it. It
does say where the target has to be reached, as an edge does: the target's port is
[published](export.md#where-a-containers-ports-are-published) at the address the
dial resolves to, and nowhere on the node for a caller on a container network they
share. A port that only dials enter is not reached from outside, so one that
devices the inventory does not hold dial as well needs a route that starts at it. The
one thing a dial can carry is the caller's own account, when the port it dials
asks for one: see [below](#dialling-a-port-that-authenticates).

`dial` of a name the instance does not declare is a render error, not an
empty string: the value is an address, and an empty one renders a file that
looks complete and connects to nothing.

### Dialling a service by type

A service may declare what it dials, by the name its templates use:

```yaml
# services/digest/confgen.yaml
dials:
  rss: {service: freshrss, port: web}
```

An instance that writes no dial of that name gets the one instance of that
service, holding that port, in the innermost scope it shares with it: a
container network they both join, then its node. Two in the first scope holding
any is an error naming them; so is none on the node. A written dial always
wins. The resolved dial is an ordinary dial from then on — the render, the tree
and a migration see it — except that a migration never writes it into the file.

A service whose template reads a dialled instance's authored values requests
them on that dial:

```yaml
dials:
  rss: {service: freshrss, port: web, values: {}}
```

`(dial "rss").Values` is then the `values` mapping of the resolved target
instance, whether the dial was inferred or written by the caller. Service
defaults are excluded. The mapping is empty if the target writes no values.
Each dial declares its own need independently of the route's `upstream` and
of whether the dial uses a credential.

### Dialling a port that authenticates

A dial into a port whose service authenticates per principal is the caller's
own account there. The principal is the instance itself, as it is for a
link's `from` and for an upstream instance that names no `principal`: its
account is its flat id, and its secret is filed under the dialled port like
any other grant's.

```yaml
# services/broker/confgen.yaml
auth: per-principal

# services/mqtt-client/confgen.yaml
dials:
  mqtt: {service: broker, port: mqtt}
```

```text
{{ with dial "mqtt" }}{{ .Address }}:{{ .Number }} {{ .Account }} {{ .Secret }}{{ end }}
```

A client on `srv` named `app-01` gets the account `srv-app-01`, filed at
`srv/broker-01/mqtt/srv-app-01/default`. It reads only its own. The broker
reads every account on the port with `principals "mqtt"`, beside the people a
route grants there: a device reaching the same broker is granted by
`users.yaml` and a route, as before, and lands in the same table.

The server opts in by authenticating; a client that uses its account writes
nothing beyond the dial it already declares. A dial into a port that
authenticates nobody grants nothing, and `.Secret` there is a render error
rather than an empty string. A missing secret fails `--check` and the render, naming the
dial. The account is rendered into each file at export, so a client's bundle
never reads the server's install directory, and installing either first
makes no difference.

Renaming the caller renames its account and so rotates it, as renaming a
link's `from` does.

A caller that needs no account of its own, such as a program reading a service
on each person's behalf with credentials it gets elsewhere, says so on the
dial its service declares:

```yaml
# services/digest/confgen.yaml
dials:
  reader: {service: reader, port: web, credential: none}
```

`credential` is `own`, the default, or `none`. With `none` the dial grants
nothing: the port's `principals` leave the caller out, no secret is implied
for it, and the dial renders `.Address`, `.Number` and `.Published` with an
empty `.Account` and a `.Secret` that is a render error, as at a port that
authenticates nobody. Using the credential is the templates' business, so
the declaration is the service's: a dial an instance writes takes the
`credential` of the service's dial of the same name, and one the service
does not declare is `own`. At a port that authenticates nobody, `none`
changes nothing. Turning `own` to `none` leaves the secret in place for
`--check` to report as orphaned; turning it back implies the secret again,
and `secret sync` generates it only if it was removed.

Three other forms were considered and rejected:

- **A link.** A link is a session between two nodes that route traffic
  travels inside. An account is neither: its ends often share a node, and
  any edge from a link's end to the other node rides the link, so a client
  later becoming a route hop would send traffic to a broker that forwards
  nothing.
- **A key on the dial asking for an account**, such as `account: true`.
  Dialling a port that authenticates already says the caller needs an
  account; a key would only repeat it. `credential: none` is not that key:
  it says the caller does not use one, which the port cannot tell.
- **A user per program**, carried by `principal` over a route. It keeps every
  grant in `users.yaml`, at the cost of a user, a route and a container
  network scope a credential can reach, for each client. It stays open as an
  extension: an instance naming a `principal` may later carry that user's
  credential on a dial as it does upstream.

### What runs the process

`runtime` says what the process is delivered by, and it is one of `host`,
`docker` or `podman`. An instance that writes none takes its node's `runtime`,
and a node that writes none means `host`:

```yaml
id: network-1
runtime: docker
containers:
  - {name: web, subnet: 172.29.0.0/24}
instances:
  - id: bin-01
    service: microbin
    ports:
      web: 8080
  - id: sshd-01
    service: sshd
    runtime: host
```

A node may also write `platform`, its GOOS/GOARCH such as `linux/amd64`. Nothing
in the model reads it; it is carried into each instance's
[manifest](export.md#the-manifest), where a deployment picks the program's
release by it; a host instance's bundle needs it, or a builder's own choice.

`service_manager` says what runs the machine's services, which is what a host
instance's bundle registers with: `systemd` on Linux, `launchd` on macOS. A
system does not decide it, so a node may write it; one that writes none is
taken to run the one named here for its platform. There is no adapter for
another manager, so none other can be written, and `ctl` stops before changing
anything on a machine that the bundle's manager does not run. Containers do not
use it.

```yaml
id: host-a
platform: linux/amd64
service_manager: systemd
```

`download` rides along the same way:
`build` downloads a release when the bundle is built, for a machine that cannot
reach it, and `install` on the machine, the default. A builder's own choice
overrides it.

**A container with a network of its own binds `0.0.0.0`, and it is not written.** Inside such a
container every interface is the container's own, so no other bind is
reachable, and what may actually arrive is decided by the host mapping, which
is [derived](export.md#where-a-containers-ports-are-published). Writing another bind on
a container is an error.

**`ports` is the number reached from outside the container**, always, because
that is the number every edge dials and every proxy writes. A container's
internal number, when it differs, lives with the deployment tool that
publishes it and nowhere here — two numbers in this file would be two truths,
and the one the model needs is the outer one. Rule [14](#validation) reads
these numbers: two instances on one node may not bind the same address, port
and transport.

A service whose `deploy.yaml` has a `container` section gets its
[mapping](export.md#where-a-containers-ports-are-published) from the same
`ports` field the program's own configuration is rendered from, so the two
cannot disagree. For a service that holds none, or that writes its own compose
file, the mapping is a convention the inventory cannot check.

The connectivity graph badges a process
box for it.

### Where programs are installed

```yaml
id: host-a
dirs:
  host: /srv/apps
  container: /srv/containers
  commands: /usr/local/bin
```

- `host` holds a directory for every service that runs as a process of the machine, and
  `container` for every one in a container, by the service's name: `app` is installed in
  `/srv/apps/app`. An instance's own `deploy.dir` goes before them.
- What a program keeps between runs is below that directory, on the disk you choose for
  it here. So there is no default: `rhumb check` reports a container that nothing gives a
  directory, and a process under systemd. A launchd bundle without one runs from where it
  is unpacked, and its plan says so.
- Writing or changing a directory moves nothing: run `./ctl uninstall` in the old one,
  without `--purge`, move the data, and install again. For a process move `mnt/var/` to
  the new directory. For a container move the old directory itself to the new place: its
  data may be anywhere in `mnt/`, beside files that `ctl` placed, and the hidden record in
  the directory tells the two apart. Without that record `ctl install` refuses to write
  over those files. For a process, and a container on a schedule, `ctl install` stops when
  the instance is installed elsewhere, and says where. For any other container it asks
  before it starts empty, as long as the old container is there. Once that is removed
  nothing tells the instance from a new one, so move the directory first.
- `commands` is where [`ctl link`](export.md#bundle-ownership-and-host-dependencies) puts a
  service's commands: an absolute path for everyone on the machine, or one below `~/` for
  whoever runs it. Unwritten, it is `~/.local/bin`. A command linked before it was
  changed stays where it is until `ctl unlink` or `ctl uninstall`, which take off every one.

### What a program may use

`limits` is the most a program may use, counting every process it starts, but for
`open_files`:

```yaml
# services/example/confgen.yaml
limits: {memory: 1g, pids: 512}
---
# nodes/node-1.yaml
instances:
  - id: example-01
    service: example
    limits: {memory: 2g, swap: 0, cpus: 1.5, pids: unlimited}
```

| Key | Limits | Written as |
| --- | --- | --- |
| `memory` | memory, without swap | a whole number and `k`, `m`, `g` or `t`, in units of 1024 |
| `swap` | swap space alone | the same, or `0` for none |
| `cpus` | processor time, in CPUs | a number above 0, with at most three decimals |
| `pids` | processes and threads together | a whole number above 0 |
| `open_files` | files and connections each of its processes has open at once | a whole number above 0 |

A service gives its defaults in `confgen.yaml`. An authored instance, a process
in `processes` and a device profile with `runs` each lay their own over them,
key by key. Process members share one program, so only the process writes
`limits`.

Every key but `open_files` also takes `unlimited`, which removes the service's default and asks
the machine to apply no limit of its own. **A key nobody writes declares
nothing**: whatever policy the machine has stays in force, and limiting one
resource never limits another. A limit the machine puts on a group of programs
holds for this one too, `unlimited` or not. Every system has a highest number of open
files, so that one is always a number.

What happens at a limit is the platform's: running out of `memory` normally ends
a process of the program, `cpus` slows it down, `pids` makes starting
another process fail; at `open_files`, opening another file or connection fails.

The declaration is the same on every platform, and a platform that cannot keep
one refuses it rather than ignore it. See
[how limits are enforced](export.md#how-limits-are-enforced).

### Container networks

A node lists the container networks on it, in preference order, each with the
range it covers:

```yaml
containers:
  - {name: apps, subnet: 172.29.0.0/24}
  - {name: tailnet, subnet: 172.29.250.0/24, gateway: 172.29.250.1}
```

**The range is written, not left to the runtime.** A runtime creating a
network with no range picks a free one, and picks differently on every machine
that creates it, and after every time it is removed and created again. An
address fixed on the network is only fixed if its range is, so `subnet` is
required. `gateway` is optional; written, it lies inside the subnet, and no
instance holds it. It is the node's own address on that network, where a container
there reaches [what listens on the node's network](#a-container-on-its-nodes-network).
Two of a node's container networks may not overlap.
Host-interface subnets are not compared with container subnets: a host interface
may be the gateway interface of that same container bridge. The inventory does
not identify that relationship, so overlapping prefixes alone cannot establish
an error. Checks between these scopes remain undecided.

A network can declare one optional `router` as the local ID of an instance.
The instance must run on this node, join this container network and hold a
fixed address on it. A runtime-assigned address is insufficient. For
example, a bridge can declare its router this way:

```yaml
containers:
  - {name: edge, subnet: 10.0.5.0/24, router: router-01}
instances:
  - id: router-01
    service: example-router
    containers: {edge: 10.0.5.10}
```

A containerised instance joins the first unless it writes `containers`, a
mapping from each network it joins to the address it holds there:

```yaml
containers:
  apps:
  tailnet: 172.29.250.10
```

A network written with no address is joined with one the runtime assigns. A
written address is fixed: it lies inside the network's subnet, is not its
gateway, and no other runtime process on the node holds it there. Members of
one declared process share that container and must agree on its fixed addresses,
including whether an address is left to the runtime. IP comparisons normalize
equivalent spellings. Fix one when
something outside the model dials the container by address — a router
forwarding into the network, or a record naming it — and leave it to the
runtime otherwise, since every dial the model makes is by name. Every network
named is one the node lists. A host process joins none. A container on no
network — a node listing none — still has a network of its own: it may publish
ports, and dials nothing on its node.

**A container network is a scope inside the node.** Two instances sharing one
dial each other by instance name, which the compose file gives the
container as its alias on that network, and the edge between them never
reaches the host: it publishes nothing. A reverse proxy and its backends in
containers on one network is the case this exists for — the backends publish
no port at all, and only the proxy's entry does. Two instances sharing
several dial over the first of them in the node's order, the way two nodes
sharing several networks use the first in `networks.yaml`.

Another network on the same node is another scope: two instances sharing no
container network of one node share no scope below the node, and neither can
dial the other.

### A container on its node's network

What runs a program and whose network it uses are two facts. A host process is on
its node's network, and a container has one of its own unless it says otherwise:

```yaml
containers:
  - {name: apps, subnet: 172.29.0.0/24, gateway: 172.29.0.1}
instances:
  - id: meter-01
    service: example-meter
    runtime: docker
    network_of: node
    ports: {metrics: 9100}
```

A program that measures the machine's interfaces needs this, since a network of its
own shows it nothing else. `node` is the one value. Such a container joins no
container network and writes no `networks`; it may write a `bind`, as a host process
may, and nothing is published for it.

It listens and dials as a host process does. From it, everything on its node is at
loopback. A container beside it, on `apps` above, reaches it at the network's
`gateway`, 172.29.0.1, as it reaches a host process; without a `gateway` written
that is an error. Loopback inside that container is the container itself.

**Where it listens is derived.** No runtime publishes its ports, so the program
itself has to listen at the addresses its callers dial. A template reads them as
`listen "metrics"`, a list: the `bind` the instance writes, or else every address
its port [is reached at](export.md#where-a-containers-ports-are-published). For a
container with a network of its own the same call gives `0.0.0.0`, so one template
serves both. A machine whose address on a network is translated in front of it does
not hold that address: write `bind` there.

A gateway is where a caller dials, not a barrier: the machine answers at it from
other container networks too, unless its firewall says otherwise.

It takes Linux, where containers share the machine's kernel, and a runtime that is not
rootless: elsewhere a container network's gateway and the "machine's" network are
those of a virtual machine or of the runtime. Either is an error for another platform.
On a rootless runtime `ctl` refuses such a container, and one that dials a program on
its node's network. A host process that listens at a gateway starts
only once that container network exists; a container's `ctl` creates it.

### A container on a network

A container is reached through its node: an address on a container network
means nothing outside it. A program that finds devices by multicast, or that
devices must find, needs an address of its own on their network. Its instance
is then a member of that network, as a machine is:

```yaml
# nodes/node-1.yaml
containers:
  - {name: apps, subnet: 172.29.0.0/24}
uplinks:
  home: lan0
instances:
  - id: hub-01
    service: example
    networks:
      home: {ip: 10.0.0.21, mac: "02:00:00:00:00:21"}
```

`networks` names a network of `networks.yaml`, not a container network, and
writes the two facts only this container has. The subnet and gateway are the
network's. `uplinks` says, once per node, which device of the machine leads to
that network: a fact of the machine, the same for every container on it.

**It is beside the container networks, not one of them.** The instance still
joins its node's first container network, or the ones it names. A proxy and a
backend on that node dial each other there as before, by name. Nothing dials a
container at its address on a network: that address is for what the model does
not hold, the devices there. A container network is a range whose members the
node vouches for, and templates trust it as one; a network anyone can plug
into is not, so it is never listed in `(node).containers`.

**Both facts are fixed.** The container runtime assigns the address without
asking the network's DHCP server, so `rhumb reservations <network>` lists it
and the router keeps it for this container. In `naming.yaml`, `container_zone`
names the zone of these containers: `hub-01` above is
`hub-01.<zone>.<domain>` in the network's table. Without `container_zone` they
have no name. Two nodes' containers of one id on one network are a duplicate
name.

`ipv6: true` beside `ip` and `mac` lets the container use IPv6 on this network
too, for a protocol that needs it, such as Matter. Without it the container
has IPv4 only. Its IPv6 addresses and routes come from the network's router
advertisements, so the inventory writes none, and the name leads to `ip`
alone. Routes to other prefixes are accepted too, which is how a Thread border
router announces the devices behind it. A container network stays as it is.
Every device on the network can reach what the program listens on, over IPv6 as
over IPv4: a port without authentication must be bound to another address by
the program itself.

A container has one default route, and it leads to this network. So an
instance is a member of one at most; no container network it joins overlaps
that network; and nothing enters it at its node's address, since the answer
would leave by the other way. A route from another node, a route starting at
it and a published name leading to it are errors: they go through a proxy on
its container network. Programs on its container networks and on its node
still enter it, and devices reach it at its own address, so a port no edge
enters is published nowhere. Members of one process share the container and
write the same `networks`.

### What a container needs beyond the model

`runtime` says a process runs in a container. It does not say which image, which
volumes or which restart policy, and those are what a compose file is mostly
made of. They go in `deploy`:

```yaml
  - id: microbin-network-1-01
    service: microbin
    runtime: docker
    bind: "0.0.0.0"
    ports:
      web:
        port: 8080
        published: clip.home.lan
    deploy:
      image: danielszabo99/microbin:2.0.4
      dir: /srv/microbin
      volumes:
        - {source: /srv/uploads, target: /uploads}
```

For a service with a [`container` section](export.md#in-a-container) in its `deploy.yaml`,
`deploy` is a fixed set of keys, because the deployment tool reads every one of
them: `start`, `restart` and `stop_timeout`, which say
[how the program is kept running](export.md#how-a-program-is-kept-running), `schedule`, the
[times](export.md#schedules) of one that does not keep running, `image`, `dir` (the instance's directory on the machine, and
its compose project's name; below [its node's](#where-programs-are-installed) by default),
`container_name`, `hostname`, `account` (a name in the node's `accounts`, the
container runs as its uid), `dns`, `logging`, and `volumes`. A volume is
`{source, target, ro, propagation, external}`. `propagation`, one of `private`,
`rprivate`, `shared`, `rshared`, `slave` and `rslave`, is for a Linux node. `external: true` says a
source outside the instance's `mnt/` is there by design, such as a shared
disk; `ctl` does not ask about it, and a source inside `mnt/`
marked so is refused. A volume whose source is not the instance's own
directory is never created, since creating a mount point on a machine whose
disk is not mounted writes to the wrong disk. The service's `container` section
gives the defaults, and an instance's `deploy` lays over them key by key — a
list replaces a list, so the service's own mounts are in `deploy.yaml`, not
in its `defaults`.

A node may set the logging configuration for its generated Compose services:

```yaml
logging:
  driver: json-file
  options: {max-size: "10m", max-file: "3"}
```

The first declared block wins: instance `deploy.logging`, then the service's
`container.defaults.logging`, then node `logging`. Each replaces the entire
block, including options, since options depend on the driver. With no declaration,
logging is omitted from the manifest and Compose file. A block requires a
nonempty string `driver`, may have `options`, and accepts no other keys. Options
are literal non-null scalar values written as strings (for example, `3` becomes `"3"`).
Driver names and option contents are passed to the container runtime as written,
without template evaluation or a whitelist. Services writing their own Compose
file do not inherit node logging.

`deploy` is a second mapping rather than a corner of `values` because the two
have different readers — `values` configures the program, `deploy` starts it —
and a key that reached both would be one more place a rename has to be chased.

**Ports are not in it.** The mapping a container publishes is derived from
`ports` and from the edges and dials the model already resolves: a port its own node
enters publishes on loopback, and one entered from elsewhere publishes on this
node's address on the network that edge resolved. Both at once is an ordinary
port, and so is a node on two networks, so a port publishes on as many
addresses as it is reached over. Writing a port here would be a second truth.
See [where a container's ports are published](export.md#where-a-containers-ports-are-published).

**Secrets are not in it either.** The deployment names the rendered
configuration beside it; the credential stays in that file, and nothing about
rotation changes.

A service with no `container` section renders its configuration alone, and a
containerised instance of it writing `deploy` is an error rather than a mapping
nothing reads.

### Names on a network

Host and device names are computed, never written. `naming.yaml` declares
how they are built; a host writes an `alias`, a `zone` and its `primary`
interface; a device's key is its alias and its zone is `device_zone`, one of
`zones`. Service names remain on `ports.published`. A host without
an alias publishes no name.

```yaml
# naming.yaml
domain: example.com
zones: {dev: {}, vdev: {}, cdev: {domain: example.net}, idev: {}}
device_zone: idev
interfaces: [en, en2, wl]
---
# hosts.yaml (networks home and lab declared in networks.yaml)
hosts:
  host-a:
    alias: host-a
    zone: dev
    primary: en
    interfaces:
      en:
        addresses:
          home-v4: {network: home, ip: 10.0.0.10}
          home-v6: {network: home, ip: "2001:db8::10"}
      en2:
        addresses:
          lab-v4: {network: lab, ip: 10.1.0.10}
    endpoints:
      home: {from: {interface: en, address: home-v4}}
      lab: {from: {interface: en2, address: lab-v4}}
devices:
  switch-1:
    primary: en
    interfaces:
      en:
        addresses:
          home-v4: {network: home, ip: 10.0.0.2}
```

Each zone can set its own `domain`; otherwise it uses the top-level
`domain`. Convert a former list entry such as `dev` to `dev: {}`.
Each zone used by an alias needs a domain. An endpoint can use
`{self: true}` to address its host by `<alias>.<zone>.<domain>`; this needs
both an alias and a zone. Exactly one of `from`, `address` and `self` is
allowed. Address records still come from the addresses on that network.

Each interface `i` of alias `a` in zone `z` is `a-i.z.<domain>` on each of
its addresses, and the primary interface also carries `a.z.<domain>`. An
interface with an IPv4 and an IPv6 address on one network publishes its
name as an A and an AAAA record; two addresses of one family on one network
are a duplicate name. Interface keys of a named host or device must be in
`interfaces`, a zone in `zones`, and every part a DNS label.

`match` in `naming.yaml` holds the user's own identifier rules, as regular
expressions each identifier must match whole: `nodes` for node IDs, `hosts`
and `devices` for their keys. A named group `group` in `nodes` is the
directory under `nodes/` the node's file must sit in. `rhumb check` reports
every identifier off its pattern, a pattern that does not compile, and a node
in another directory than its ID names. An empty pattern matches anything.

```yaml
# naming.yaml
match:
  nodes: '(?P<group>[a-z]+)-[a-z0-9-]+'
  hosts: '[a-z]+-[0-9]+'
  devices: 'sw-[0-9]+|ap-[0-9]+'
```

A service name becomes a CNAME to the name of the interface its node's
`endpoint.from` selects in that network: the host's own name when that is the
primary interface. Without one it points directly to the endpoint: A/AAAA
for an IP, CNAME for a domain. A name fronted by a route's first hop uses
that proxy's host instead; existing proxy selection is unchanged. A hostname
endpoint makes published names CNAMEs to that external hostname, an
explicitly declared terminal rhumb never queries.

The resulting home table is:

```text
host-a-en.dev.example.com   A     10.0.0.10
host-a-en.dev.example.com   AAAA  2001:db8::10
host-a.dev.example.com      A     10.0.0.10
host-a.dev.example.com      AAAA  2001:db8::10
server.example.com          CNAME host-a.dev.example.com
switch-1-en.idev.example.com A    10.0.0.2
switch-1.idev.example.com   A     10.0.0.2
```

Optional generator-root `names.yaml` adds aliases without network fields:

```yaml
names:
  nas.example.com: host-a.dev.example.com
  files.example.com: nas.example.com
```

An alias is included on every network containing its target, including through
other aliases. A target absent from every network is an error. These aliases
apply to physical network tables, not node-local container tables.

`names "<network>"` returns records sorted by name, each with `Name`, `Type`,
`Value`, and `Source`. `Type` is `A`, `AAAA` for IPv6, or `CNAME`; `Value` is the
IP or target name. For hosts-only backends, `flatnames "<network>"` reads
the engine-provided table with the same names and sources and CNAMEs
resolved to terminal IP records. A flattening error is reported only when a
template requests that network with `flatnames`. Neither function makes
DNS requests or writes a DNS server. Both template functions propagate authored
DNS parse and derivation errors before any rendered bytes are returned.
Templates that do not read DNS tables can still render independently.

Rule 30 rejects duplicate names on a network (including A/CNAME conflicts and
hand aliases colliding with interface, host or published names), missing
same-network targets (except explicitly authored external endpoints), cycles,
and chains exceeding **8 CNAME hops**. A name may hold one A and one AAAA
record, never a CNAME beside either. Names are ASCII host names, compared
case-insensitively with a final dot ignored. Sources identify the authored
address each record comes from. Changing an alias or zone renames a host's
records without changing IP ownership or DHCP reservations.

### Exporting records for an external DNS tool

Use `rhumb dns <network> --domain example.com` to select records by name.
More specific domains declared in `naming.yaml` get their own records.
The filter preserves record values, including CNAME targets.

The machine's access address can be an IP or a domain; it does not imply control
of that domain. Published names come from the services on the machine:

```yaml
# hosts.yaml
hosts:
  host-a:
    endpoints:
      internet: {address: origin.example.net}
# nodes/node-1.yaml (separate file)
# id: node-1
# host: host-a
# instances:
#   - id: web
#     service: example
#     ports:
#       main: {port: 443, published: [web.example.com, files.example.com]}
```

Both names become CNAMEs to `origin.example.net`. Multiple published ports
requesting the same name and target produce one record with a deterministic
source. Repeating a name within one port remains an error. A published name
equal to the canonical domain endpoint requests no new record: that existing
access name must not become a self-CNAME. With `203.0.113.10` as the
endpoint they become A records; with `2001:db8::10`, AAAA. No interface or MAC
is required for an access endpoint. Existing proxy selection still determines
which machine answers a published service name.

Rule 30 compares records within each network table. Rule 18 separately checks
the primary published name (the first entry) globally: two nodes cannot declare
that same primary name even if their DNS tables belong to different networks.

`rhumb --root <root> dns internet` writes deterministic JSON to stdout:

```json
{
  "network": "internet",
  "records": [
    {"name": "files.example.com", "type": "CNAME", "value": "origin.example.net", "source": "node-1/web:main"},
    {"name": "web.example.com", "type": "CNAME", "value": "origin.example.net", "source": "node-1/web:main"}
  ]
}
```

Invalid inventory emits no JSON; a declared network with no records emits an
empty array. An external CNAME terminal is allowed only when derived from an
explicit machine endpoint. Aliases in `names.yaml` still need a target in an
authored network table, so typos cannot silently become external records.
Targets present in the local table are followed and checked for cycles even
when also used as an endpoint. `flatnames` refuses chains terminating outside
the inventory because their IP cannot be known without querying DNS.

A Cloudflare, BIND or other tool may consume these generic records. TTL, proxy
flags, provider credentials, zone ownership and synchronization policy belong
to that tool; rhumb neither calls providers nor performs DNS lookups.

**A container network has a table too, on its own node.** A name enters it
when a route enters on that bridge and its ingress instance has a fixed address
there. A dynamically assigned address contributes no record. Routes select
their [ingress names](#route-scopes), including a proxied site's dispatch name.
`names` and `flatnames` on a container network leave out names without a route
entering on that network. To put a name in a bridge's table, add the bridge to
the `also` of the route that publishes it, for example
`also: [edge]` on a `lan` route whose entry joins `edge` with a fixed
address. A resolver on a node reads its own node's
container tables with the same `names "<container network>"`; another node's
are not visible to it, since two nodes may each list a network of one name.
A resolver answering clients that reach a node through a router on one of its
bridges — a Tailscale subnet router, say — is the case this exists for: the
clients need the proxy's address on that bridge, not the node's own.

**Sharing a named ingress.** Write routes and published names once on
a name-dispatching source. Each additional entrance declares its source.
The source selects one member (including itself) for physical DNS tables.
All three references below use qualified instance IDs.

```yaml
# Node a
instances:
  - id: front
    service: gateway
    active_ingress: b/other
    ports: {in: 443}
  - id: app
    service: site
    ports: {web: {port: 8010, published: app.example.com}}
---
# Node b
instances:
  - id: other
    service: gateway
    ingress_source: a/front
    ports: {in: 443}
  - id: worker
    service: site
    backend_for: a/app
    ports: {web: 9000}
---
# routes.yaml
routes:
  site: {hops: [a/front:in, a/app:web]}
```

Both entrances serve the site. The second dials its own worker on port
9000. Each node can bind at most one local instance per original backend.
Entry port keys, numbers and protocols must match. A backend can change
the number but must retain the port key and protocol. An unlabelled local
backend inherits the original site's public names for rendering. Omit the
worker to keep the site without a destination.
An invalid explicit binding fails derivation. Shared forwarding rules cannot
ride links. Each entrance supplies its own runtime settings and credentials.

Changing only `active_ingress` to `a/front` selects the source's network
endpoints for its sites. Re-render the physical DNS tables after a change.
An explicit route name switches with the entrance. The backend's own
DNS records stay in place unless an unnamed proxy route serves them.
A local binding can replace only the last hop immediately after the
entrance. Binding an intermediate hop would drop the rest of the route
and fails derivation.
A published backend cannot belong to competing shared entrances. Changing
the active member does not switch container DNS, change routes or probe
running services. An active member needs a network endpoint and cannot bind
only to loopback.

A member resolves each route scope on its own node. A scoped physical
network requires an address there. A scoped bridge requires membership.
Additional local ports retain their own route scopes. Shared entries must
agree on caller identity handling. A binding must end at a local service
outside the ingress group. The model rejects per-principal entry ports,
different authentication requirements and caller credentials that would
need copying to a second backend. It never copies grants or secrets.

**A proxy's own sites are published on its port.** A reverse proxy also
answers to names it serves itself — a static site, a landing page — that no
port behind it publishes. They are written as the proxy's own entrance port's
`published`, which for this case is a list:

```yaml
  - id: caddy-home
    service: caddy
    ports:
      http:
        port: 80
        published: [server.example.com, example.com, daily.example.com]
```

A port's `published` is a string or a list of strings. `published "<port>"`
still returns one name, the first, since the templates reading it — a
service's own absolute URL — want one; `publishedNames "<port>"` returns
the whole list, and the physical network names table takes all of them. What a static site
serves, its root and its log, stays in the proxy's `values`, keyed by the
same name, because it is that service's configuration and not a network
fact; a name with no entry there takes the proxy's defaults.

Rule 18 checks the primary name. The DNS table checks names from the
full list for conflicts within each network.

## Users

```yaml
# users.yaml

users:
  dana:
    access: [jp, sea, home-sea, bin, nas]
    credentials:
      default:
        note: the laptop, the phone and the iPad
      work:
        note: the office laptop — revocable on its own
        access: [sea]

  friend-a:
    username: yak
    devices: none
    export: link
    credentials:
      default:
    access: [jp, sea]
```

`access` lists routes. `username` is the account name the services see, and
defaults to the user's own identifier, so it is written only where the two
differ.

### Credentials belong to the person

`credentials` names this person's credentials. Each is a mapping: `note` says
where it is used — free text rhumb never reads — `access` narrows it to
some of the person's routes, and `reaches` lists networks where the person
can use it without a modeled device. A person who declares none has one, called
`default`.

**The value is always a mapping, even where only the note is written.** A
credential that is one string today and a mapping the moment it narrows would
be two shapes for one thing, and every reader would have to know both. One
shape costs the common case a line and buys a key that can grow.

**How many credentials someone keeps is theirs to decide, not the service's.**
One password across a laptop and a phone is as real as one per machine: the NAS
has one `dana` in its account table either way, and a model that made the device
the identity could write down only the second. So the credential is declared on
the person, and a device names which one it uses:

```yaml
# nodes/dana/phone.yaml
id: dana-phone
owner: dana
# credential: default, so it is not written
```

```yaml
# nodes/dana/work-laptop.yaml
id: dana-work-laptop
owner: dana
credential: work
```

| | Account | Secret | Files |
| --- | --- | --- | --- |
| `default` | `dana-default` | `u-node-group-09-01/ss-sea01/users/dana/default` | one per device naming it, per route it opens |
| `work` | `dana-work` | `u-node-group-09-01/ss-sea01/users/dana/work` | one per device naming it, per route it opens |

Two devices naming one credential are **one principal**: one row in the
server's table, one file on disk, one password. They still render a
configuration each, because their local ports and client programs differ — they
share a secret, not a file.

**A credential is an account because it is declared, not because a device names
it.** Writing one down is the decision; a device only chooses which of them it
carries. So a credential no device names is still an account, with its own row
in the server's table and its own secret — it is one the person carries
themselves, onto whatever machine is at hand:

```yaml
  dana:
    access: [sea]
    credentials:
      default: whatever machine is at hand
      mbp: the laptop, revocable on its own
```

```yaml
# nodes/dana/mbp.yaml
id: mbp
owner: dana
credential: mbp
```

Here `mbp` is carried by that laptop and `default` by the person. Both are
accounts on the port `sea` enters; the first renders a file for the laptop, and
the second one named for the person, since there is no device to name it for.
A file the person carries is dialed from a machine this inventory does not
model. The `universal` network is implicit; the credential may also declare
`reaches: [home]` when the person uses it on an unmodeled device in that
network. A route whose entry has no address on any of those networks is an
error, and a rendered client file dials the entry on the first of those
networks, in `networks.yaml` order, where it has an address. With no
`universal` network declared, `reaches` is all such a credential has.

The alternative would be a credential that exists in `users.yaml` and nowhere
else: no account, no secret, no file, and nothing saying why. Declaring one is
the deliberate act, and deleting one is the other.

A device naming a credential its owner does not keep is an error listing the
ones they do.

**The account name is the username and the credential, always both.** A table
of `dana-default` and `dana-work` says what it is; one where the first
credential is bare and the rest are suffixed would rename the first the day a
second appears. `default` is a name like any other — it is written out in
account names, in secret paths and in the picture — and it is simply the one
you get without choosing.

The one exception is the service's to declare, not the person's: a service
whose accounts are POSIX users — Samba — writes
[`accounts: person`](export.md#the-account-name), and every account it holds is
the username alone. That is a whole service choosing, never the first
credential going bare, so nothing is renamed when a second credential appears;
a second one on that port is instead an error, since it would be a second
account under the same name.

**Keeping one credential per device is still available**, by declaring one per
device and naming them. That is the safer default in the sense that losing a
machine costs one deletion, and it is not the model's business to insist on it:
a person who uses one password everywhere is describing what they actually do,
and writing two values the server then has to carry would be the inventory
inventing a fact.

**Deleting one is a deliberate step.** Removing a credential leaves its value on
disk, where `secret sync` reports it as orphaned and never deletes it — it
cannot tell a removal from a rename. That report is the reminder to delete the
file and re-render the servers it reached; until both are done, the password
still opens the port. `rhumb check` names it.

### Named sets

`users.yaml` may name lists of routes that several people are granted:

```yaml
sets:
  proxies: [sea-ss, sea-hy2, hel-ss]
users:
  erin:
    access: ["@proxies", home/samba]
```

An access list — a person's, a credential's, a device profile's — names a set
as `@<set>`, and Load expands it in place. A set is an explicit list, never a
pattern: adding a route to it grants every person holding the set, and that
grant is one line in this file. A set names routes only, not other sets.
Renaming a route rewrites the sets that name it.

### A credential may open fewer routes

`access` on a credential narrows it to some of the routes its owner holds:

```yaml
  dana:
    access: [jp, sea, home-sea]
    credentials:
      default:
        note: the phone
      mbp:
        note: the laptop, which leaves the house
        access: [sea]
```

`mbp` is an account on the port `sea` enters and on no other. The laptop takes
a file for `sea` and none for `jp` or `home-sea`, and the account tables those
two routes enter never hold its password. Losing the laptop costs one route,
not every route its owner has.

**Access is granted to the person, and a credential chooses among it.** A
credential may name only routes its owner already holds; one naming a route
they do not is an error listing the routes they have. The alternative — a
credential reaching past its owner — would mean reading `users.yaml` twice to
answer what one person can reach, and the `access` line would stop being the
answer.

**Omitted, a credential opens every route its owner holds.** That is what a
credential without an `access` means, so adding a route to a person adds it to
each of their credentials, and only the ones that say otherwise stay behind.

**A device carries one credential and nothing else.** A route its credential
does not open is a route that device cannot take, however the owner's own
`access` reads, so nothing is rendered for the pair.

**Narrowing is not the same as a second person.** Two people are two account
names, two sets of files and two lines in the picture. One person with a
narrowed credential is one identity whose password for one line is revocable
on its own — which is what someone means when they say the laptop should not
be able to reach the house.

### A person with no device file

`devices: none` says this inventory has no node file for this person, and that
it is deliberate:

```yaml
  friend-a:
    username: yak
    devices: none
    export: link
    credentials:
      default:
    access: [jp, sea]
```

It says only that, and it decides nothing. Credentials are declared the same
way as anybody else's, and since none of them is named by a device, every one
is [carried by the person](#credentials-belong-to-the-person) — the same rule
as everybody, with nothing left on the other side of it. What the person copies
one onto is not modelled, because it cannot be: how many machines someone else
uses a configuration on is not a fact the inventory can hold, and inventing
node files for machines nobody tracks would make it lie.

**The key exists to tell two silences apart.** A person with no node file and a
person whose node files were put in the wrong directory look identical. `devices:
none` makes the first one something written down, so validation can name the
second — and writing it beside a node file that *is* theirs is a contradiction
validation reports.

With no node to carry an `export`, it is written on the user instead and means
the same thing. `link` is usually the answer: which program someone else runs
is not a fact the inventory can hold, and a share URI is the one form nearly
every program imports.

## Routes

```yaml
# routes.yaml

routes:
  jp:
    hops: [j-node-group-07-01/hy2-01:users]

  sea:
    hops: [u-node-group-09-01/ss-01:users]

  home-sea:
    hops: [home-server/http-01:proxy, home-server/ss-01:local, u-node-group-09-01/ss-relay:relays]

  bin:
    hops: [u-node-group-09-01/bin-01:web]
```

Each adjacent pair of hops is one edge. `home-sea` says traffic enters the home
server's HTTP proxy, passes to the Shadowsocks client on the same machine, and
leaves through the relay port in San Francisco. Two of those hops share a node
and one does not, and nothing in the file says so — the address rules above
settle it.

A route that starts at a listening port is also the unit a person is granted. That is deliberate: inserting a
relay into the middle of a chain changes the route's hops and changes nothing in
`users.yaml`.

A one-hop route is an ordinary route. Reaching a service directly is not a
special form.

### Route origins

A program can start a route by naming its instance without a port. Only the
first item can use this form. The next item names the first listening port
and must belong to a different instance.

```yaml
routes:
  push-monitor:
    hops: [host-a/monitor-01, host-b/proxy-01:https, host-b/gate-01:web]
```

An origin edge is addressed like any other edge: the two nodes' shared
network, never loopback across nodes. The public name reaches the template
as `Published` on the universal network and as `Exit.Published` behind a
proxy. If the proxy passes its caller's identity, the credential belongs at
the backend port. The origin uses its own account unless it
declares a `principal`, which selects that user's default credential.
`users.yaml` cannot grant an origin route. Keep a separate route beginning
at a port for people who reach the same service.

An origin can start multiple routes with different successors, and may also
be a listening hop of other routes. With more than one route, its template
selects one with `upstream "push-monitor"`, or goes through `upstreams`. `Service`
and `Node` are those of the instance a route ends at, whatever proxy or relay it
passes, so a collector that starts one route to each machine it reads needs no
second list of them:

```text
{{ range upstreams }}{{ if eq .Service "exporter" }}
- machine: {{ .Node }}
  address: {{ with .Exit }}{{ .Published }}{{ else }}{{ .Address }}:{{ .Number }}{{ end }}
{{ end }}{{ end }}
```

### Route scopes

A route written under a key that is a network name or a node id is scoped
there: the client must be on that network, or be that machine.

```yaml
routes:
  sea:
    hops: [u-node-group-09-01/ss-01:users]
  home:
    samba:
      hops: [home-server/samba-01:smb]
  home-server:
    sea:
      hops: [home-server/sslocal-01:socks, u-node-group-09-01/ss-01:relays]
```

A key holding `hops` is a route; any other key is a scope. A scoped route's
full name is `<scope>/<name>` — `home/samba` — and that is what `users.yaml`
grants and what `--route` renames. Where a name is shown to a person or used as
part of a derived id, `/` becomes `-`: `home-samba`.

Use `also` to give a route additional ingress scopes while retaining its
primary identity and existing grants:

```yaml
routes:
  lan:
    blog:
      hops: [node-a/proxy-01:https, node-a/blog-01:web]
      also: [edge, tunnel]
    home:
      hops: [node-a/proxy-01:https]
      name: home.example.com
      also: [edge]
```

`name` selects one name published by the ingress port. Without it, a direct
route covers all names published by its ingress port. An unnamed route
through a name-dispatching proxy covers its next hop's published names.
The proxy's own sites use direct routes or an explicit `name`. The proxy
receives the primary dispatch name in `.Published` and the other match names in
`.Aliases`. An explicit name selects the matching name at the proxy and is
visible to its backend through `publishedNames`; `published` returns the first
explicit name in route order when several routes select different names.
A client of the route reads the same name: its upstream's `Published` at the
entry, and `Exit.Published` behind the proxy.

Each scope contributes its usual publication: a physical network publishes
on the entry node's address there, a node publishes on loopback, and a bridge
adds no host address. The port publishes on the union of those addresses.
A top-level route still publishes on every network the node answers on.

A container network scope says the clients reach the entry on that bridge.
If they come through an instance on the bridge, the network can name it with
[`router`](#container-networks). Each network names at most one router. It
must be an instance of the same node with a fixed address on that network.
When the router applies SNAT to its bridge address, the entry sees that
address as the source of those clients. A template reads it through
[`node`](#the-render-context).

The entry is reached at its address on the bridge and publishes nothing,
which lets it listen on a port number the host already publishes. No
credential reaches a container network, so no credential opens a route whose
primary scope is one. A container network under `also` only adds a way in:
a credential still arrives through the primary scope, and a route may list
one there while a credential opens it.

Rule 33 checks every primary and additional scope: each scope names a network, a node or a container network
of the entry's node, and no name two of those use; the entry has an address
on the network, runs on the node or joins the container network; a
credential opening a route scoped to a non-universal network reaches that
network, through its own `reaches` or a device carrying it; and no credential
opens a route scoped to a container network.

Renaming a node renames its scope key and every grant naming a route in it.
Renaming a network moves routes in its primary scope and updates its references
in `also`; for a container network,
this applies only to routes entering on the network's node. Changing the
ingress port's published name with `--published` updates any route selecting
that name. The flag defaults to the primary name. Use `from=<hostname>` to
select an alias.

### Naming

A route's name says what the person is choosing when they pick it in their
client, because that is the only place a route name is ever read by someone who
is not editing these files.

Two things therefore stay out of the name:

- **The machine.** A route named `sea` may enter `ss-sea01` today and `ss-sea02`
  after that machine is replaced. Putting the instance in the name throws away
  the indirection that lets a chain be rebuilt without touching `users.yaml`.
- **The protocol**, unless the protocol is the choice. A line that happens to run
  over Hysteria2 is an implementation detail, and a route called `hy2` stops
  meaning anything once a second one exists. A line deliberately offered
  *alongside* the same exit over another protocol — one for speed, one for a bad
  network — is a real choice, and then it belongs in the name: `sea-ss` beside
  `sea-hy2`.

Where two things vary, the name carries both. `home-sea` names an exit and the
fact that it passes through the home server, which are independent of each
other.

Proxy exits and internal services share one namespace — `jp` beside `nas` —
because the person picks from one list and does not care which kind a name is.
That is one axis used deliberately, not two axes mixed by accident, which is
what a `sea` beside a `hy2` would be.

**A route is optional.** An instance nothing relays through and nobody is
granted — a web service reached from a browser, a port open only on the home
network — is a complete, valid instance with no route naming it. Nothing warns
about it.

### One upstream per instance

An instance forwards to one place, so a non-terminal hop must have the same
successor in every route that passes through it. Two routes sending `ss-home`
to different upstreams cannot both be rendered, and the error says so by name.

That constraint *is* rule-based routing — choosing an upstream per request by
domain or region — and it is not supported. When it is, a route will describe
which upstreams an instance can reach rather than which one it does, and the
rule set itself will stay in the instance's own configuration rather than
becoming an inventory concept. The error message names this so the reader knows
it is a boundary and not a mistake.

**Unless the service fans out.** A reverse proxy — Caddy, nginx, Apache — is one
entrance in front of many services, so it has as many successors as there are
routes through it. A service says so once, in its manifest, with
[`downstreams: many`](#a-service-that-fans-out), and rule 8 stops applying to
its instances:

```yaml
routes:
  vault:
    hops: [de-fra-htz-linux-01/caddy-01:https, de-fra-htz-linux-01/vault-01:web]

  bin:
    hops: [de-fra-htz-linux-01/caddy-01:https, de-fra-htz-linux-01/bin-01:web]
```

This is not the rule-based routing above, and the difference is not one of
degree. A proxy picks its upstream by the name the request arrived at, and every
route through it names exactly one — the value is
[the downstream port's `published`](#the-name-a-port-is-published-at), written in
the inventory and readable before anything runs. Rule-based routing picks an
upstream per request from a rule set this inventory does not hold, and one route
can then leave by several exits. The first is static fan-out and is derived; the
second is a decision at runtime, and it stays unsupported.

The hops stay a flat list either way. A route is still one chain from entrance
to exit; what changed is that two chains may share their first hop.

## What is derived

Nothing below is written by hand.

**Access.** Each record gives one principal access to one port and keeps
every source that grants it: a user opening a route, an upstream route hop,
a link, or a dial. A person’s credential opens their routes unless its own
`access` narrows them. A device names the credential it carries.

**Export instances.** A device and each route its credential opens produce a
file named `<node>-<route>-<service>-<export>`; a credential no device of
theirs names produces `<username>-<credential>-<route>-<service>-<export>`,
one per such credential, because the person carries it themselves. The service
is in the name because an export's name is unique only within its service. Its
values come from its own export's defaults. A device with
[profiles](#a-device-with-several-profiles) produces one file per profile
instead, named `<node>-<route>-<service>-<export>-<profile>`.

It is not a deployment. Nothing runs a share URI, and the program that reads a
JSON configuration runs on a machine this inventory does not model.

### Which export a person receives

**A service is a program a node deploys. An export is a way of handing that
service's credential to a person.** They are separate kinds of thing, and an
export sits inside the service it writes out:

```text
services/     ssserver  sslocal  hy2client  hysteria2  microbin  caddy
services/ssserver/exports/     link  json  shadowrocket
services/hysteria2/exports/    link  shadowrocket
```

A QR code settles the first half: nothing runs one, so a way of writing a
credential out is not a program. The nesting settles the second: an export
renders one service's `upstream` and nothing else, so it belongs to that
service rather than beside it. Two services each offering a `link` are two
exports, and the pair `<service>/<export>` is what names one.

**An export is named after the format, not after the program that reads it,
and not after the protocol** — the directory above it already says which
service this is. `json` is the JSON a shadowsocks-rust client reads. `sslocal`
is the program, and it is a *service*, because the home server deploys one:

```yaml
# nodes/home/server.yaml — a deployment
  - id: ss-home
    service: sslocal
    bind: 127.0.0.1
    ports:
      local: 1080
```

Those two are not the same file and should not share a template. `ss-home` is
a hop: `http-home` dials into its `local` port, so that port's number and
address are a contract other instances depend on. The file written for a
laptop is a leaf: nothing dials into it, and its local port means something
only to the applications on that machine. They will diverge, and each should
be free to.

**The directories a service holds are the ways it may be written out.** It
does not list them as well: a list could name a directory that is not there,
or miss one that is, and a reader would have no way to tell which of the two
is the truth.

```yaml
# services/ssserver/confgen.yaml
auth: per-principal
self:
  psk: {set: true, kind: base64, bytes: 32}
template: templates/config.json.tmpl
output: config.json
```

```yaml
# services/ssserver/exports/link/confgen.yaml
template: templates/share.txt.tmpl
defaults: element
output: share.txt
```

**An export manifest has three keys and no more.** No `ports`, since nothing
listens; no `auth`, since nothing connects to a file; no `self`, since what
it carries belongs to the service it reaches and arrives through
`upstream`. The manifest being half the size of a service's is the sign the
split is along the right seam.

**Every one of them is written.** Which form someone wants is a question asked
when the files are handed over, not when the inventory is written. So all of
them render, a bundle holds each, and a
[selector](export.md#targets-and-selectors) narrows to the ones this hand-over
needs:

```bash
rhumb export user:erin                                # every way
rhumb export user:erin export:link                 # one of them
rhumb export user:erin export:link export:json     # two of them
```

They share a credential — the account is the person's, not the file's — so
several forms cost several renderings and no extra secret.

**A device narrows to one of them** when it is known to run one program:

```yaml
# nodes/dana/phone.yaml
export: json
```

This is a property of the device rather than of each instance, because a device
runs one client program for everything it proxies. It does not say which
service it narrows *within*, and does not have to: a device granted both
Shadowsocks and Hysteria2 routes takes each service's own `json`. A name only
one of them offers narrows that one and leaves the other at everything it
offers.

**A service's exports and a device's `export` answer two different
questions.** The service's directories say which ways exist, which is a fact it
knows. The device says which one it can read, which is a fact only it knows — a
manifest that guessed would hand a phone a configuration written for a
command-line client.

So the resolution is:

1. **A service with no `exports/` writes nothing**, whatever the device says.
   MicroBin is reached from a browser: there is no file to hand over, and a
   route entering it still produces a grant, but no file. The address and the
   password reach the person some other way, which is the truth of how such a
   service is used and not something to invent a file for. `export` does not
   bring a file back — it chooses among the ways, never whether any exists.
2. Otherwise the node's `export`, or, for a file the person carries rather
   than a device, the user's, narrowing to that one way.
3. Otherwise every way the service names.

An `export` naming something none of the services this device reaches offers is
an error listing the services it does reach. It does **not** fall back to the
full list: the failure would then happen on the device rather than here.

### A device with several profiles

One device may run several programs that each want the same credential
written differently: sing-box and a browser's SOCKS listener on one laptop,
each on its own local port. `export` cannot say that — it picks one way for
the whole device — so a device may declare **profiles**, the uses it is put
to, by name:

```yaml
# nodes/dana/macbook.yaml
id: dana-macbook
profiles:
  singbox:
    export: singbox        # a format of its own: its own template
  browser:
    export: json
    values:
      local_port: 1080     # the same format, one value changed
    access: [sea]
```

A device with profiles is written out **once per profile**, and each profile
narrows in the device's place: its `export` chooses among the ways the
services it reaches offer, exactly as a device's `export` does, and unwritten
takes every one. The file name gains the profile —
`dana-macbook-sea-ssserver-json-browser`. A device without profiles is
written out once, as before.

**Two ways to make a profile different, and both are meant.**

- **A different format is a different export.** When the program reads a
  different file altogether — sing-box's configuration is not sslocal's
  `config.json` — the difference is a template, and a template lives in the
  service's `exports/<name>/` with its own `defaults.yaml`. The profile only
  names it. Every device with the same use names the same export, and the
  settings are written once.
- **The same format with a value changed is `values`.** A second listener on
  another port is not a second format, and copying a template to change one
  number is the copying this page exists to remove. `values` reach the
  template as the file's own values, as an authored override's do.

An instance authored on the device with a profile's file name still pins it,
and its `values` win over the profile's key by key. The profile says what the
use needs; the override is the exception for one route.

`access` narrows a profile to some of the routes the device's credential
opens, as a credential's `access` narrows its owner's. Unwritten, every one.

`runs` names the service whose program the profile is, such as `sslocal` or
`singbox`. **A profile that runs a program is one instance**, and one process: a single derived instance, `<device>-<profile>`, of the named service,
whose upstreams are every route its `access` opens. The service's own template
renders it, as it renders an authored instance of that service, reading
`bind` and `ports` from the profile, and `upstreams` — or `upstream`, for a
program that takes one, which then refuses a profile opening more. The export
adds a `manifest.yaml`, and a deployment tool installs the configuration as
that program's; see [the manifest](export.md#the-manifest). A profile that
runs a program takes no `export`: a server's exports are for files a person
carries, and a server does not know the formats of the programs dialling it.

Unwritten, the profile is files for a person to put wherever they go, one per
route in its export's format, with its listener in `values`; it takes no
`bind`, `ports`, `limits` or `deploy`. The service must be defined. With `runs`,
`deploy` may hold `dir`, where the bundle is installed on it, `account`, [whom the program runs as](export.md#whom-a-program-runs-as), and `start`, `restart` and `stop_timeout`:
[how the program is kept running](export.md#how-a-program-is-kept-running) on this
device, and `schedule`, [when it runs](export.md#schedules), over what its service writes.

**Profiles are uses, not accounts.** Every profile carries the device's one
credential, so the server's table holds one row for the device however many
profiles it has, and revoking the device revokes all of them. A use that must
be revocable on its own is a separate credential, and a credential is chosen
by a device, not by a profile.

A device with profiles does not also write `export`: each profile says its
own, and a device-wide one beside them would be read by nothing. A profile
with `export: none` is an error rather than a way of switching one off — a
profile writing nothing is a profile to delete. Profiles belong to devices; a
node nobody owns runs services and has nothing written out for it.

`rhumb export node:dana-macbook profile:singbox` hands over one use.

### When the client program is unknown

Two answers, and both already exist in the shapes above.

A **link export** writes the protocol's own share URI — `ss://`,
`hysteria2://` — to a text file. Nearly every client imports one, so one of
them per protocol covers every program nobody has written a template for. It is
what a credential carried by the person rather than by a device gets, since the
program it will be pasted into is not a thing the inventory can know, and it
costs nothing to write beside the others.

**`export: none`** says this device receives nothing. The grant is still
derived and the server still carries the account; only the file is absent, for a
machine configured by hand.

An export instance's ports are its own local listeners — the SOCKS and HTTP
ports an application on that device connects to. Nothing reaches a phone from outside,
so they are never hop targets, and they carry no secrets. Their names are read
by the template, which needs to know which listener is which; the address and
port at the far end are not written here, because the route derives them.

A derived instance is a default, not a fixed result. Authoring an instance with
the same identifier pins what it names and leaves the rest derived:

```yaml
# hosts.yaml
hosts:
  dana-phone:
    reaches:
      - home
---
# nodes/dana/phone.yaml

# nodes/<group>/dana-phone.yaml
id: dana-phone
instances:
  - id: dana-phone-sea-ssserver-json
    ports:
      socks: 10080
      http: 18080
host: dana-phone
```

Everything not written stays derived: the export, `bind`, and every value the
export's defaults supply. An override that replaced the whole instance
would mean copying a client configuration out in full to change one port, which
is the copying this page exists to remove.

`service` may not be written in an override. An export instance has none: it
follows from the route's entry hop and its `exports`, so a line naming it is
either redundant or a contradiction.

Written and derived instances share one namespace, so the uniqueness check
covers both.

**Grants.** One per (principal, port) pair: one for each credential granted a
route, and one for each non-terminal hop reaching the hop after it.

**One principal on one port is one credential**, whatever brings it there.
Two routes a person is granted that enter the same port give them two client
configurations and one account: a server's table has no way to tell which
route a connection came over, and nothing downstream could act on it if it
had. A second account on the same port therefore means a second credential,
not a second route — and declaring one is a line in `users.yaml`.

Two entries in `users.yaml` for one person are still the answer when the
accounts are meant to be independent of each other rather than one person's:
a separate access list, separate grants, and nothing tying them together.
[Rule 13](#validation) requires their rendered names to differ — a port cannot
hold two accounts called `dana-default`, and a server could not tell them apart
if it did.

**Server account tables.** The principals holding a grant on a port, rendered as
accounts. People and machines are listed together, because to the server they
are the same thing:

```text
ss-sea01, port users:
  dana-default
  dana-work
  yak-default

ss-sea01-relay, port relays:
  home-server-ss-home
```

Two ports of one instance carry two independent tables and two independent sets
of credentials.

## Secrets

`engine.ImpliedSecrets` decides which secret paths should exist, and
`engine.SecretShape` decides their value shapes and whether they can be
generated. `secretstore` only stores and retrieves caller-supplied paths and
values.

One credential is one file. A person’s credential uses:

```text
<node>/<instance>/<port>/<group>/<name>
```

| Segment | What it says |
| --- | --- |
| `<node>/<instance>` | Which instance the credential opens: its key, two segments |
| `<port>` | Which port of it — ports have separate account tables |
| `<group>` | The user key |
| `<name>` | The user’s credential name |

```text
~/confgen-secrets/
├── u-node-group-09-01/
│   ├── ss-sea01/
│   │   ├── users/dana/default
│   │   ├── users/dana/work
│   │   ├── users/friend-a/default
│   │   ├── relays/home/home-server/ss-home/default
│   │   ├── self/psk/main
│   │   └── self/psk/backup
│   └── bin-sea01/
│       └── self/auth_password
└── j-node-group-07-01/
    └── hy2-tzr01/
        ├── users/
        │   ├── dana/default
        │   └── friend-a/default
        └── self/tls_key
```

An instance using its own identity keeps its credential under
`<target-node>/<target-instance>/<port>/<source-group>/<source-node>/<source-instance>/default`.
The source group is the directory under `nodes/` that contains the source node
file. A node without a group omits that segment. A file cannot also be a
directory, so validation reports a conflict if a user's credential path is
equal to, or blocks, an instance credential path. The same check reserves
the `.previous` location for each account credential. Names that differ only
by case are treated as equal so that a tree can move between case-sensitive
and case-insensitive filesystems.

For an existing flat tree, move each instance credential and its optional
`.previous` sibling to the new layout before running `secret sync`. Base the
move on the current grant and preserve the files. When the connecting instance declares
`principal`, the named user is the group instead; for example an instance
dialling as `cn-repeater` reads
`u-node-group-09-01/ss-sea01/relays/cn-repeater/default`. This changes whose credential the
instance carries, not who is granted the route.

`self` is the exception, and sits at the instance level rather than under a
port: an instance's own secrets belong to the instance, and which of its
listeners hands one out is the port's business rather than the file's. An
instance may have several, and one of them may be a set of values or a record
of fields, so a path under `self` is one, two or three segments deep — see
[a service's own secrets](#a-services-own-secrets). `self` is therefore a
reserved port name.

The layout is grouped by what consumes the secrets, because rendering a server
reads every credential for one instance at once. Reading it the other way works
without decrypting anything: `ls` a port to see which devices can reach it, or
grep the tree for a node name to see what one device holds.

There is no index and no identifier to assign. A file's path is derived from the
same facts the renderer derives everything else from, so the set of files that
should exist is computable, which is what makes `secret sync` possible.

When a source node or instance is renamed, its credential moves with it.
The inventory migration computes both paths using the same rule as rendering.
To select every instance hosted on a machine, use an inventory selector such
as `node:u-node-group-09-01`.

### Editing without rhumb

The layout needs no tool to read or change: every value is a plain file, so a
machine with no rhumb on it still works with what is already there.

```bash
# every credential ss-sea01 holds, without decrypting anything special
find u-node-group-09-01/ss-sea01 -type f -exec sh -c 'echo "== $1 =="; cat "$1"' _ {} \;

# change one
printf 'new-value' > u-node-group-09-01/ss-sea01/users/dana/default

# who can reach it, with nothing decrypted
ls -R u-node-group-09-01/ss-sea01
```

This is not a fallback bolted on afterward — it is what one file per credential
buys, the same reason age and SOPS-based setups converge on it: a value
readable and writable with `cat` and a redirect outlives any tool built to read
it. Whatever rhumb grows to make this more convenient, `find`, `cat` and
`printf` keep working.

A file can carry notes for whoever opens it, such as the password behind a
stored hash. The first line is always value, even when it starts with `#`; any
later line starting with `#` is a comment and never reaches a render. Trailing
newlines are not part of the value:

```text
$2y$10$examplehashexamplehashexamplehash
# plaintext: correct-horse
```

### Viewing and editing several at once

Seeing every credential an instance holds today means opening each file in
turn; filling in several at once during a migration means the same, once per
value. `rhumb secret show <instance>` and `rhumb secret edit <instance>`
are for that:

- **`show`** reads everything under an instance — every port, every principal,
  its own secrets — and prints it as one structured block, generated on
  demand and never written anywhere.
- **`edit`** does the same, into a temporary file opened in `$EDITOR`. On save,
  each value that changed is written back to its own file, one write per
  changed leaf — editing several credentials in one pass still touches only the
  files that actually changed. A key added in the editor that names no path the
  inventory implies is refused: a name comes from `users.yaml` or a node file,
  never from typing it into an editor session, so `sync` cannot see it as an
  invented path with no history. A key removed in the editor is left alone —
  deleting a credential is `secret sync`'s and a person's own decision, the
  same way `sync` itself never deletes.

Both take a `node:`, `user:` or `route:` selector too, covering every instance
it matches — the query [above](#secrets) answers "everything on this
machine", these answer "let me see and change it."

Neither exists yet, and neither is a Cobra subcommand.
`inspect.md` is what implements them: `show` is a
secret view read, `edit` is `e` on it, so the write happens inside a leaf
command's page behind the usual confirmation dialog rather than from an
invocation outside the read-only reports `tui.md`
describes. What remains open in [`export.md`](export.md#open-questions) is the
command line alone.

### How a service says what it needs

A service declares whether its inbound side authenticates:

```yaml
# services/ssserver/confgen.yaml

secret:
  kind: base64
  bytes: 32

auth: per-principal
template: templates/config.json.tmpl
defaults: element
output: config.json
```

```yaml
# services/sslocal/confgen.yaml

auth: none
template: templates/config.json.tmpl
defaults: element
output: config.json
```

| `auth` | What a grant on one of this service's ports implies |
| --- | --- |
| `per-principal` | One secret per principal reaching each port, and a rendered account table |
| `none` | Nothing |

There is no third value. Declaring a secret and handing it out are two separate
things: [`self`](#a-services-own-secrets) declares one, and
[a port's own `self` list](#a-secret-several-people-hold) says it travels to
whatever is granted on that port. Either can be used without the other — MicroBin's admin password
goes to nobody, and a service can hand out a secret whose principals have none
of their own — so `auth` keeps only the question it was always answering: does
something reaching this service get a credential of its own.

`auth` is per service, and a client service usually declares `none`: its local
listener is not the protocol at all — a Shadowsocks client's loopback SOCKS
port authenticates nobody, while `ssserver` authenticates everybody.

`secret`'s shape is the protocol's:
Shadowsocks 2022 needs base64 of exactly the key size, not an arbitrary
password. A service that does not declare one gets a printable random string.

#### The shape of a secret

A shape is written in a service's `secret` block, on a name under `self`, and on
each of that name's `fields`:

| `kind` | `bytes` | The value |
| --- | --- | --- |
| `printable`, or omitted | The number of characters; 32 when omitted | A random string of letters and digits |
| `base64` | Required: the length before encoding | Random bytes in base64 |
| `uuid` | Not accepted | A random UUID, version 4 |
| `certificate` | Not accepted | A private key and its self-signed certificate: see [a self-signed certificate](#a-self-signed-certificate) |
| `opaque` | Not accepted | None: rhumb never generates it, and `secret sync` reports it missing until someone writes it |

Any other `kind`, and `bytes` where the table does not accept it, is an error when
the manifest loads. A changed shape applies to values generated from then on:
`secret sync` never replaces a file.

#### A self-signed certificate

A service whose clients hold its certificate, rather than trust an authority,
declares `kind: certificate` on a name under `self`. It is one credential of two
files, both PEM, and it takes no `fields`. With `set: true` only the instances
that name a key get one:

```yaml
# services/example-server/confgen.yaml
self:
  tls: {kind: certificate, set: true}
```

```yaml
# in the node file
  - id: app-01
    service: example-server
    self:
      tls: [main]
```

```text
node-1/app-01/self/tls/main/key
node-1/app-01/self/tls/main/cert
```

A template reads one as `{{ secret "tls" "main" "cert" }}`. The key is ECDSA
P-256. The certificate is valid for 3650 days, for a server only, and is no
authority. Its names are every name the instance's ports are published at, or the
instance's own name when there is none. No address is among them.

`secret sync` makes what is missing of the pair:

| On disk | `secret sync` |
| --- | --- |
| Neither | Makes both |
| The key alone | Signs a new certificate with that key |
| The certificate alone | Refuses, and generates nothing at all: a new key would not match it |
| Both | Leaves both |

So a certificate is replaced by deleting `cert` and running `secret sync`: its
fingerprint changes, and that of its public key does not. Deleting both files
changes both. When the instance gains a name the certificate lacks, `check` and `secret sync` say that
the certificate no longer fits, and leave it. An existing key is read as PKCS #8, a `PRIVATE KEY` block. A
certificate from an authority is `kind: opaque`.

### What a service needs from its upstream

`auth` and `self` describe the inbound side. `upstream` describes the other
one: what this program needs from the hop it dials, beyond the address, port
and account every template is given.

```yaml
# services/sslocal/confgen.yaml

auth: none
upstream:
  shared: {}
```

| Name | What it holds |
| --- | --- |
| `shared` | The secrets the upstream port hands to everything granted on it, in the order that port writes them |
| `values` | The upstream instance's own values, as that instance wrote them |
| `certificate` | The [self-signed certificate](#a-self-signed-certificate) of the instance that answers the connection, as PEM text. Never its key |

The first two are read at the instance the credential ends at, past any hop that
forwards or passes its caller's identity. `certificate` is read at the instance
the connection ends at, past a hop that forwards alone: a proxy that ends the
connection shows its own certificate, whoever authenticates behind it. Each member
of a [shared ingress](#names-on-a-network) has its own, and the one its
`active_ingress` selects is meant: that is where the name leads.

A declaration is empty, or carries `optional: true`:

```yaml
upstream:
  shared: {optional: true}
  values: {}
```

`optional` says the hop may hand over nothing. Without it, declaring `shared`
against a port that hands out none is an error, which catches the ordinary
mistake: a client unable to authenticate without the server's half of a
password, dialling a port that was never given one. It is written where one
program is configured both ways on different machines — a Hysteria2 instance
that obfuscates its handshake hands out an obfuscation password, and one that
does not hands out nothing and is still reachable. The template then renders
what it was given, which for an optional name may be an empty list.

Shadowsocks 2022 is the case it exists for. The password a client sends is
the server's PSK for that port and the client's own, joined, so `sslocal`
cannot render a working configuration from its own credential alone. The
order is the port's, because a protocol taking the two in the other order
authenticates nothing.

**The declaration is the consumer's.** A secret belongs to the instance it is
filed under, and it reaches another instance because the program dialling says
it needs it — never because the program listening happens to publish it. This
is the whole of the rule, and it is what keeps a web service's upload password
out of the reverse proxy in front of it: the proxy forwards, it does not
authenticate, so it declares nothing and is handed nothing, however much the
port it reaches hands to the people granted on it.

Reading it the other way round — every upstream port's `self` list travelling
to whatever dials it — makes two different facts one key. A port's `self` list
says what the *people* granted there hold; `upstream` says what a *program*
needs to connect. They coincide only while the person and the next hop are the
same party, which is exactly what a proxy in front of a service stops being
true.

`values` is the same rule applied to configuration rather than credentials.
Some of what a server is configured with is not the server's business alone:
a Hysteria2 instance that obfuscates its handshake is unreachable by a client
that does not obfuscate it the same way, and the range a client hops ports
over is a fact about the machine it dials. Written on the instance that
listens, it reaches the client's file from there, so the two cannot drift
apart the way two copies of one number do. Credentials never arrive this way —
they are `shared`, read from the secrets store — so declaring `values` hands
over no secret, whatever the instance holds.

`certificate` is for a client that knows the server by its certificate rather
than trust an authority. A template reads it as `(upstream).Certificate`, whole or
through [`certFingerprint` and `certPublicKeyPin`](export.md#the-template-language):

```text
{{ with (upstream).Certificate }}&pinSHA256={{ certFingerprint . }}{{ end }}
```

An instance that holds none is an error, or empty text under `optional: true`,
which is for a service whose other instances have a certificate from an
authority. One that holds several is an error either way, since nothing says
which is meant. A port's `self` list never names a certificate: it would hand out
the key with it. Neither a `dials` entry nor `link.from` takes
`certificate`: a caller that needs one starts a [route](#route-origins).

An export declares any of them the same way and for the same reason: the share URI
a person imports carries the same two-part password its client configuration
would, and is as unusable without the server's half.

A name rhumb does not understand is an error rather than something skipped.
Silently dropping a credential a program needs renders a file that looks
complete and does not authenticate, which is the worst of the ways this can
fail. Growing the list is adding a name, not changing the shape of the key.

### How a hop treats its caller

A service declares transport and identity separately. By default it
terminates the connection and uses its own identity if it calls the next
hop. A relay can pass bytes through with `forwards: true`. That also passes
the caller's identity. A forwarder cannot declare `identity: own`,
`auth: per-principal` or `self`.

A reverse proxy can terminate TLS, dispatch by site name and pass the
caller's credentials to a backend. This service can still declare `self`
for its own credentials. Use `identity: caller` with `auth: none`.

```yaml
# services/example-proxy/confgen.yaml
auth: none
identity: caller
downstreams: many
self:
  example-key: {kind: opaque}
```

```yaml
# routes.yaml
routes:
  push:
    hops: [host-b/proxy-01:https, host-b/gate-01:web]
```

If Alice has access to `push` and the backend authenticates each principal,
her credential lives at `host-b/gate-01/web/alice/default`. Her export uses
the backend's format, and the proxy uses the published name
`push.example.com` to dispatch the request. The route must end at a hop
that uses its own identity. One exception: a route whose only hop after its
origin is the proxy and whose `name` selects one of the proxy's own
published names serves a
site the proxy answers itself. While no credential opens it, nothing needs
to authenticate, so it may end there.

Templates read the entrance and the credential endpoint through
[`Reach`](#reach-and-exit).

### A service that fans out

A service that is one entrance in front of many says so once:

```yaml
# services/caddy/confgen.yaml

auth: none
downstreams: many
template: templates/Caddyfile.tmpl
defaults: document
output: Caddyfile
```

| `downstreams` | What an instance of this service may dial |
| --- | --- |
| `one` | One upstream, the same in every route through it. The default, and not written |
| `many` | One upstream per route through it, told apart the way `dispatch` says |

**How the routes are told apart** is `dispatch`, which is read only beside
`downstreams: many` and defaults to `name`:

| `dispatch` | What distinguishes one route from another |
| --- | --- |
| `name` | The `published` name of the port each route reaches. A reverse proxy picks its upstream by the name the request arrived at, so every downstream needs one — [rule 17](#validation). The default, and not written |
| `port` | The port of this instance each route arrived on. A relay listens once per route and sends what arrives there onward, so a published name downstream means nothing and is not asked for |

The two are different machines, not two spellings. A proxy has one listening
port and many names behind it; a relay has one port per next hop and no names
at all. Which one a service is decides both what rhumb requires of it and what
its template is handed: a `downstream` carries the name the route arrived at
and the port it arrived on, and a template reads whichever of the two its
program dispatches on.

`many` relaxes [rule 8](#one-upstream-per-instance) for the instance as a
whole, and `dispatch: port` puts it back one level down:
[rule 22](#validation) holds one successor per port, because a port listens
for one next hop and two routes disagreeing about it would render two
endpoints on one number going to different places.

`many` is the only thing that relaxes
[rule 8](#one-upstream-per-instance), so a service that has not asked for it
behaves exactly as before. What an instance of such a service is handed is
[`downstreams`](#the-render-context), the resolved far end of every route
through it.

It is a declaration about shape, not about credentials. A proxy declares no
`upstream`, and the reasoning is the section above: it forwards, it does not
authenticate, so nothing a port hands to the people granted on it reaches the
proxy in front. A fan-out service needing a secret from each of its downstreams
would be a new key and is not one of these.

### A service's own secrets

`auth` describes the inbound side: what a principal needs to reach this
service. A service also has credentials of its own, belonging to the instance rather than
to anything reaching it — an administrative password, an upload password, a
TLS private key. They are independent of `auth`, and a service declares them by
name:

```yaml
# services/microbin/confgen.yaml

auth: none
self:
  auth_password: {}
  admin_password: {}
  upload_password: {}
```

Each name is one `<instance>/self/<name>` file, one per instance of the service,
generated by `secret sync`. MicroBin authenticates nobody in the inventory's
sense — nothing routes through it, no principal holds a grant on it — and still
holds three passwords, which is why the two are separate keys.

An empty declaration is one generated value in the shape the service's `secret`
block declares. Three keys change that, and no more:

| Key | What it makes the name |
| --- | --- |
| `kind`, `bytes` | The shape of this name's value, where it differs from the service's `secret` block: see [the shape of a secret](#the-shape-of-a-secret). `kind: opaque` means a value rhumb never generates — a private key, a certificate chain, a vendor's keyfile — reported as missing until someone writes it. |
| `set: true` | A family of values under one name, whose keys each instance declares. One file per key: `<instance>/self/<name>/<key>`. |
| `fields` | One credential made of several generated parts, each with its own shape. One file per field: `<instance>/self/<name>/<field>`, or `<instance>/self/<name>/<key>/<field>` when the name is also a set. |

```yaml
# services/tuic/confgen.yaml

self:
  account:
    set: true
    fields:
      uuid:     {kind: uuid}
      password: {kind: base64, bytes: 32}
  tls_key: {kind: opaque}
```

```text
tuic-sea01/self/account/main/uuid
tuic-sea01/self/account/main/password
tuic-sea01/self/account/backup/uuid
tuic-sea01/self/account/backup/password
tuic-sea01/self/tls_key
```

An instance says which of these it holds, and the keys of each set. Naming
a value on a port is already saying the instance has it, so the ordinary
case is writing nothing and letting the ports speak:

```yaml
  - id: ss-sea01
    service: ssserver
    ports:
      users:  {port: 38250, self: [psk.main, psk.backup]}
      relays: {port: 52146, self: [psk.main]}
```

Writing `self` is for the two cases the ports do not cover. A key no port
hands out — one the instance keeps to itself — is written with its name:

```yaml
    self:
      psk: [main, backup, internal]
```

And an instance holding fewer of its service's own secrets than the service
declares narrows by writing the ones it has. A paste bin on the home network
with no administrative interface should not be handed the two passwords
guarding one:

```yaml
  - id: bin-nas
    service: microbin
    ports:
      web: {port: 8080, self: [upload_password]}
    self:
      upload_password:
```

Unwritten means every name the service declares, which is the ordinary case;
written, it is the whole list, so `self: {}` means none of them.

**The tree stops there: a name, a key, a field.** Everything deeper is
structure, and structure is configuration. Which values a port hands out, in
what order, what each one is called, what it is for — those are facts a diff
should show and a reviewer should read, so they live in the node file and in
`values`, where version control keeps them. The secrets tree holds the leaves
alone, because that is what keeps one credential one file: readable with `cat`,
writable with `printf`, rotatable on its own, and computable by `sync`. A value
that genuinely has no shape rhumb can generate is `kind: opaque`, one file, not
a structure the tree has to learn.

**The manifest and the instance are the only places these are named.** The
manifest names the secrets and their shape; the instance names the keys of each
`set`. Together they are what makes the tree computable in both directions: a
path they imply with no file is generated, and a file under `self/` they do not
imply is reported orphaned like any other. Without them, the two are the same
fact on disk, and `sync` can only leave both alone.

**A value that has to be edited after it is generated is not a secret.** A
random administrative *password* is exactly what is wanted; a random
administrative *username* is a string you will replace by hand the first time
you see it, on every machine, forever. `kind: opaque` is the one exception,
and it is an exception about generation rather than about editing: the value
belongs in the tree, and nothing but a certificate authority or a vendor can
produce it. It is configuration, and belongs in the
service's `defaults.yaml` where a change to it is a diff someone can read. The
test is not whether a value is sensitive — a username is — but whether
generating it produces the value you want.

### A secret several people hold

A port says which of its instance's own secrets everything granted on it also
holds:

```yaml
    ports:
      users:  {port: 38250, self: [psk.main, psk.backup]}
      relays: {port: 52146, self: [psk.main]}
```

A port with no `self` hands out nothing beyond each principal's own secret,
which is the ordinary case. What the list means follows from `auth`, which is
the whole of the difference:

- With `auth: per-principal`, each principal's own secret and these arrive
  together. Shadowsocks 2022's server holds a PSK for the port, and each user's
  effective password is that PSK and their own, joined — no client can connect
  from its own secret alone.
- With `auth: none` there is no secret of their own, so these arrive alone: one
  upload password, known by whoever is granted the route.

**The list is ordered**, because the protocols that take more than one are
ordered: a Shadowsocks 2022 relay chain is a sequence, and rendering it in a
different order than the peer holds produces a configuration that authenticates
nothing. It is written in the node file rather than derived, so the order is a
line someone can read and a diff someone can review.

Naming the values per port, rather than marking one of them in the service
manifest, is what lets one program serve two ports on different credentials —
which is the case the manifest could not express, since a service's manifest
describes every instance of it at once and the difference is between two ports
of one. Two ports handing out the same value say so by naming it twice.

A port's list names `<name>.<key>` for a `set` name and `<name>` for the
others. It never names a field: a field is half a credential, and half a
credential is not a thing to hand over.

**Who holds one of these is who is granted the port** — which the model already
knows, so the blast radius of a rotation is something a view can name rather
than something to remember.

This list says who holds the value, and nothing else. It does not decide
whether the program dialling that port is given it: that is the dialling
service's own declaration, in
[`upstream`](#what-a-service-needs-from-its-upstream). The two coincide while
the person and the next hop are the same party, and a reverse proxy in front of
a web service is where they stop coinciding — the people granted there still
hold the upload password, and the proxy, which only forwards, is handed
nothing.

### Keeping the tree in step

`rhumb secret sync` compares the paths the inventory implies against the
files on disk. Two things imply a path: a `per-principal` service implies one per
(principal, port) grant, and a service's [`self` declarations](#a-services-own-secrets)
imply, per instance, one path per name — per key for a `set` name, per field
for a name with `fields`, and one per key and field for a name with both. A
`kind: opaque` name is never generated: it is reported as missing until someone
writes it. A name whose keys and fields are only partly on disk is completed: each is
a value of its own. The two files of a
[certificate](#a-self-signed-certificate) are not, and what is generated depends
on which is there. Missing paths are generated. Paths on disk
that the inventory no longer implies are **reported and never deleted**,
because sync cannot tell a rename from a removal, and the failure mode of
guessing wrong is silent: a new random value on one side and the old one still
on the other.

Renaming a node or an instance is therefore an explicit move,
`rhumb secret mv <old> <new>`, and sync says so when the number of new paths
and orphaned paths match. `mv` takes two paths relative to the secrets root,
a whole node or instance or a single secret, and moves every file under the
first to the second. It never replaces a file: each one is linked to its new
name first, which fails if that name exists, and the old names go only once
every file is in place. If removing the old files fails, correct the error and
retry the same move. Existing hard links to the same source file are reused.

Sync names what it is about to write before writing it, and asks — the values
are credentials, and a server has to be rendered again and deployed before
anything can connect with a new one. `--yes` is what a script passes.

Sync also reports which servers need re-rendering. **Adding a credential is a change
on the server side**, not only a bundle handed to its owner: every instance it
reaches must be rendered again and deployed before anything can connect with
it. Adding a device that names a credential already in use is not — it renders
a file and touches no server.

### Rotation

A secret file may have a sibling named `<name>.previous`. A service rendering an
account table emits both values as two accounts; a client renders only the
current one. That makes a rotation three ordered steps with no disconnection:

1. Write the new value, move the old one to `.previous`, render and deploy the
   server.
2. Render and deploy the clients.
3. Delete `.previous`, render and deploy the server again.

The overlap is a second working credential, so it is a debt and not a state.
`validate` reports a `.previous` file older than seven days as an error.

A service whose template cannot emit two accounts for one principal declares
`rotation: disruptive`, and rotating it says up front that the
connection will drop.

### What is not protected

The secrets tree is plaintext. Losing it loses the credentials themselves:
they are random values held nowhere else, so the recovery is a rotation of
everything, not a restore. Keeping a copy is outside what rhumb does.

## The render context

The inventory reaches templates as a structured context, and that context is the
contract between this page and every template. Changing its shape breaks every
template at once, so it is written down here and changes to it are breaking
changes.

`members` returns the same instance context each member would receive on its
own. Each element has `Name`, `Service`, `Instance`, `Upstream`, `Upstreams`,
`Downstreams`, `Published`, `PublishedNames`, `Dials`, `Links`, `Principals`
and `Self` (the member's own secrets).
```yaml
node:        the node this instance runs on: id, alias when its host declares
             one in hosts.yaml, and networks by name, each
             giving address and any declared subnet and gateway, and its
             container networks in order, each with name, subnet and
             gateway when written, and router with id and address when
             declared. The router id is local to the node and address is
             its fixed address on this container network
instance:    id, service, ports (each with its number — the transport is the
             model's, not a template's — the name it is published at, when it
             has one, and the self values it hands out, in the order written),
             bind — where it listens is listen "<port>" — network_of when written,
             the container networks it joins in its node's order —
             each with name, subnet, gateway when written and address when
             fixed — and the instance's own values. published maps port keys
             to entries with name and scopes, one per published name
upstream:    the next hop as Reach, or nil for a terminal instance. Use
             upstream "<route>" when the instance has multiple routes.
upstreams:   a Reach per route when one program serves several routes
downstreams: for an instance whose service declares downstreams: many, the hop
             that follows it in each route through it, resolved: address, port,
             the published name that route arrived at, and the port of this
             instance it arrived on, as entry and its number. Scopes gives
             the route's ingress scopes. Ordered by
             route name, so a rendered file does not change because a route
             was added above another. Absent for every other instance
principals:  for a port with auth: per-principal, the account name and secret of
             everything holding a grant on it, each with the person whose
             credential it is and which of theirs it is — empty for a
             principal belonging to nobody, such as an instance relaying
             through
grantees:    the same port's principals grouped by the person holding them:
             each person once, with every account name their credentials
             produce there, in the order the first of them appears. An
             account is per credential, because a credential is what is
             revocable; anything belonging to a person rather than to a
             credential — a home directory, an entry in a name map — is
             rendered per grantee. Principals belonging to nobody are absent
dial:        resolves a declared dependency by name as Reach
links:       the links the instance ends, each with its Peer as Reach
names:       for a network, DNS records with Name, Type, Value and Source:
             ports' published names at their entrance node, and hosts'
             names; for a container network of the rendering node, the names
             whose route enters on it at a fixed address. Read with
             names "<network>", in name order. flatnames "<network>" reads
             the engine-provided table with CNAMEs resolved to IP records
publishedNames: every name one of the instance's own ports is published at,
             where published alone gives the first. Read with
             publishedNames "<port>"
self:        the instance's own secrets, by name: a value, a map of fields, a
             map of keys, or a map of keys of maps of fields, as the service
             declares
target:      service and instance names
```

Each entry of `(instance).published` gives `Name` and `Scopes`, and each
scope there and in a downstream's `Scopes` gives `Name` and `Subnets`. A physical or container scope uses its declared subnet; a
node scope uses `127.0.0.0/8` and `::1/128`. The top-level scope has an empty
name and supplies no CIDRs. Physical scopes without a declared subnet also
supply no CIDRs. A published name with no entering route has an empty scope
list. For example, a downstream template can render the source matchers:

```gotemplate
{{ range .Scopes }}{{ range .Subnets }}remote_ip {{ . }} {{ end }}{{ end }}
```

A proxy template renders its source matchers from these scopes. Keys under a
port's `proxy` are the service's own: rhumb passes them to the template and
checks none of them. Repeated explicit selections of the same site and
destination share a forwarding rule with combined scopes.


Read the node's host alias with `(node).alias`. In an ordinary template,
use `{{ required (node).alias "node.alias" }}` if the alias is mandatory.
A `provides` expression that reads a missing alias fails during check.

Read a physical network's data with `index (node).networks "lan"`.
Each value has an `address`. The `subnet` and `gateway` keys are present
when declared in `networks.yaml`. Templates that used the value as an
address string now read its `.address` field.

A template can use the router of a named network to match client source
addresses:

```gotemplate
{{- range (node).containers }}
  {{- if eq .name "edge" }}
    {{- with .router }}{{ .address }}{{ end }}
  {{- end }}
{{- end }}
```

An expression in `deploy.yaml` is given this context with `mapping` added and
`principals`, `self` and `upstream` withheld — it starts a program and holds no
credential. See
[how a program is deployed](export.md#how-a-program-is-deployed-deployyaml).

An export instance's `instance` carries its `export` and, for one of a
device's [profiles](#a-device-with-several-profiles), its `profile`, beside
the values a profile or an override gives it. A service whose defaults apply
per `element` reaches those values unmerged, as `(instance).values`, and it
is for its template to lay them over `defaults`.

The context is structured rather than one deep-merged mapping so that a key
present at two levels cannot silently overwrite another, and so a template
failing can be told which level it was reading.

### Reach and Exit

`upstream`, `upstream "<route>"`, `upstreams`, `dial "<name>"` and a link's `Peer` use
`Reach`. Its `Instance` and `Port` identify the hop dialled, `Address` and
`Number` give its endpoint, and `Published` gives its public name when
available. Route and link edges expose that name when they use the
universal network. `Route`, `Service` and `Node` describe upstreams: the route,
and the service and the node of the instance it ends at. `Link`
names the link an edge rides.

`Account` and `Secret` are the caller's credential. Where the caller holds
no account, as on a port that authenticates nobody, `Account` is empty and
reading `Secret` fails the render rather than writing an empty password.
`Instance` is the instance's local name, as in `target`; `Exit.Instance`
is the full ID. Asking for an
undeclared dial is a render error. A link peer viewed from the receiving
end supplies the caller's instance and account, plus its authored values
when the receiving service declares `link.to.values`.

`Shared`, `Values` and `Certificate` carry what the caller
[declares it needs](#what-a-service-needs-from-its-upstream). `Exit` is
present when the credential endpoint differs from the hop dialled. Its
`Instance`, `Port`, `Number` and `Published` identify that endpoint.
Templates can use `with (upstream).Exit` to read it when present.

## Validation

`rhumb check` reports load problems followed by these rules. A top-level
inventory file, one beside `nodes/`, that will not parse is reported alone:
every rule reads those tables, so what the broken one leaves out would only
reappear as errors of their own. Every command that loads the root refuses it, naming the
file. A node file that will not parse is set aside instead, and the rest is
checked.
`rhumb dns`, `rhumb reservations`, `rhumb migrate`, `rhumb export` and
`rhumb secret sync` refuse a root these checks reject, naming the first
problem. Secret directory checks run only with `rhumb check`. `rhumb
deploy build` reads an export, not the root, and checks only that.

1. Node identifiers are unique. Instance identifiers are unique, including
   derived ones, and a local instance name contains neither `/` nor `:`.
   `universal`, when set, names a declared network.
2. Every `instance.service` names a service. Every export a service holds
   declares a template, since one that renders nothing writes nothing. An
   instance's `self` names only the service's
   own `set` names, and a name the service declares `set` has its keys listed
   there. A port's `self` names `<name>.<key>` for a `set` name and `<name>`
   for every other, never a field and never a `kind: certificate` name, and
   every name and key it uses exists.
3. An `export`, on a node or on a user, is one of the ways
   offered by the services its granted routes enter, or is `none`. The same
   name under two of those services is not a conflict: the device takes each
   service's own. The error lists the services it reaches. A device reaching
   none is not consulted.
4. Every hop names an existing instance and an existing port on it. A
   portless origin needs a listening hop after it, and users cannot be
   granted a route owned by an origin.
5. No port is named `self`.
6. Every route named in an `access` list exists; every user named by an `owner`
   exists; a device's `credential` is one its owner declares, and the error
   lists the ones they do. A credential's `access` names only routes its owner
   holds, and the error lists those. `devices: none` is not written beside a
   node file owned by that person.
7. An instance authored on a client node overrides a derived one: its identifier
   matches an instance the user's access derives, so a misspelled route name
   cannot leave an override that nothing reads, and it sets only `bind`,
   `ports` and `values`.
8. A non-terminal hop has the same successor in every route through it, unless
   its service declares `downstreams: many`. The error names rule-based routing
   as the reason this is not allowed yet, and distinguishes it from fan-out so a
   reader knows which of the two they have written.
9. No route names one instance twice.
10. Every edge resolves an address: the two ends are on one node, or the
    downstream has an address on a network the upstream reaches.
11. A route in an `access` list has an entry the granted user's devices can
    reach, on a port not bound to loopback only.
12. The granted routes of a user who keeps a credential no device of theirs
    names enter on the `universal` network or a network in the credential's
    `reaches`. Every named network exists in `networks.yaml`, and only a
    credential no device names declares `reaches`.
13. Account names rendered for one port are distinct. On a service naming
    accounts by person, this is what two of one person's credentials on the
    same port fail.
14. Two instances on one node do not bind the same address, port and protocol,
    or a wildcard and a specific address of the same IP family on that port and
    protocol. Explicit IPs are normalized before comparison; empty binds keep
    their existing service-default semantics, and no cross-family dual-stack
    socket behavior is inferred. One without a bind also holds the addresses its
    callers dial it at.
    A container with a network of its own binds in its own network namespace,
    so what it holds on the node is the host mapping derived for it, and a
    port published on no host address holds nothing. A port its service's
    `deploy.yaml` publishes as `both` takes the number on TCP and on UDP, here
    and in rules 18 and 43.
15. Every secret the inventory implies exists, and every file in the secrets
    tree is implied by it. Both directions are reported; neither is fixed here.
16. No `.previous` file is older than seven days.
17. Every port a `downstreams: many` instance dispatching by `name` reaches
    declares `published`.
    Without it the proxy has nothing to tell one downstream from another, and
    the error names the instance and the route.
18. Two ports declaring the same primary `published` name (the first entry)
    are on one node, neither is
    fronted by a `downstreams: many` instance dispatching by `name`, and they
    differ in number or transport. The error names both. A relay dispatching
    by `port` matches no name, so it fronts nothing in this sense.
19. A target declaring `upstream: shared`, without `optional: true` on that
    declaration, reaches a port whose `self` list hands something out. The
    declaration is the consumer's, so nothing about the port it dials makes
    it true, and a port handing out none renders an empty list into a
    credential built half from it — a file that looks complete and
    authenticates nothing. `optional` is how a service configured both ways
    on different machines says the hop may hand over nothing.
20. A device with `profiles` has an owner and writes no `export` of its own.
    Each profile's name holds no slash or space, since it ends a file name;
    its `access` names only routes the device's credential opens. A profile
    that runs a program names an existing service and may set bind and ports.
    A carried profile can narrow its export to an offered form other than
    `none`.
21. A route ends at a hop that uses its own identity. A final hop that
    passes its caller's identity needs a successor for that identity.
22. Two routes entering the same port of an instance that dispatches by
    `port` have the same successor. A port listens for one next hop, and
    `downstreams: many` lifting rule 8 for the instance does not lift it for
    the port.
23. An instance's `runtime`, after it takes its node's, is `host`, `docker`
    or `podman`. The error lists the three.
24. A `host` instance's `deploy` holds only `dir`, an absolute path: where its
    bundle installs it; `account`, one of the node's `accounts`: whom it runs as; `start`, `restart` and `stop_timeout`, how it is kept
    running; and `schedule`, when it runs. That of a device profile holds the same, beside `runs` only. A host
    process starts no container, so any other key starts nothing. Any other instance writing `deploy` names a
    service with a `container` section.
25. No `deploy` mapping writes a port mapping or a secret. Both are derived or
    live in the rendered configuration, and a second spelling of either is a
    second truth. The error names the key.
26. An instance's `principal`, when written, names a user whose `default`
    credential opens every route the instance enters, and the instance's
    service declares an `upstream` value that consumes the credential. The
    credential is the one the instance carries, so a person holding the route
    under a different credential, or keeping none called `default`, does not
    satisfy this. The errors name the instance, principal and, for a missing
    grant, route.
27. Each network's `subnet`, when written, is a CIDR prefix, and its `gateway`
    an address inside it. Every interface and container address on that network falls inside the prefix;
    endpoint references and literals are not another ownership declaration.
28. On one network, no IP is owned by two address declarations and no MAC
    by two owners: a host interface, a device interface or a container. Multiple IPs on one interface share its MAC.
    A MAC is six colon-separated octets; explicit DHCP reservations require
    a MAC and at most one IPv4 per MAC/network.
29. Host and device addresses, endpoints and reaches name declared
    networks. Node bindings and local interface/address references must
    exist; one host binds at most one node.
30. On one network, and on one node's container network, a DNS name has one
    CNAME, or at most one A and one AAAA record. Identical records requested
    by different published ports merge; repeating a name within one port is
    an error. On physical networks, computed host, device and container names,
    published names and optional aliases form a same-network graph with
    explicit external endpoint terminals: no missing internal targets, cycles
    or chains beyond 8 CNAME hops. Conflicts name both sources. Container
    tables contain only published records derived from fixed container IPs;
    host and device names and aliases do not enter them.
    The separate global restriction of rule 18 still applies to primary published
    names. See [names on a network](#names-on-a-network).
31. Every `dials` value names an existing instance and an existing port on
    it, not the dialling instance itself, on the dialling instance's own node, and
    the two ends resolve an address as rule 10 requires of an edge.
32. A container with a network of its own binds `0.0.0.0` or writes no bind. An
    instance's `network_of` is `node`, on a container that names no container
    network. A program on its node's network that binds an address binds one its
    callers on that node dial, and not loopback when another node dials it. Every
    network in its `containers` is one its node lists. A host process names
    none. A node names each container network exactly once; each has a subnet that is
    a CIDR prefix and overlaps no other container network of the node's.
    Host-interface subnets are not compared: the interface may belong to that
    same bridge. A gateway, when written, is inside the container subnet.
    An address fixed on a container network is inside its subnet, is not its
    gateway, and is held by one runtime process. Members of the same declared
    process share its claim. Address equality normalizes IP spellings, and each
    runtime owner participates once per node, container network and address.
    A container network's optional `router` names an instance on the same node
    which joins the network and holds a fixed address on it.
33. Each of a route's primary and additional scopes names a network, a node, or a container network of its
    entry's node, and no container network, network or node shares a name
    with another; its entry has an address on that network, runs on that
    node or joins that container network; every credential opening a route
    scoped to a non-universal network reaches it; and no credential opens a
    route whose primary scope is a container network.
34. Every route a set names exists, and every `@<set>` in an access list names
    a set.
35. Every dial a service declares resolves, for each instance of it that does
    not write it, to exactly one instance in the innermost scope they share on its node.
36. A node's id is its file's name without `.yaml`, and every account in a
    node's `accounts` has a uid, and no negative `gid`.
37. A link's `from` names an existing authored instance, and its `to` an
    existing authored instance and port. The two run on different nodes, and
    their services declare `link.from` and `link.to` respectively.
38. A link resolves an address as rule 10 requires of an edge, with `from`
    dialling `to`.
39. No route's hop names a port that a link's `to` names. Several links may
    share one `to` port.
40. An instance ends at most one link whose other end runs on a given node.
41. An edge riding a link resolves at the far end: the link's instance there
    reaches `To` by the same-node rules.
42. An instance's `process` names one of its node's `processes`; every process
    names a service that renders, has at least one member, and does not
    share a name with an instance on its node.
43. A process's members share a runtime, a `network_of`, a bind and container networks, including
    the same fixed addresses or runtime allocation on each network, and the
    same `networks`. IP spellings
    are normalized for equality. Their port names and their numbers on each
    protocol are distinct. None writes `deploy`, which is of the whole program
    and goes on the process.
44. A node's `platform` is a GOOS/GOARCH pair of names the Go toolchain knows,
    its `service_manager` is `launchd` or `systemd` and runs on that platform,
    its `download` is `build` or `install` when specified, and an entry of its
    `dirs` is an absolute path, or for `commands` one below `~/`.

45. A service with a `container` section accepts these instance `deploy` keys:
    `start`, `restart`, `stop_timeout`, `schedule`, `image`, `dir`, `container_name`, `hostname`, `account`,
    `dns`, `logging`, and `volumes`.
    Logging at the node, service default or instance level requires a nonempty
    string `driver`, optional `options` with non-null scalar values and no unknown keys.
46. A service declares at least one file to render.
47. `naming.yaml`'s domain is a DNS name, and its zones and interface keys
    DNS labels; `device_zone` and `container_zone` are among `zones`, and
    each container on a network has an id that is a DNS label. A named host or device has
    an alias that is a DNS label, a zone in `zones`, a `primary` among its
    interfaces and only interface keys `interfaces` declares; without an
    alias it writes no zone or primary. Hosts and devices share no key.
    Node IDs, host keys and device keys match `match`, and a node's
    directory is the group its ID names.
48. A node's `uplinks` name declared networks, each with its own network
    device. An instance writing `networks` runs in a container on at least
    one container network, and names one network its node has an uplink for,
    which declares a subnet and a gateway and overlaps none of its container
    networks. No port of it is published beyond
    loopback, and no published name enters at it. Its `ip` is an IPv4 address
    other than the gateway, and its `mac` one device's hardware address.

49. `limits` are written for a program that rhumb's deployment starts: a process
    member leaves them to its process, a device profile writes them only beside
    `runs`, and a containerised instance with a finite one, its service's
    included, names a service with a `container` section that does not write its
    own compose file.
50. Two programs on one node are not installed in one directory, as far as the
    files say: a `deploy.dir` or a default holding an expression is not
    compared, nor is a program that nothing gives a directory, which a container
    and a process under systemd have to have. A service that is written
    differently for some platforms runs, as a process, only on a node that
    writes its `platform`. Each port has the `protocol` its service's
    `deploy.yaml` gives it, unless that is `both`, and is named there when the
    service gives any port a transport and its compose file is not its own.
51. What an instance's `deploy`, or that of a device profile that `runs` a program,
    says of when it runs goes together with what its service's `deploy.yaml` says: a
    `schedule` with no `restart`, no `hooks` of a host program and no `setup` of a
    generated container, and beside an own compose file a `schedule` and the `run`
    it runs. What the service manager of the node cannot keep is refused when the
    bundle is built.
52. A target declaring `upstream: certificate` reaches an instance that holds one
    certificate, where the connection ends. With `optional: true` it may hold
    none, never several.
53. A [self-signed certificate](#a-self-signed-certificate) in the secrets tree is
    PEM text, belongs to the key beside it, and is made for every name its
    instance is reached at; it may be made for more. Reported here and by `secret sync`, fixed by neither:
    clients that pin a certificate have to learn of a new one.

Rules 37 to 41 are explained in [links.md](links.md#validation).

## Boundaries

- **Rule-based routing.** A route through a proxy declares one successor
  for that route. Static fan-out can give each route a different successor.
  See [one upstream per instance](#one-upstream-per-instance).
- **Published aliases and path prefixes.** A port can declare multiple
  hostnames in `published`. The first is the primary name that
  `downstreams` exposes for name dispatch and that host bundles use for
  self-signed TLS certificates. The remaining names enter the DNS table.
  Templates can read the full list with `publishedNames "<port>"`. The
  inventory has no route entry keyed by a hostname and path prefix, such
  as `example.com/api`.
- **Network preference.** For a direct connection between nodes, the
  shared `networks` order determines the first reachable address. Per-edge
  network preferences are outside the model. See
  [choosing an address](#choosing-an-address).
- **Credentials and network reachability.** Each derived Access records
  which principal has credentials for a port and what grants them.
  [Credential access lists](#a-credential-may-open-fewer-routes) can narrow
  a person's access. Validation checks the modelled routes and credentials.
  Firewall policy and reachability from callers outside the inventory are
  outside that check.
- **Deployment.** Export renders files, and the bundle builder prepares
  host or Compose bundles and their control scripts. The operator runs
  those scripts on the destination. Remote transfer and service restarts
  are outside export and bundle build. See
  [how a program is deployed](export.md#how-a-program-is-deployed-deployyaml).
- **Grouping programs and containers.** A [process](#processes) can group
  instances that render as one program. Containers can share an explicit
  [container network](#container-networks) and dial by instance name.
  Each generated Compose project defines one service. Multi-service
  projects, pods and cross-service startup ordering are outside the model.
- **Virtual networks.** A tunnel endpoint can be modelled as a service
  instance, and its address space can be declared as a network.
  Provisioning the tunnel and drawing the network as a separate topology
  object are outside the model.

## Node artifacts

A node can declare an optional `artifacts` mapping, including on a device
with no services. Each key selects a manifest under `artifacts/<name>/`.
The optional `exports` mapping binds relative output paths to existing
user exports, as described below. The binding also accepts a `values` mapping. Keep ordered selections
as explicit YAML mappings in the order needed. Use string keys.

```yaml
artifacts:
  tools:
    values:
      enabled:
        second: {}
        first: {}
```

See [node artifact export](export.md#node-artifact-export) and the laptop
in `examples/conf`. These bindings do not create service instances.
