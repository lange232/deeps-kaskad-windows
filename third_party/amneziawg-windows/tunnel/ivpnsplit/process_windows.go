//go:build windows

package ivpnsplit

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const processImageBufferSize = 32768

// seedProcesses registers already running selected applications and their
// descendants. The driver monitors new processes before the snapshot is taken.
func (s *Session) seedProcesses(images []string) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return fmt.Errorf("create process snapshot: %s", describeWinError(err))
	}
	defer windows.CloseHandle(snapshot)

	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil
		}
		return fmt.Errorf("read process snapshot: %s", describeWinError(err))
	}

	buf := make([]uint16, processImageBufferSize)
	var processes []runningProcess
	for {
		if entry.ProcessID != 0 {
			process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
			if err == nil {
				// Keep the object referenced until the seed is submitted.
				defer windows.CloseHandle(process)
				var created, exited, kernel, user windows.Filetime
				if windows.GetProcessTimes(process, &created, &exited, &kernel, &user) == nil {
					processes = append(processes, runningProcess{
						pid:     entry.ProcessID,
						parent:  entry.ParentProcessID,
						created: uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime),
						image:   processImagePath(process, buf),
					})
				}
			}
		}

		err := windows.Process32Next(snapshot, &entry)
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return fmt.Errorf("read process snapshot: %s", describeWinError(err))
		}
	}
	seed := processSeed(processes, images)
	if len(seed) == 0 {
		return nil // the driver rejects an empty seed
	}
	return s.command("seed running processes", ioctlSeedProcesses, seed)
}

func processImagePath(process windows.Handle, buf []uint16) string {
	size := uint32(len(buf))
	const processNameWin32 = 0
	if err := windows.QueryFullProcessImageName(process, processNameWin32, &buf[0], &size); err != nil {
		return ""
	}
	if size == 0 || size >= uint32(len(buf)) {
		return ""
	}
	image, err := normalizeImagePath(windows.UTF16ToString(buf[:size]))
	if err != nil {
		return ""
	}
	return image
}
