package main

import (
	"strings"
	"testing"
)

func TestProjectEpicRunName(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--epic-id", "default-688"}, "Yolo Epic: 688"},
		{[]string{"--epic-id", "default-001", "--epic-number", "99"}, "Yolo Epic: 001"},
		{[]string{"--epic-id", "default-12a"}, "Yolo Epic: default-12a"},
		{[]string{"--epic-id", "TEAM-8", "--epic-number", "77"}, "Yolo Epic: 77"},
		{[]string{"--epic-id", "TEAM-8"}, "Yolo Epic: TEAM-8"},
		{[]string{"--epic-id", "default-689", "--run-name", "  Explicit name  "}, "Explicit name"},
	} {
		f := flags("project start")
		f.String("run-name", "", "")
		f.String("epic-id", "", "")
		f.String("epic-number", "", "")
		if err := f.Parse(test.args); err != nil {
			t.Fatal(err)
		}
		name, err := readProjectRunName(f)
		if err != nil {
			t.Fatal(test.args, err)
		}
		got, _, err := name.resolve("Yolo", "yolo")
		if err != nil || got != test.want {
			t.Errorf("%v: got %q, %v; want %q", test.args, got, err, test.want)
		}
	}
	explicit := projectRunName{explicit: "Explicit name", epicID: "default-688"}
	if run, epic, err := explicit.resolve("Multiline\nproject title", "yolo"); err != nil || run != explicit.explicit || epic != "yolo Epic: 688" {
		t.Fatalf("explicit name lost: %q, %q, %v", run, epic, err)
	}
	explicit.epicID = strings.Repeat("a", 4096)
	if run, epic, err := explicit.resolve("Yolo", "yolo"); err != nil || run != explicit.explicit || epic != "Yolo Epic: "+explicit.epicID {
		t.Fatal("explicit Run name did not preserve the full epic ID for chat names", err)
	}
	for _, args := range [][]string{{"--epic-number", "8"}, {"--run-name", " "}, {"--epic-id", ""}} {
		f := flags("project start")
		f.String("run-name", "", "")
		f.String("epic-id", "", "")
		f.String("epic-number", "", "")
		if err := f.Parse(args); err != nil {
			t.Fatal(err)
		}
		if _, err := readProjectRunName(f); err == nil {
			t.Errorf("accepted invalid options %v", args)
		}
	}
}
