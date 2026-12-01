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
