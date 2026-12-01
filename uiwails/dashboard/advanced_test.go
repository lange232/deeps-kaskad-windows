package dashboard

import (
	"slices"
	"testing"
)

func TestFormatBytes(t *testing.T) {
	cases := map[uint64]string{
		0:                      "0 B",
		1023:                   "1023 B",
		1024:                   "1.0 KiB",
		1536:                   "1.5 KiB",
		1024 * 1024:            "1.0 MiB",
		3 * 1024 * 1024 * 1024: "3.0 GiB",
	}
	for value, want := range cases {
		if got := FormatBytes(value); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", value, got, want)
		}
	}
}

func TestTailLog(t *testing.T) {
	lines := []LogLine{{Time: "a"}, {Time: "b"}, {Time: "c"}}
	if got := TailLog(lines, 2); len(got) != 2 || got[0].Time != "b" || got[1].Time != "c" {
		t.Fatalf("TailLog = %+v", got)
	}
	if got := TailLog(lines, 10); !slices.Equal(got, lines) {
		t.Fatalf("TailLog = %+v, want all", got)
	}
	got := TailLog(lines, 1)
	got[0].Time = "changed"
	if lines[2].Time != "c" {
		t.Fatal("TailLog must not alias the input")
	}
}
