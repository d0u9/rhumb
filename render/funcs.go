package render

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"maps"
	"reflect"
	"regexp"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/ntlm"
)

// pureFuncs are the template functions that read nothing of the target
// being rendered.
var pureFuncs = map[string]any{
	"merge":      mergeFunc,
	"omit":       omitFunc,
	"pick":       pickFunc,
	"has":        hasFunc,
	"append":     appendFunc,
	"slice":      sliceFunc,
	"dict":       dictFunc,
	"toYAML":     toYAMLFunc,
	"toJSON":     toJSONFunc,
	"fromYAML":   fromYAMLFunc,
	"required":   requiredFunc,
	"regexMatch": regexMatchFunc,
	"b64":        b64Func,
	"join":       joinFunc,
	// The NT hash of a password, so an account file for a protocol
	// that proves knowledge of it can be rendered without putting a
	// plaintext credential in a deployed file.
	"nthash": ntlm.NTHash,
	// The bcrypt hash of a password, for a program that checks one
	// without holding it.
	"bcrypt": bcryptFunc,
	// A file only its passphrase opens, so credentials can be deployed to a
	// machine that cannot read them.
	"ageEncrypt": ageEncryptFunc,
	// How a client that trusts no authority knows a server's certificate.
	"certFingerprint":  certFingerprintFunc,
	"certPublicKeyPin": certPublicKeyPinFunc,
	"replace":          func(s, old, new string) string { return strings.ReplaceAll(s, old, new) },
}

// funcs builds the template.FuncMap: the function set
// docs/export.md#the-template-language names, pureFuncs and the functions
// closing over defaults and the render context in's other fields carry.
func funcs(defaults map[string]any, in Input) map[string]any {
	nameRecords := func(network string) ([]Name, error) {
		if in.NamesError != nil {
			return nil, in.NamesError
		}
		return in.Names[network], nil
	}
	out := map[string]any{
		"secret":   secretFunc(in.Self),
		"defaults": func() map[string]any { return defaults },
		"node":     func() (map[string]any, error) { return in.Node, in.NodeError },
		"instance": func() map[string]any { return in.Instance },
		"item": func() (map[string]any, error) {
			if in.Item == nil {
				return nil, errors.New("item is available only in a file with each")
			}
			return in.Item, nil
		},
		"upstream": func(route ...string) (*Reach, error) {
			return selectUpstream(in.Upstream, in.Upstreams, route)
		},
		"upstreams": func() []Reach { return in.Upstreams },
		"principals": func(port string) []Principal {
			return in.Principals[port]
		},
		"grantees": func(port string) []Grantee {
			return grantees(in.Principals[port])
		},
		"downstreams": func() []Downstream { return in.Downstreams },
		"links":       func() []Link { return in.Links },
		"members":     func() []Member { return in.Members },
		"link": func(name string) (Link, error) {
			for _, l := range in.Links {
				if l.Name == name {
					return l, nil
				}
			}
			return Link{}, fmt.Errorf("link %q: the instance ends no such link", name)
		},
		"published": func(port string) string { return in.Published[port] },
		"publishedNames": func(port string) []string {
			return in.PublishedNames[port]
		},
		"mapping": func(port string) Mapping { return in.Mapping[port] },
		"listen": func(port string) ([]string, error) {
			addresses, ok := in.Listen[port]
			if !ok {
				return nil, fmt.Errorf("listen %q: the instance has no such port", port)
			}
			return addresses, nil
		},
		"dial": func(name string) (Reach, error) {
			d, ok := in.Dials[name]
			if !ok {
				return Reach{}, fmt.Errorf("dial %q: the instance declares no such dial", name)
			}
			return d, nil
		},
		"names": nameRecords,
		"flatnames": func(network string) ([]Name, error) {
			if in.NamesError != nil {
				return nil, in.NamesError
			}
			if err := in.FlatNamesError[network]; err != nil {
				return nil, err
			}
			return in.FlatNames[network], nil
		},
		"target": func() map[string]string {
			return map[string]string{
				"service":  in.Target.Service,
				"instance": in.Target.Instance,
			}
		},
	}
	maps.Copy(out, pureFuncs)
	return out
}

// mergeFunc implements merge: the first argument wins, each later one losing
// to every earlier one. Nested maps merge key by key; a list loses wholesale
// to an earlier list rather than being merged into it — see
// docs/export.md#the-template-language.
func mergeFunc(args ...any) (map[string]any, error) {
	acc := map[string]any{}
	for i := len(args) - 1; i >= 0; i-- {
		m, ok := args[i].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("merge: argument %d is not a map, got %T", i, args[i])
		}
		acc = mergeInto(m, acc)
	}
	return acc, nil
}

// mergeInto merges src under dst, dst winning: a key present in both, with
// both values maps, merges recursively; otherwise dst's value stands.
func mergeInto(dst, src map[string]any) map[string]any {
	result := make(map[string]any, len(src)+len(dst))
	maps.Copy(result, src)
	for k, v := range dst {
		if existing, ok := result[k]; ok {
			if vMap, ok1 := v.(map[string]any); ok1 {
				if exMap, ok2 := existing.(map[string]any); ok2 {
					result[k] = mergeInto(vMap, exMap)
					continue
				}
			}
		}
		result[k] = v
	}
	return result
}

func omitFunc(m map[string]any, keys ...string) map[string]any {
	drop := make(map[string]bool, len(keys))
	for _, k := range keys {
		drop[k] = true
	}
	result := make(map[string]any, len(m))
	for k, v := range m {
		if !drop[k] {
			result[k] = v
		}
	}
	return result
}

func pickFunc(m map[string]any, keys ...string) map[string]any {
	result := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, ok := m[k]; ok {
			result[k] = v
		}
	}
	return result
}

// hasFunc reports whether a map has a key, or a list holds a value.
func hasFunc(collection any, item any) bool {
	switch c := collection.(type) {
	case map[string]any:
		key, ok := item.(string)
		if !ok {
			return false
		}
		_, exists := c[key]
		return exists
	case []any:
		for _, v := range c {
			if reflect.DeepEqual(v, item) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// appendFunc returns list with items added, without modifying list.
func appendFunc(list []any, items ...any) []any {
	result := make([]any, 0, len(list)+len(items))
	result = append(result, list...)
	result = append(result, items...)
	return result
}

func sliceFunc(items ...any) []any {
	return append([]any{}, items...)
}

// dictFunc builds a map from alternating key, value arguments. Keys must be
// strings.
func dictFunc(pairs ...any) (map[string]any, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("dict: odd number of arguments (%d)", len(pairs))
	}
	result := make(map[string]any, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		key, ok := pairs[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict: key %d is not a string, got %T", i/2, pairs[i])
		}
		result[key] = pairs[i+1]
	}
	return result, nil
}

func toYAMLFunc(v any) (string, error) {
	out, err := yaml.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("toYAML: %w", err)
	}
	return string(out), nil
}

// maxIncludeDepth is how deep include calls may nest. text/template bounds
// a template action's own recursion, but include executes a define afresh
// from a function, so a define including itself would otherwise exhaust the
// stack instead of failing.
const maxIncludeDepth = 1000

// includeFunc is include: a define executed with arg, its output returned
// as a value rather than written, so a template can pass it on — to fromYAML,
// for a define that builds data.
func includeFunc(t *template.Template) func(string, any) (string, error) {
	depth := 0
	return func(name string, arg any) (string, error) {
		if depth >= maxIncludeDepth {
			return "", fmt.Errorf("include %q: nested more than %d deep", name, maxIncludeDepth)
		}
		depth++
		defer func() { depth-- }()
		var b strings.Builder
		if err := t.ExecuteTemplate(&b, name, arg); err != nil {
			return "", err
		}
		return b.String(), nil
	}
}

// fromYAMLFunc implements fromYAML: the value YAML text holds, decoded as
// every other value of the render context is, so an integer is an int that
// eq and printf "%d" take. It is how data built in a define comes back from
// include.
func fromYAMLFunc(s string) (any, error) {
	var v any
	if err := yaml.Unmarshal([]byte(s), &v); err != nil {
		return nil, fmt.Errorf("fromYAML: %w", err)
	}
	return v, nil
}

func toJSONFunc(v any) (string, error) {
	out, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("toJSON: %w", err)
	}
	return string(out), nil
}

// requiredFunc returns value unchanged unless it is nil or the zero value of
// a string, map or slice, in which case it errors naming what was missing.
func requiredFunc(value any, name string) (any, error) {
	if value == nil {
		return nil, fmt.Errorf("required: %s is missing", name)
	}
	switch v := reflect.ValueOf(value); v.Kind() {
	case reflect.String:
		if v.Len() == 0 {
			return nil, fmt.Errorf("required: %s is missing", name)
		}
	case reflect.Map, reflect.Slice:
		if v.Len() == 0 {
			return nil, fmt.Errorf("required: %s is missing", name)
		}
	}
	return value, nil
}

// regexMatchFunc reports whether s matches pattern in full. An invalid
// pattern is an error, never false, so a typo in a check cannot pass every
// value.
func regexMatchFunc(pattern, s string) (bool, error) {
	re, err := regexp.Compile(`^(?:` + pattern + `)$`)
	if err != nil {
		return false, fmt.Errorf("regexMatch: pattern %q: %w", pattern, err)
	}
	return re.MatchString(s), nil
}

// secretFunc returns one of the instance's own secrets — a TLS key, an
// administrative password, one PSK of several — from the render context's
// self datasource. Further arguments narrow it: a key for a `set` name, a
// field for a name with fields, both for a name with both. Given fewer
// arguments than the name has levels, it returns the map of what is under
// it, so a template can range over a set. A name or key matching nothing is
// an error naming it, rather than an empty value that fails further down.
// See docs/export.md#the-template-language.
func secretFunc(self map[string]any) func(name string, more ...string) (any, error) {
	return func(name string, more ...string) (any, error) {
		at, ok := self[name]
		if !ok {
			return nil, fmt.Errorf("secret: no own secret named %q", name)
		}
		walked := []string{name}
		for _, segment := range more {
			m, ok := at.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("secret: %s is one value and takes no %q", strings.Join(walked, "."), segment)
			}
			at, ok = m[segment]
			if !ok {
				return nil, fmt.Errorf("secret: %s has nothing named %q", strings.Join(walked, "."), segment)
			}
			walked = append(walked, segment)
		}
		return at, nil
	}
}

// joinFunc concatenates values with a separator, which is how the protocols
// that take more than one credential take them: a Shadowsocks 2022 password
// is the server's PSK and the user's own, joined by a colon, and a relay
// chain is longer still.
func joinFunc(sep string, values any) (string, error) {
	switch v := values.(type) {
	case []string:
		return strings.Join(v, sep), nil
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return "", fmt.Errorf("join: want strings, got %T", item)
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, sep), nil
	case string:
		return v, nil
	case nil:
		return "", nil
	}
	return "", fmt.Errorf("join: want a list of strings, got %T", values)
}

// b64Func encodes a string the way a share URI carries credentials:
// base64url without padding, which is what SIP002's `ss://` userinfo is and
// what every client that reads one expects. Standard base64 with padding
// would need percent-escaping in a URL, and the unpadded URL alphabet needs
// neither.
func b64Func(value any) (string, error) {
	s, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("b64: want a string, got %T", value)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(s)), nil
}

// grantees groups a port's principals by the person holding them, in the
// order that person's first credential appears, so a rendered file does not
// reorder because a credential was added.
func grantees(principals []Principal) []Grantee {
	var out []Grantee
	at := map[string]int{}
	for _, p := range principals {
		if p.User == "" {
			continue
		}
		i, ok := at[p.User]
		if !ok {
			at[p.User] = len(out)
			out = append(out, Grantee{User: p.User, Accounts: []string{p.Name}})
			continue
		}
		out[i].Accounts = append(out[i].Accounts, p.Name)
	}
	return out
}

func selectUpstream(upstream *Reach, upstreams []Reach, route []string) (*Reach, error) {
	switch len(route) {
	case 0:
		if upstream == nil && len(upstreams) > 1 {
			routes := make([]string, len(upstreams))
			for i, reach := range upstreams {
				routes[i] = reach.Route
			}
			return nil, fmt.Errorf("this program takes one upstream, and it is given %d routes (%s): narrow the profile's access, or the export's routes, to one", len(routes), strings.Join(routes, ", "))
		}
		return upstream, nil
	case 1:
		if i := slices.IndexFunc(upstreams, func(reach Reach) bool { return reach.Route == route[0] }); i >= 0 {
			return &upstreams[i], nil
		}
		if upstream != nil && upstream.Route == route[0] {
			return upstream, nil
		}
		return nil, fmt.Errorf("upstream: route %q is not available", route[0])
	default:
		return nil, errors.New("upstream takes at most one route name")
	}
}
