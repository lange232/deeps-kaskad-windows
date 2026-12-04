package ivpnsplit

import (
	"encoding/binary"
	"slices"
	"testing"
)

func TestProcessSeedIncludesExistingDescendants(t *testing.T) {
	root := `\??\C:\App.exe`
	processes := []runningProcess{
		{pid: 12, parent: 11, created: 4, image: `\??\C:\Worker.exe`},
		{pid: 11, parent: 10, created: 3, image: `\??\C:\Helper.exe`},
		{pid: 9, parent: 10, created: 1, image: `\??\C:\OldChild.exe`},
		{pid: 10, parent: 1, created: 2, image: `\??\c:\app.EXE`},
		{pid: 13, parent: 1, created: 5, image: `\??\C:\Helper.exe`},
	}
	var pairs []uint32
	for seed := processSeed(processes, []string{root}); len(seed) != 0; seed = seed[4:] {
		pairs = append(pairs, binary.LittleEndian.Uint32(seed))
	}
	if want := []uint32{10, 1, 11, 10, 12, 11}; !slices.Equal(pairs, want) {
		t.Fatalf("seed PID/PPID pairs = %v, want %v", pairs, want)
	}
}
