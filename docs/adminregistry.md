# Registry Keys for Admins

These are advanced configuration knobs that admins can set to do unusual things
that are not recommended. There is no UI to enable these, and no such thing is
planned. These registry keys may also be removed at some point in the future.
These settings are specific to DEEPS KASKAD and are not inherited from the
legacy AmneziaWG registry key.

#### `HKLM\Software\DEEPS KASKAD\LimitedOperatorUI`

When this key is set to `DWORD(1)`, the UI will be launched on desktops of
users belonging to the Network Configuration Operators builtin group
(S-1-5-32-556), with the following limitations for members of that group:

  - Configurations are stripped of all public, private, and pre-shared keys;
  - Adding, removing, editing, importing, or exporting configurations is forbidden; and
  - Quitting the manager is forbidden.

However, basic functionality such as starting and stopping tunnels remains intact.

```
> reg add "HKLM\Software\DEEPS KASKAD" /v LimitedOperatorUI /t REG_DWORD /d 1 /f
```

#### `HKLM\Software\DEEPS KASKAD\DangerousScriptExecution`

When this key is set to `DWORD(1)`, the tunnel service will execute the commands
specified in the `PreUp`, `PostUp`, `PreDown`, and `PostDown` options of a
tunnel configuration. Note that this execution is done as the Local System user,
which runs with the highest permissions on the operating system, and is therefore
a real target of malware. Therefore, you should enable this option only with the
utmost trepidation. For compatibility with existing scripts, the tunnel name
remains available as the `AMNEZIAWG_TUNNEL_NAME` environment variable rather
than `%i`.

```
> reg add "HKLM\Software\DEEPS KASKAD" /v DangerousScriptExecution /t REG_DWORD /d 1 /f
```
