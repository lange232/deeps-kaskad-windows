# Development helpers

## winshot

Captures the visible window of a process on the Windows test VM.

```sh
tools/winshot.sh wails-prototype screenshot.png
tools/winshot.sh wails-prototype screenshot.png --launch 'C:\Users\user\Desktop\deeps-kaskad.exe'
```

How it works: `winshot.ps1` runs in the interactive desktop session through a
scheduled task, finds the largest visible top-level window that belongs to the
process, raises it, waits for a redraw and copies that screen region to a PNG.
The window is located with `EnumWindows` because `MainWindowHandle` is zero for
WebView2 hosts.

The task runs hidden (`-WindowStyle Hidden`), so its own console never steals
the foreground. Output goes to the path given on the command line; the script
also writes a log next to the image while it runs.

Environment overrides: `WINVM_HOST`, `WINVM_USER`, `WINVM_KEY` (defaults follow
`docs/test-vm.md`).

Requirements: the process must be visible on the desktop of the logged-in
session; a window in session 0 (service) cannot be captured.

## vm-run

Copies a local EXE to the test VM, launches it on the interactive desktop
through a scheduled task, captures its window with `winshot.sh` and removes
the task, the process and the copied file afterwards.

```sh
tools/vm-run.sh .deps/deeps-kaskad-test.exe check.png
tools/vm-run.sh check.png --launch-only 'C:\Program Files\DEEPS KASKAD\deeps-kaskad-test.exe' --process deeps-kaskad
```

The file runs from a fresh temporary directory. A build that loads
companion DLLs from its own folder (`wintun.dll` and friends) will not
start there: copy it next to those DLLs first and use `--launch-only`
with that path. Pass a copy, never the installed executable itself.

## vm-logs

Pulls the client logs off the test VM into a local directory: the
interface run logs from `%LOCALAPPDATA%\DEEPS KASKAD\Logs` (plus leftovers
in the old `%LOCALAPPDATA%` root) and, on request, the Kernel-PnP events
for a recent interval.

```sh
tools/vm-logs.sh /tmp/kaskad-logs --pnp-minutes 10
tools/vm-logs.sh /tmp/kaskad-logs --max-logs 100
```

Nothing is changed on the VM; the remote archive is removed afterwards.
