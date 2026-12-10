# Attack Surface

_This is an evolving document, describing currently known attack surface, a few mitigations, and several open questions. This is a work in progress. We document our current understanding with the intent of improving both our understanding and our security posture over time._

WireGuard for Windows consists of four components: a kernel driver, and three separate interacting userspace parts.

### WireGuardNT

WireGuardNT is a kernel driver. It exposes:

  - A miniport driver to the ndis stack, meaning any process on the system that can access the network stack in a reasonable way can send and receive packets, hitting those related ndis handlers.
  - A UDP port parsing WireGuard packets.
  - There are also various ndis OID calls, accessible to certain users, which hit further code.
  - A PNP and Close notifier added to the NDIS device file.
  - IOCTLs are added to the NDIS device file, and those IOCTLs are restricted to `O:SYD:P(A;;FA;;;SY)(A;;FA;;;BA)S:(ML;;NWNRNX;;;HI)`. The IOCTL allows userspace to get and set configuration, adapter state, and read log messages from a ring buffer.

### Tunnel Service

The tunnel service is a userspace service running as Local System, responsible for creating WireGuardNT adapters and configuring them. It exposes:

  - A global mutex is used for WireGuardNT interface creation, with the same DACL as the pipe, but first CreatePrivateNamespace is called with a "Local System" SID.
  - After some initial setup, it uses `AdjustTokenPrivileges` to remove all privileges, except for `SeLoadDriverPrivilege`, so that it can remove the interface when shutting down. This latter point is rather unfortunate, as `SeLoadDriverPrivilege` can be used for all sorts of interesting escalation. Future work includes forking an additional process or the like so that we can drop this from the main tunnel process.

### Manager Service

The manager service is a userspace service running as Local System, responsible for starting and stopping tunnel services, and ensuring a UI program with certain handles is available to Administrators. It exposes:

  - Extensive IPC using unnamed pipes, inherited by the UI process.
  - A readable `CreateFileMapping` handle to a binary ringlog shared by all services, inherited by the UI process.
  - It listens for service changes in tunnel services according to the string prefix "DEEPSKASKADTunnel$".
  - It manages DPAPI-encrypted configuration files in `%ProgramFiles%\DEEPS KASKAD\Data`, which is created with `O:SYG:SYD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)`, and makes some effort to enforce good configuration filenames.
  - The actual DPAPI-encrypted configuration files are created with `O:SYG:SYD:PAI(A;;FA;;;SY)(A;;SD;;;BA)`.
  - It uses `WTSEnumerateSessions` and `WTSSESSION_NOTIFICATION` to walk through each available session. It then uses `WTSQueryUserToken` to get the token belonging to each session and then determines whether or not it is an administrator token. To determine that, it calls `CheckTokenMembership(CreateWellKnownSid(WinBuiltinAdministratorsSid))` on a duplicated impersonation token, as well as and calling `GetTokenInformation(TokenElevation)` on it. If either of these are false, then it fetched the linked token using `GetTokenInformation(TokenLinkedToken)` and queries the same. Only then does it spawn the UI process with the user's own filtered (Medium integrity) token, passing it three unnamed pipe handles for IPC and the log mapping handle, as described above, plus an explicit administrator flag over the IPC channel. The elevated token itself is never inherited by the UI.
  - In the event that the administrator has set `HKLM\Software\DEEPS KASKAD\LimitedOperatorUI` to 1, sessions are started for users that are a member of group S-1-5-32-556 (determined sing `CheckTokenMembership(CreateWellKnownSid(WinBuiltinNetworkConfigurationOperatorsSid))` on it and its linked token), with a more limited IPC interface, in which these non-admin users are denied private keys and tunnel editing rights. (This means users can potentially DoS the IPC server by draining notifications too slowly, or exhausting memory of the manager by spawning too many watcher go routines, or by sending garbage data that Go's `gob` decoder isn't expecting.)

### UI

The UI is a process running for each user who is in the Administrators group (per the above), running with the user's own filtered (Medium integrity) token. The manager service decides administrator access at launch and passes it as an explicit flag over the inherited IPC channel; the old elevated linked token is no longer inherited. Dropping High integrity means the interface can be killed from Task Manager like any user program and talks to the shell without UIPI friction, at the cost of losing the elevation barrier against same-user process injection: a malicious process of the same user can now drive the UI and through it ask the manager for privileged tunnel operations.

The UI hides to the notification icon instead of exiting; the icon is the only way back to the window. Because the first icon registration can lose a race with the shell at logon, the UI retries the registration until the shell accepts it, and refuses to hide the window while no icon exists (it minimises to the taskbar instead). A watchdog exits the process when the main window is gone for too long; the service restarts a fresh UI after such an exit.
  - It uses `AdjustTokenPrivileges` to remove all privileges.
  - It renders highlighted config files to a msftedit.dll control, which typically is capable of all sorts of OLE and RTF nastiness that we make some attempt to avoid.

### Elevation helper

At first launch the UI calls `elevate.ShellExecute` to start `/installmanagerservice` elevated. The fast path avoids a UAC prompt on managed machines that already permit it: the process must be EV-signed, its token must be elevatable, `ConsentPromptBehaviorAdmin` must be `5` ("prompt for consent for non-Windows binaries"), and the elevation CLSID `{3E5FC7F9-9A51-4367-9063-A120244FBEC7}` must be listed under `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\UAC\COMAutoApprovalList`. Only then does it temporarily replace `FullDllName` in its own `LDR_DATA_TABLE_ENTRY` with the path to `explorer.exe` and request the standard COM elevation moniker; the original value is restored immediately afterwards. This only helps a user who is already an administrator — it does not elevate a standard user.

The technique relies on undocumented process internals and registry state, so a Windows update can turn it into a plain fallback. Any failed check or failed COM call falls back to `ShellExecuteW` with `runas`, which shows the normal UAC prompt; the user declining it is treated as an ordinary cancellation. The elevated helper installs the manager service, which runs as Local System, and the requesting process exits. The manager then starts the UI with the elevated user token as described above.

### Updates

The client has no automatic update mechanism. Installers are built and published by GitHub Actions.
