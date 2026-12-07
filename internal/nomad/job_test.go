package nomad

import (
	"strings"
	"testing"
)

func TestParseBareAndWrapped(t *testing.T) {
	for name, in := range map[string]string{
		"wrapped (job run -output, job inspect)": `{"Job": {"ID": "web", "TaskGroups": [{"Name": "g"}]}}`,
		"bare":                                   `{"ID": "web", "TaskGroups": [{"Name": "g"}]}`,
	} {
		j, err := Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if j.Name != "web" || j.Type != "service" || len(j.TaskGroups) != 1 {
			t.Errorf("%s: name %q type %q (name defaults to the ID, type to service)", name, j.Name, j.Type)
		}
	}
}

func TestParseRefusesWithAReason(t *testing.T) {
	for in, want := range map[string]string{
		`job "web" { group "g" {} }`:    "nomad job run -output",
		`{"Foo": 1}`:                    "no job ID",
		`{"ID": "web"}`:                 "no task group",
		`{"ID": "web", "TaskGroups": [`: "reading the job",
	} {
		_, err := Parse(strings.NewReader(in))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want an error saying %q", in, err, want)
		}
	}
}

func TestSecondsRoundsUp(t *testing.T) {
	for ns, want := range map[int64]int{0: 0, 1: 1, 1_000_000_000: 1, 1_500_000_000: 2, 10_000_000_000: 10} {
		if got := Seconds(ns); got != want {
			t.Errorf("%d ns: %d, want %d", ns, got, want)
		}
	}
}
