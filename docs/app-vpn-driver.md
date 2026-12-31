# Selected apps through VPN

> **Update.** The "only selected applications" mode now uses the signed
> IVPN split-tunnel driver (`installer/app-route-driver`), so it no longer
> needs Windows test signing or the test certificate. The MSI includes the
> unmodified driver source tree from IVPN `v3.15.15` at the revision listed in
> [`NOTICE.txt`](../installer/app-route-driver/NOTICE.txt).

The manager blocks selected executable paths before starting the tunnel. The
tunnel adds interface-scoped permits while running. After a tunnel service
failure, the manager retains the blocks until an explicit disconnect or until
the application policy is turned off for the stopped profile. This is scoped to
the running manager; it is not a boot-time firewall policy. The IVPN driver also
tracks descendant processes, but the manager's fallback rules match selected
executable paths, not process ancestry. The Windows system resolver still runs
on the regular network.

### Known limitation: private IPv4 destinations

The unmodified IVPN 3.15.15 driver treats loopback, link-local, RFC1918
(`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), multicast and broadcast IPv4
destinations as local (`WFP/Callouts.cpp`, `LocalAddress`). Its IPv4 TCP
connect-redirect is skipped for such destinations when the socket source is not
the configured tunnel address. Its authorization callout still grants tracked
processes a hard permit on every interface, and descendant processes inherit
that tracking inside the driver without user-mode process events. Our
user-mode WFP rules cannot override the driver's maximum-priority hard permit.

As a result, in VPN-only mode selected applications and their descendants can
reach private IPv4 TCP destinations directly instead of through the VPN. This
is an accepted limitation of the unmodified signed driver, not a regression,
and no workaround is implemented. For VPN-only tunnel-path tests, use a public
documented destination (an RFC 5737 address on an isolated lab segment is
suitable); record private IPv4 TCP results separately as this known limitation
rather than as an unexpected leak. The exception applies only to IPv4 TCP to
RFC1918 for selected applications and tracked descendants in IVPN VPN-only on
version 3.15.15; UDP, IPv6, DNS, exclusions and other driver versions remain
strict. A run with no other failures is reported as `PASS WITH KNOWN
LIMITATIONS`, not plain `PASS`. IPv6 is handled separately.

### IPv4/IPv6 UDP and loopback

On Windows x64 the tunnel checks for `FwpmConnectionPolicyAdd0` and
`FwpmConnectionPolicyDeleteByKey0`. For each enabled executable it requests
the tunnel interface for outbound IPv4 UDP except `127.0.0.0/8`. This lets
one socket exchange local and tunneled datagrams. A separate dynamic Windows
Filtering Platform (WFP) session owns the UDP policies. The tunnel closes
it on partial installation, selection changes or shutdown. Rolling back a
failed UDP batch leaves the application guards in place.

Windows must have IPv4 route policies enabled for these rules to take effect.
The tunnel reads `netsh interface ipv4 show global store=active` at installation
time. It does not change the setting. The optional UDP policies are skipped
if the APIs are missing or the active setting is disabled or unknown (including
unrecognized localized output). In these cases, or if policy setup fails,
the tunnel logs a warning and keeps the existing app
guards. UDP may then time out rather than use the physical interface.
The service retries unknown settings and installation errors after 2 seconds,
doubling the delay up to 60 seconds. Disabled policies and missing APIs stop
retries for the current selection and tunnel session.

IPv6 UDP uses the same connection-policy mechanism when the IPv6 active route
policies setting is enabled. In VPN-only mode selected applications use the
tunnel next-hop interface; in exclusions the excluded applications use the
uplink next-hop interface. The policy excludes only `::1/128`, so loopback
continues to work while long-running sockets remain attached to the tunnel or
uplink. TCP6 policies are not installed: the split driver already redirects
TCP6 correctly. If IPv6 route policies are disabled or unavailable, IPv6 UDP
policies are skipped and IPv6 keeps the baseline driver behavior; automatic
`::1` then fails with `ERR10049` and requires an explicit `::1` bind.
IPv6 policy installation has its own rollback and retry state: a failure keeps
the IPv4 policies active, removes partial IPv6 policies and retries later; the
IPv6 loopback permit is installed only after the IPv6 policies succeed.
Synthetic IPv6 testing confirmed the routing and loopback behavior; a real
external IPv6 provider and DNS have not yet been tested.
These policies do not cover unlisted child executables.

The app guard is registered before the split drivers so that fresh
installations keep higher WFP sublayer priority. Older versions left a shared
app guard sublayer with weight 65533 after an exclusions-first start; switching
that installation to VPN-only without a reboot kept the IPv4 UDP socket bound
to the physical address and allowed direct public traffic. The service now
checks the owner and weight of an existing sublayer and, if the weight is below
65535, deletes and recreates it at maximum weight in one WFP transaction. If
the sublayer is busy, startup fails without removing its filters. Ownership is
checked by the WFP display name, not an authenticated identity; a sublayer with
a different display name is left untouched and startup fails. After the split
driver starts, the service also checks
that the guard is at maximum weight and strictly above the active Mullvad and
IVPN driver sublayers, failing the tunnel start otherwise. The guard installs
a hard permit limited to IPv4 UDP wildcard binds (`IP_LOCAL_ADDRESS = 0.0.0.0`)
and, when IPv6 UDP policies are active, a matching permit for IPv6 UDP wildcard
binds (`IP_LOCAL_ADDRESS = ::/128`). This keeps a new unbound socket available
for loopback while explicit binds, TCP and IPv6 still reach the driver
redirect. The IPv6 permit is omitted when IPv6 policies are unavailable, so
external IPv6 UDP does not lose the driver bind redirect. Windows 11 update
testing confirmed migration from a stale low-weight guard without a reboot and
clean startup after a reboot; Windows 10 smoke testing confirmed creating the
guard with the expected weight.

On Windows 10 connection policies are unavailable. In exclusions the permit is
not installed and loopback requires an explicit bind to `127.0.0.1`. In
VPN-only the new socket's local parts work, its external part is `MISS` without
policies, and an old socket may fail with `ERR10049`. These Windows 10
limitations are accepted for the current release; connection-policy-based
IPv4 UDP application routing and full loopback support are not provided on
Windows 10.

The installed driver also registers authorization filters at maximum WFP
sublayer priority. Validate interface enforcement and reauthorization on
Windows with the bundled binary before relying on the fallback policy.

## Retired test-signed prototype

This is a separate, source-only Windows driver based on Mullvad win-split-tunnel
1.3.0.0. The existing application exclusion mode still uses the upstream binary.
The prototype has its own service, device and WFP object identifiers. Its device
path is `\\.\DEEPSKASKADAPPVPN`.

> The complete modified source is published in
> [lange232/deeps-kaskad-app-vpn-driver](https://github.com/lange232/deeps-kaskad-app-vpn-driver/tree/v1.3.0.0-deeps.1)
> under MPL-2.0. The patches in this repository are the changes applied on top of the
> pinned upstream revision.

## Prepare and build

On Linux, run `bash installer/prepare-app-vpn-driver.sh`. It verifies the pinned
Mullvad source archive, applies the local patch and prints the prepared source
directory. The original license texts are included in that directory.

On a Windows build machine with Visual Studio and the Windows Driver Kit, build
the prepared `src\mullvad-split-tunnel.sln` with configuration `Release` and
platform `x64`. The resulting driver needs a valid test signature and a lab
machine configured to accept it. The signed image is checked in at
`installer/app-vpn-driver/mullvad-split-tunnel.sys`; `make msi` verifies its
SHA-256, installs it as `DEEPSKASKADAppVPN.sys`, and the client creates the
kernel service on first use. After rebuilding the driver, update that file and
the hash in `installer/build-kaskad-msi.sh`. Test signing must still be enabled
on the machine.

## Experimental client mode

Use **Advanced → Test driver** (in either the native or the Wails interface)
to configure or undo Windows test signing.
**Undo setup** turns off system-wide test mode and removes the DEEPS KASKAD
test certificate from the computer's local certificate stores. The client
shows when a manual restart is needed.

On a Windows x64 test machine, install the MSI (it places the driver image;
the client creates the kernel service on first use), open **Applications** in
the sidebar, then select **Only selected
apps use the VPN (experimental)** and add the executables. Each listed
application has its own switch: switching one off keeps it in the list but
removes its rule until it is switched on again. The page-wide switch turns all
application routing off while keeping the list and the individual switches.
Saved changes are applied to the running tunnel; switching the routing mode or
the page-wide switch is used at the next connection. The setting is local to the encrypted
profile. The tunnel requires one peer, one IPv4 address, and `0.0.0.0/0` in
`AllowedIPs`. If it has an IPv6 address, `AllowedIPs` must also have `::/0`.

- The process list and executable rules use the existing Mullvad control
  protocol. The client starts the preinstalled service and uses dedicated
  Windows Filtering Platform (WFP) sublayers. The driver selects the VPN
  source for matching processes and children that inherit their policy.
- Shared subnets are IPv4 only. Before connecting in VPN-only mode the client
  refreshes the subnet list from the panel and saves only that list, without
  touching AllowedIPs or restarting a running tunnel. If the panel is
  unreachable, the previously saved list is used. When the panel reports its
  SOCKS5 proxy as switched on for this configuration, the proxy's host address
  (the panel gateway, `10.80.0.1` by default) is added to that list, so every
  application can reach the proxy, not only the selected ones. The proxy port
  is not part of the API and is not needed for routing.
- The address request has the existing 48-byte layout followed, when shared
  subnets are present, by an extended IPv4 subnet table. The updated driver
  accepts the old 48-byte request too. The client sends the extended request
  only when there are subnets; an older driver rejects it rather than silently
  starting without the required subnet policy. Retain the tunnel LUID with
  zero tunnel addresses to keep the policy engaged during address loss.
- The client arms the driver before installing tunnel routes. It uses host
  prefixes for the tunnel addresses, high-metric default routes and specific
  routes for panel-managed subnets. The driver permits traffic to those
  subnets from any application only on the tunnel interface. These changes
  have not yet been checked with live traffic; do not rely on them as a
  verified network policy.
- The client leaves the Windows system resolver on the regular network. DNS
  queries made on behalf of apps by that shared resolver do not follow their
  app-specific VPN policy.

The combined mode still needs live checks for TCP and UDP, both IP families,
existing connections, and interface or process metadata missing during
reauthorization. The prototype is not a persistent kill switch if the driver
is unloaded or fails to initialize.
