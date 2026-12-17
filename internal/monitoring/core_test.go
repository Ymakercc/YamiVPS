package monitoring

import (
	"strings"
	"testing"
	"time"
)

func TestRejectedSamplesKeepBaseline(t *testing.T) {
	now := time.Unix(1, 0)
	line := "YV1 " + strings.Repeat("a", 36) + " 100 90 1000 500 800 200 300 600 11 Linux 6"
	a, prev, err := Parse(line, Counters{}, now)
	if err != nil || a.CPU != -1 || a.Down != -1 {
		t.Fatal(err)
	}
	for _, bad := range []string{line + "\x00", line + "\xff", strings.Repeat("x", SampleLimit+1), strings.Replace(line, "100 90", "100 200", 1)} {
		if _, next, err := Parse(bad, prev, now.Add(time.Second)); err != ErrFormat || prev != next {
			t.Fatal("baseline changed")
		}
	}
}
