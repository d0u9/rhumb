// Package schedule owns when a program runs that does not keep running: the
// times as written, and what is wrong with them. It says what is meant, in the
// machine's local time, never how a platform writes it.
package schedule

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Key is the key a schedule is written under, in a service's deploy.yaml and in
// an instance's deploy.
const Key = "schedule"

const day = 24 * time.Hour

// Weekdays are the names of the days, in the order of time.Weekday.
var Weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Schedule is when a program runs: at the times of the day that Every or At
// say, on every day unless Weekdays or Monthdays choose some.
type Schedule struct {
	// Every is the interval between runs, counted from midnight, so that it
	// means the same times whenever the machine or the schedule started.
	Every string `yaml:"every,omitempty"`
	// At is the times themselves, as HH:MM.
	At Times `yaml:"at,omitempty"`
	// Weekdays holds some of Weekdays, and Monthdays days from 1 to 31, of
	// which a month skips those it does not have.
	Weekdays  []string `yaml:"weekdays,omitempty,flow"`
	Monthdays []int    `yaml:"monthdays,omitempty,flow"`
	// CatchUp runs the program once as soon as it can when a time passed
	// while the machine was off or the schedule was stopped.
	CatchUp bool `yaml:"catch_up,omitempty"`
}

// Times is a list of times of the day. One may be written alone.
type Times []string

func (t *Times) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*t = Times{n.Value}
		return nil
	}
	return n.Decode((*[]string)(t))
}

// UnmarshalYAML refuses a key with nothing after it, which would read as one
// that is not written: days left empty would be every day.
func (s *Schedule) UnmarshalYAML(decode func(any) error) error {
	type fields Schedule
	if err := decode((*fields)(s)); err != nil {
		return err
	}
	var keys map[string]yaml.Node
	if err := decode(&keys); err != nil {
		return err
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if n := keys[key]; n.Tag == "!!null" {
			return fmt.Errorf("%s.%s is empty; write its value, or leave it out", Key, key)
		}
	}
	return nil
}

var errForm = errors.New(`schedule: write its fields, such as every: 15m or at: "03:00"`)

// Of is the schedule among the keys of a written mapping, checked, or nil when
// none is written.
func Of(written map[string]any) (*Schedule, error) {
	value, set := written[Key]
	if !set {
		return nil, nil
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, errForm
	}
	data, err := yaml.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", Key, err)
	}
	var s Schedule
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("%s: %w", Key, err)
	}
	return &s, s.Check()
}

// Check returns why the schedule is wrong, or nil. No schedule is right.
func (s *Schedule) Check() error {
	if s == nil {
		return nil
	}
	if _, err := s.minutes(); err != nil {
		return fmt.Errorf("%s: %w", Key, err)
	}
	if err := s.checkDays(); err != nil {
		return fmt.Errorf("%s: %w", Key, err)
	}
	return nil
}

func (s *Schedule) checkDays() error {
	if s.Weekdays != nil && s.Monthdays != nil {
		return errors.New("weekdays and monthdays exclude each other: platforms do not agree whether a day has to be in both or in either")
	}
	if s.Weekdays != nil && len(s.Weekdays) == 0 || s.Monthdays != nil && len(s.Monthdays) == 0 {
		return errors.New("a list of days is empty; leave it out for every day")
	}
	for i, name := range s.Weekdays {
		if !slices.Contains(Weekdays, name) {
			return fmt.Errorf("weekdays: %q is not one of %s", name, strings.Join(Weekdays, ", "))
		}
		if slices.Contains(s.Weekdays[:i], name) {
			return fmt.Errorf("weekdays: %s is listed twice", name)
		}
	}
	for i, n := range s.Monthdays {
		if n < 1 || n > 31 {
			return fmt.Errorf("monthdays: %d is not a day from 1 to 31", n)
		}
		if slices.Contains(s.Monthdays[:i], n) {
			return fmt.Errorf("monthdays: %d is listed twice", n)
		}
	}
	return nil
}

// minutes is the minutes of the day it runs at, in order.
func (s *Schedule) minutes() ([]int, error) {
	switch {
	case s.Every != "" && s.At != nil:
		return nil, errors.New("every and at exclude each other")
	case s.Every != "":
		every, err := parseEvery(s.Every)
		if err != nil {
			return nil, fmt.Errorf("every: %w", err)
		}
		var out []int
		for at := time.Duration(0); at < day; at += every {
			out = append(out, int(at/time.Minute))
		}
		return out, nil
	case len(s.At) == 0:
		return nil, errors.New(`write every, such as 15m, or at, such as "03:00"`)
	}
	var out []int
	for _, text := range s.At {
		at, err := parseTime(text)
		if err != nil {
			return nil, fmt.Errorf("at: %w", err)
		}
		if slices.Contains(out, at) {
			return nil, fmt.Errorf("at: %s is listed twice", text)
		}
		out = append(out, at)
	}
	slices.Sort(out)
	return out, nil
}

func parseEvery(text string) (time.Duration, error) {
	d, err := time.ParseDuration(text)
	if err != nil || d < time.Minute || d%time.Minute != 0 {
		return 0, fmt.Errorf("%q is not a duration of whole minutes, such as 15m or 2h", text)
	}
	if d >= day {
		return 0, fmt.Errorf("%q is a day or more; write at, with weekdays or monthdays", text)
	}
	if day%d != 0 {
		return 0, fmt.Errorf("%q does not divide a day into equal parts, so the last one would be shorter; 15m, 30m, 1h and 6h do", text)
	}
	return d, nil
}

func parseTime(text string) (int, error) {
	at, err := time.Parse("15:04", text)
	if err != nil || len(text) != len("15:04") {
		return 0, fmt.Errorf("%q is not a time from 00:00 to 23:59, written HH:MM", text)
	}
	return at.Hour()*60 + at.Minute(), nil
}

// CheckContainer returns why a container cannot run as s says, or nil, from what
// its service names: compose, its own compose file, and the scripts run and
// setup. A nil s is no schedule.
func (s *Schedule) CheckContainer(compose, run, setup string) error {
	switch {
	case s == nil && run != "":
		return errors.New("run is what a schedule runs, and there is no schedule")
	case s == nil:
		return nil
	case compose != "" && run == "":
		return errors.New("the service writes its own compose file and has a schedule, so run has to name the script to run at its times")
	case compose == "" && setup != "":
		return errors.New("setup and schedule exclude each other: setup runs once the container is up, and one with a schedule is up only at its times")
	}
	return nil
}

// Time is a time of the day it runs at.
type Time struct {
	// Hour is EveryHour for the same minute of each hour.
	Hour, Minute int
}

// EveryHour is the Hour of a Time that comes in each hour of the day.
const EveryHour = -1

// Times is the times of the day it runs at, in order, those that every hour has
// written once. A schedule that Check refuses has none.
func (s *Schedule) Times() []Time {
	minutes, err := s.minutes()
	if err != nil {
		return nil
	}
	perHour := len(minutes) / 24
	hourly := perHour > 0 && len(minutes)%24 == 0
	for i, m := range minutes {
		hourly = hourly && m == i/perHour*60+minutes[i%perHour]
	}
	var out []Time
	if hourly {
		for _, m := range minutes[:perHour] {
			out = append(out, Time{Hour: EveryHour, Minute: m})
		}
		return out
	}
	for _, m := range minutes {
		out = append(out, Time{Hour: m / 60, Minute: m % 60})
	}
	return out
}

// Days is Weekdays as numbers, in order from Sunday, which is 0.
func (s *Schedule) Days() []int {
	var out []int
	for i, name := range Weekdays {
		if slices.Contains(s.Weekdays, name) {
			out = append(out, i)
		}
	}
	return out
}

// String says when it runs, for a person.
func (s *Schedule) String() string {
	text := "every " + s.Every
	if s.Every == "" {
		text = "at " + strings.Join(s.At, ", ")
	}
	if len(s.Weekdays) > 0 {
		text += " on " + strings.Join(s.Weekdays, ", ")
	}
	if len(s.Monthdays) > 0 {
		var days []string
		for _, n := range s.Monthdays {
			days = append(days, strconv.Itoa(n))
		}
		text += " on day " + strings.Join(days, ", ") + " of the month"
	}
	return text
}
