package limits

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestLimitsHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/limits" {
			t.Errorf("limits depends on %s", dep)
		}
	}
}

func decode(t *testing.T, text string) *Limits {
	t.Helper()
	var l Limits
	if err := yaml.Unmarshal([]byte(text), &l); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return &l
}

func TestDecode(t *testing.T) {
	got := decode(t, "{memory: 2g, swap: 0, cpus: 1.5, pids: unlimited, open_files: 4096}")
	want := &Limits{Memory: &Limit{Max: 2 << 30, Written: "2g"}, Swap: &Limit{Written: "0"}, CPUs: &Limit{Max: 1500, Written: "1.5"}, PIDs: &Limit{Written: Unlimited}, OpenFiles: &Limit{Max: 4096, Written: "4096"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if keys := got.Finite(); !reflect.DeepEqual(keys, []string{"memory", "swap", "cpus", "open_files"}) {
		t.Fatalf("finite = %v", keys)
	}
}

func TestDecodeRefuses(t *testing.T) {
	for text, want := range map[string]string{
		"{memory: 512}":                 "limits.memory",
		"{memory: 0}":                   "limits.memory",
		"{memory: 0g}":                  "limits.memory",
		"{memory: 1.5g}":                "limits.memory",
		"{memory: 1G}":                  "limits.memory",
		"{memory: 99999999999t}":        "limits.memory",
		"{memory: }":                    "limits.memory: must be a value",
		"{memory: [1g]}":                "limits.memory: must be a value",
		"{swap: -1}":                    "limits.swap",
		"{cpus: 0}":                     "limits.cpus",
		"{cpus: 0.0001}":                "limits.cpus",
		"{cpus: 1e3}":                   "limits.cpus",
		"{pids: 0}":                     "limits.pids",
		"{pids: +5}":                    "limits.pids",
		"{pids: 1.5}":                   "limits.pids",
		"{open_files: unlimited}":       "limits.open_files: every system has a highest number of its own",
		"{open_files: 0}":               `"0" is not a whole number above 0`,
		"{limits: {memory: 1g}}":        "unknown limits",
		"{memory: 1g, memory: 2g}":      "already defined",
		"[memory]":                      "must be a mapping",
		"{memory: 1g, zeta: 1, eta: 2}": "unknown eta, zeta",
	} {
		var l Limits
		if err := yaml.Unmarshal([]byte(text), &l); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", text, err, want)
		}
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	for _, text := range []string{
		"memory: 1536m\nswap: 0\ncpus: 0.25\npids: 512\nopen_files: 4096\n",
		"memory: 1g\ncpus: 2\n",
		"memory: unlimited\nswap: 3k\ncpus: 0.005\n",
	} {
		out, err := yaml.Marshal(decode(t, text))
		if err != nil || string(out) != text {
			t.Errorf("got %q, %v; want %q", out, err, text)
		}
	}
}

func TestOver(t *testing.T) {
	base := decode(t, "{memory: 1g, pids: 512}")
	own := decode(t, "{memory: 2g, swap: 0, pids: unlimited}")
	got := own.Over(base)
	if want := decode(t, "{memory: 2g, swap: 0, pids: unlimited}"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	var none *Limits
	if got := none.Over(base); !reflect.DeepEqual(got, base) || got.Memory == base.Memory {
		t.Fatalf("defaults not copied: %+v", got)
	}
	if none.Over(nil) != nil || none.Over(&Limits{}) != nil || none.Finite() != nil {
		t.Fatal("nothing declared must stay nothing")
	}
}
