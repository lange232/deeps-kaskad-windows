# Enterprise Usage

AmneziaWG for Windows has been designed from the ground-up to make full use of standard Windows service, ACL, and CLI capabilities, making AmneziaWG deployable in enterprise scenarios or as part of Active Directory domains.

### Installation

Download the DEEPS KASKAD x64 MSI from [GitHub Releases](https://github.com/lange232/deeps-kaskad-windows/releases). It can be deployed using standard Windows Installer tools.

### Tunnel Service versus Manager Service and UI

The "manager service" is responsible for displaying a UI on select users' desktops (in the system tray), and responding to requests from the UI to do things like add, remove, start, or stop tunnels. The "tunnel service" is a separate Windows service for each tunnel. These two services may be used together, or separately, as described below. The various commands below will log errors and status to standard error, or, if standard error does not exist, to standard output.

### Tunnel Service

A tunnel service may be installed or uninstalled using the commands:

```text
> deeps-kaskad.exe /installtunnelservice C:\path\to\some\myconfname.conf
> deeps-kaskad.exe /uninstalltunnelservice myconfname
```

This creates a service called `DEEPSKASKADTunnel$myconfname`, which can be controlled using standard Windows service management utilites, such as `services.msc` or [`sc`](https://docs.microsoft.com/en-us/windows-server/administration/windows-commands/sc-query).

If the configuration filename ends in `.conf`, it is interpreted as a normal [`awg-quick(8)`](https://github.com/amnezia-vpn/amneziawg-tools/blob/master/src/man/wg-quick.8) configuration file. If it ends in `.conf.dpapi`, it is considered to be that same configuration file, but encrypted using [`CryptProtectData(bytes, "myconfname")`](https://docs.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata).

The tunnel service uses the DEEPS KASKAD pipe namespace; the stock `awg` utility does not target that namespace.

The `PreUp`, `PostUp`, `PreDown`, and `PostDown` configuration options may be specified to run custom commands at various points in the lifetime of a tunnel service, but only if the correct registry key is set. [See `adminregistry.md` for information.](adminregistry.md)

### Manager Service

The manager service may be installed or uninstalled using the commands:

```text
> deeps-kaskad.exe /installmanagerservice
> deeps-kaskad.exe /uninstallmanagerservice
```

This creates a service called `DEEPSKASKADManager`, which can be controlled using standard Windows service management utilites, such as `services.msc` or [`sc`](https://docs.microsoft.com/en-us/windows-server/administration/windows-commands/sc-query).

When executing `deeps-kaskad.exe` with no arguments, the command first attempts to show the UI if the manager service is already running; otherwise it starts the manager service, waits for it to create a UI in the system tray, and then shows the main manager window. Therefore, `deeps-kaskad.exe /installmanagerservice` is suitable for silent installation, whereas `deeps-kaskad.exe` alone is suitable for interactive startup.

The manager service monitors `%ProgramFiles%\DEEPS KASKAD\Data\Configurations\` for the addition of new `.conf` files. Upon seeing one, it encrypts the file to a `.conf.dpapi` file, makes it unreadable to users other than Local System, confers the administrator only the ability to remove it, and then deletes the original unencrypted file. (Configurations can always be _exported_ later using the export feature of the UI.) Using this, configurations can programmatically be added to the secure store of the manager service simply by copying them into that directory.

The UI is started in the system tray of all builtin Administrators when the manager service is running. A limited UI may also be started in the system tray of all builtin Network Configuration Operators, if the correct registry key is set. [See `adminregistry.md` for information.](adminregistry.md)

### Diagnostic Logs

The manager and all tunnel services produce diagnostic logs in a shared ringbuffer-based log. This is shown in the UI, and also can be dumped to standard out using the command:

```text
> deeps-kaskad.exe /dumplog > C:\path\to\diagnostic\log.txt
```

Alternatively, the log can be tailed continuously, for passing it to logging services:

```text
> deeps-kaskad.exe /dumplog /tail | log-ingest
```

Or it can be monitored in PowerShell by piping to `select`:

```text
PS> deeps-kaskad.exe /dumplog /tail | select
```
