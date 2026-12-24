package schedule

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestScheduleHasNoRhumbDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, out)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if strings.HasPrefix(dep, "github.com/d0u9/rhumb/") && dep != "github.com/d0u9/rhumb/internal/schedule" {
			t.Errorf("schedule imports %s", dep)
		}
	}
}

func of(t *testing.T, text string) (*Schedule, error) {
	t.Helper()
	var deploy map[string]any
	if err := yaml.Unmarshal([]byte(text), &deploy); err != nil {
		t.Fatal(err)
	}
	return Of(deploy)
}

func TestTimes(t *testing.T) {
	for _, tc := range []struct {
		written, says string
		want          []Time
	}{
		{"{every: 15m}", "every 15m", []Time{{EveryHour, 0}, {EveryHour, 15}, {EveryHour, 30}, {EveryHour, 45}}},
		{"{every: 1h, weekdays: [thu, mon]}", "every 1h on thu, mon", []Time{{EveryHour, 0}}},
		{"{every: 8h}", "every 8h", []Time{{0, 0}, {8, 0}, {16, 0}}},
		{"{every: 480m}", "every 480m", []Time{{0, 0}, {8, 0}, {16, 0}}},
		{"{at: 15:00}", "at 15:00", []Time{{15, 0}}},
		{"{at: [\"15:30\", \"03:05\"], monthdays: [1, 31]}", "at 15:30, 03:05 on day 1, 31 of the month", []Time{{3, 5}, {15, 30}}},
	} {
		s, err := of(t, "schedule: "+tc.written)
		if err != nil {
			t.Errorf("%s: %v", tc.written, err)
			continue
		}
		if got := s.Times(); !reflect.DeepEqual(got, tc.want) || s.String() != tc.says {
			t.Errorf("%s: %s %v", tc.written, s, got)
		}
	}
	s, err := of(t, "schedule: {every: 45m}")
	if got := s.Times(); err != nil || len(got) != 32 || got[1] != (Time{0, 45}) || got[2] != (Time{1, 30}) {
		t.Errorf("every 45m: %v, %v", got, err)
	}
	if s, _ := of(t, "schedule: {every: 1m}"); len(s.Times()) != 60 {
		t.Errorf("every 1m: %v", s.Times())
	}
	if s, _ := of(t, "schedule: {every: 1h, weekdays: [thu, sun]}"); !reflect.DeepEqual(s.Days(), []int{0, 4}) {
		t.Errorf("days: %v", s.Days())
	}
	// 24 times that are not one in each hour.
	var at []string
	for h := range 23 {
		at = append(at, `"`+string(rune('0'+h/10))+string(rune('0'+h%10))+`:00"`)
	}
	if s, err := of(t, "schedule: {at: ["+strings.Join(at, ", ")+`, "22:30"]}`); err != nil || len(s.Times()) != 24 {
		t.Errorf("24 uneven times: %v", err)
	}
}

func TestOf_Refusals(t *testing.T) {
	for written, want := range map[string]string{
		"daily":                        "schedule: write its fields",
		"":                             "schedule: write its fields",
		"{}":                           "schedule: write every",
		"{cron: x}":                    "field cron not found",
		"{every: 7m}":                  "does not divide a day",
		"{every: 30s}":                 "whole minutes",
		"{every: 0m}":                  "whole minutes",
		"{every: 24h}":                 "a day or more",
		"{every: 15}":                  "whole minutes",
		"{at: 3:00}":                   "HH:MM",
		"{at: \"24:00\"}":              "HH:MM",
		"{at: []}":                     "schedule: write every",
		"{at: [\"03:00\", \"03:00\"]}": "listed twice",
		"{every: 1h, at: \"03:00\"}":   "exclude each other",
		"{every: 1h, weekdays: [mon], monthdays: [1]}": "exclude each other",
		"{every: 1h, weekdays: [Mon]}":                 `"Mon" is not one of sun, mon`,
		"{every: 1h, weekdays: [mon, mon]}":            "listed twice",
		"{every: 1h, weekdays: }":                      "schedule.weekdays is empty",
		"{at: }":                                       "schedule.at is empty",
		"{every: 1h, weekdays: []}":                    "is empty",
		"{every: 1h, monthdays: [0]}":                  "from 1 to 31",
		"{every: 1h, monthdays: [32]}":                 "from 1 to 31",
		"{every: 1h, monthdays: [2, 2]}":               "listed twice",
		"{every: 1h, catch_up: often}":                 "schedule: yaml",
	} {
		if _, err := of(t, "schedule: "+written); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", written, err, want)
		}
	}
	if s, err := Of(nil); s != nil || err != nil || s.Check() != nil {
		t.Errorf("no schedule: %v, %v", s, err)
	}
}
