//go:build windows

package ivpnsplit

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const processImageBufferSize = 32768

// seedProcesses returns DWORD PID/PPID pairs for already running processes
// whose image path matches one of images. images must be normalized.
//
// The driver rejects an empty buffer, so the caller must skip the seed
// command when no process matches.
func seedProcesses(images []string) ([]byte, error) {
	if len(images) == 0 {
		return nil, nil
	}
	wanted := make(map[string]struct{}, len(images))
	for _, image := range images {
		wanted[strings.ToLower(image)] = struct{}{}
	}

	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("create process snapshot: %s", describeWinError(err))
	}
	defer windows.CloseHandle(snapshot)

	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil, nil
		}
		return nil, fmt.Errorf("read process snapshot: %s", describeWinError(err))
	}

	buf := make([]uint16, processImageBufferSize)
	var seed []byte
	for {
		if entry.ProcessID != 0 {
			if image, ok := processImagePath(entry.ProcessID, buf); ok {
				if _, match := wanted[strings.ToLower(image)]; match {
					var pair [8]byte
					binary.LittleEndian.PutUint32(pair[0:4], entry.ProcessID)
					binary.LittleEndian.PutUint32(pair[4:8], entry.ParentProcessID)
					seed = append(seed, pair[:]...)
				}
			}
		}

		err := windows.Process32Next(snapshot, &entry)
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read process snapshot: %s", describeWinError(err))
		}
	}
	return seed, nil
}

func processImagePath(pid uint32, buf []uint16) (string, bool) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(process)

	size := uint32(len(buf))
	const processNameWin32 = 0
	if err := windows.QueryFullProcessImageName(process, processNameWin32, &buf[0], &size); err != nil {
		return "", false
	}
	if size == 0 || size >= uint32(len(buf)) {
		return "", false
	}
	image, err := normalizeImagePath(windows.UTF16ToString(buf[:size]))
	if err != nil {
		return "", false
	}
	return image, true
}
