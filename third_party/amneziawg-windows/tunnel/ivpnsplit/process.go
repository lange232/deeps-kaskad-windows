package ivpnsplit

import (
	"encoding/binary"
	"sort"
	"strings"
)

type runningProcess struct {
	pid, parent uint32
	created     uint64
	image       string
}

func processSeed(processes []runningProcess, images []string) []byte {
	wanted := make(map[string]bool, len(images))
	for _, image := range images {
		wanted[strings.ToLower(image)] = true
	}
	sort.Slice(processes, func(i, j int) bool {
		return processes[i].created < processes[j].created
	})
	selected := make(map[uint32]uint64)
	var seed []byte
	for _, process := range processes {
		parentTime, parentSelected := selected[process.parent]
		// Toolhelp may report a parent PID which now belongs to a newer
		// process. Treat it as a parent only if it predates the child.
		inherited := parentSelected && parentTime < process.created
		if !inherited && !wanted[strings.ToLower(process.image)] {
			continue
		}
		selected[process.pid] = process.created
		seed = binary.LittleEndian.AppendUint32(seed, process.pid)
		seed = binary.LittleEndian.AppendUint32(seed, process.parent)
	}
	return seed
}
