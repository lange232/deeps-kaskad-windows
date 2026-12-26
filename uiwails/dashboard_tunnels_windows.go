//go:build windows

package uiwails

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"deepskaskad/windows/kaskad"
	"deepskaskad/windows/manager"
	"deepskaskad/windows/uiwails/dashboard"

	"github.com/amnezia-vpn/amneziawg-windows/v3/conf"
)

const (
	tunnelActionStart = "start"
	tunnelActionStop  = "stop"
)

type tunnelNotFoundError struct{ name string }

func (e tunnelNotFoundError) Error() string { return fmt.Sprintf("tunnel %q not found", e.name) }

var errTunnelKey = errors.New("could not read the selected tunnel's public key")

type namedTunnel struct {
	tunnel manager.Tunnel
	key    string
	state  manager.TunnelState
}

type tunnelChange struct {
	tunnel manager.Tunnel
	key    string
	start  bool
}

type tunnelResolver func(context.Context) (tunnelChange, bool, error)

type tunnelProblemError struct{ problem dashboard.Problem }

func (e *tunnelProblemError) Error() string { return e.problem.Message }

// lookupNamedTunnel reads the tunnel list, public key and live state once for
// the named-tunnel control points (sidebar, Advanced and tray).
func lookupNamedTunnel(name string) (namedTunnel, error) {
	tunnels, err := manager.IPCClientTunnels()
	if err != nil {
		return namedTunnel{}, err
	}
	index := slices.IndexFunc(tunnels, func(tunnel manager.Tunnel) bool {
		return strings.EqualFold(tunnel.Name, name)
	})
	if index < 0 {
		return namedTunnel{}, tunnelNotFoundError{name: name}
	}
	tunnel := tunnels[index]
	key, err := tunnel.PublicKey()
	if err != nil || key == "" {
		if err != nil {
			return namedTunnel{}, fmt.Errorf("%w: %v", errTunnelKey, err)
		}
		return namedTunnel{}, errTunnelKey
	}
	state, err := tunnel.State()
	if err != nil {
		return namedTunnel{}, err
	}
	return namedTunnel{tunnel: tunnel, key: key, state: state}, nil
}

// tunnelActionDecision rejects transitions already in progress and reports
// whether the requested action still needs to run.
func tunnelActionDecision(state manager.TunnelState, start bool) (bool, error) {
	switch state {
	case manager.TunnelStarting, manager.TunnelStopping:
		return false, manager.ErrTunnelChanging
	case manager.TunnelStarted:
		return !start, nil
	case manager.TunnelStopped:
		return start, nil
	default:
		return true, nil
	}
}

func storedTunnelProfile(tunnel *manager.Tunnel) *dashboard.Profile {
	stored, err := tunnel.StoredConfig()
	if err != nil {
		return nil
	}
	return profileFromConfig(stored)
}

func tunnelStartConflict(profile *dashboard.Profile) *dashboard.Problem {
	if profile == nil || len(profile.Apps) == 0 || profile.VPNOnly || profile.AppRoutingDisabled {
		return nil
	}
	name := splitTunnelConflict()
	if name == "" {
		return nil
	}
	problem := splitTunnelConflictProblem(name)
	return &problem
}

// resolveTunnelChange applies the shared state and split-tunnel checks to one
// control action. loadProfile is called only when a start needs the conflict
// check, so stops and no-ops do not read the stored configuration.
func resolveTunnelChange(tunnel manager.Tunnel, key string, state manager.TunnelState, start bool, loadProfile func() *dashboard.Profile) (tunnelChange, bool, error) {
	run, err := tunnelActionDecision(state, start)
	if err != nil {
		return tunnelChange{}, false, err
	}
	if !run {
		return tunnelChange{}, false, nil
	}
	if start {
		var profile *dashboard.Profile
		if loadProfile != nil {
			profile = loadProfile()
		}
		if problem := tunnelStartConflict(profile); problem != nil {
			return tunnelChange{}, false, &tunnelProblemError{problem: *problem}
		}
	}
	return tunnelChange{tunnel: tunnel, key: key, start: start}, true, nil
}

func staticTunnelChange(change tunnelChange) tunnelResolver {
	return func(context.Context) (tunnelChange, bool, error) {
		return change, true, nil
	}
}

func tunnelProblemFromError(err error) dashboard.Problem {
	var problem *tunnelProblemError
	if errors.As(err, &problem) {
		return problem.problem
	}
	return localizeProblem(err)
}

// launchTunnelChange reserves the tunnel operation slot and performs the
// resolved change in the background. It returns false when another operation
// is busy; reportBusy controls whether that becomes a visible problem.
func (host *dashboardHost) launchTunnelChange(resolve tunnelResolver, reportBusy bool, onDone func(error)) bool {
	host.mu.Lock()
	defer host.mu.Unlock()
	return host.launchTunnelChangeLocked(resolve, reportBusy, onDone)
}

// Primary actions must reserve the operation under the same lock used to
// select their target. Only the background worker performs manager calls.
func (host *dashboardHost) launchTunnelChangeLocked(resolve tunnelResolver, reportBusy bool, onDone func(error)) bool {
	if host.busy != "" {
		if reportBusy {
			host.problems = []dashboard.Problem{busyProblem()}
		}
		return false
	}
	host.busy = opTunnel
	host.problems = nil

	go func() {
		var err error
		change, run, resolveErr := resolve(context.Background())
		if resolveErr != nil {
			err = resolveErr
		} else if run {
			err = host.runTunnelAction(context.Background(), &change.tunnel, change.key, change.start)
		}
		host.finishTunnelChange(err)
		if onDone != nil {
			onDone(err)
		}
	}()
	return true
}

func (host *dashboardHost) finishTunnelChange(err error) {
	host.mu.Lock()
	host.busy = ""
	if err != nil {
		host.problems = []dashboard.Problem{tunnelProblemFromError(err)}
	}
	host.mu.Unlock()
	host.refreshLocal()
}

// Tunnel control points
//
// Home (/api/tunnel) acts on the selected primary profile and reports missing
// profiles and busy operations as State problems. The sidebar
// (/api/tunnels/toggle) and Advanced (/api/advanced/tunnel) act on a named
// tunnel: the sidebar returns 400 for an unknown name, while Advanced treats a
// busy operation as a silent state refresh. The tray toggles the primary
// profile from its live state and only logs failures. All four share
// target/key/state validation, split-tunnel conflict checks, VPN-only subnet
// sync, operation reservation and localized problem handling through
// lookupNamedTunnel, resolveTunnelChange and launchTunnelChange.
// handleTunnelsToggle starts or stops one named tunnel without touching the
// primary selection; the sidebar's quick action uses it.
func (host *dashboardHost) handleTunnelsToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Action string `json:"action"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	start := body.Action == tunnelActionStart
	if !start && body.Action != tunnelActionStop {
		invalidRequest(w)
		return
	}

	target, err := lookupNamedTunnel(body.Name)
	if err != nil {
		var notFound tunnelNotFoundError
		switch {
		case errors.As(err, &notFound):
			invalidRequest(w)
		case errors.Is(err, errTunnelKey):
			host.setProblem(dashboard.Problem{Kind: dashboard.KindTunnel, Message: ktext(
				"Could not read the selected tunnel's public key.",
				"Не удалось прочитать открытый ключ выбранного туннеля.")})
			writeState(w, host)
		default:
			host.setProblem(tunnelProblemFromError(err))
			writeState(w, host)
		}
		return
	}
	change, run, err := resolveTunnelChange(target.tunnel, target.key, target.state, start, func() *dashboard.Profile {
		return storedTunnelProfile(&target.tunnel)
	})
	if err != nil {
		if errors.Is(err, manager.ErrTunnelChanging) {
			host.setProblem(busyProblem())
		} else {
			host.setProblem(tunnelProblemFromError(err))
		}
		writeState(w, host)
		return
	}
	if !run {
		writeState(w, host)
		return
	}
	if !host.launchTunnelChange(staticTunnelChange(change), true, nil) {
		writeState(w, host)
		return
	}
	writeState(w, host)
}

func (host *dashboardHost) handleTunnel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	start := body.Action == tunnelActionStart
	if !start && body.Action != tunnelActionStop {
		invalidRequest(w)
		return
	}

	host.mu.Lock()
	if host.busy != "" {
		host.problems = []dashboard.Problem{busyProblem()}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if host.local == nil || host.primaryKey() == "" {
		host.problems = []dashboard.Problem{{
			Kind:    dashboard.KindProfileMissing,
			Message: ktext("Choose and set up a local tunnel first.", "Сначала выберите и настройте локальный туннель."),
		}}
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	tunnel := *host.local
	key := host.primaryKey()
	state := host.localState
	profile := host.profile
	host.launchTunnelChangeLocked(func(context.Context) (tunnelChange, bool, error) {
		return resolveTunnelChange(tunnel, key, state, start, func() *dashboard.Profile {
			return profile
		})
	}, true, nil)
	host.mu.Unlock()
	writeState(w, host)
}

func (host *dashboardHost) handleAdvancedTunnel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		Action string `json:"action"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	start := body.Action == tunnelActionStart
	if !start && body.Action != tunnelActionStop {
		invalidRequest(w)
		return
	}

	host.mu.Lock()
	host.advancedNotice = nil
	if host.busy != "" {
		host.mu.Unlock()
		writeState(w, host)
		return
	}
	if !tunnelExists(host.tunnels, body.Name) {
		host.mu.Unlock()
		invalidRequest(w)
		return
	}
	host.mu.Unlock()

	name := body.Name
	resolver := func(context.Context) (tunnelChange, bool, error) {
		target, err := lookupNamedTunnel(name)
		if err != nil {
			return tunnelChange{}, false, err
		}
		return resolveTunnelChange(target.tunnel, target.key, target.state, start, func() *dashboard.Profile {
			return storedTunnelProfile(&target.tunnel)
		})
	}
	host.launchTunnelChange(resolver, false, nil)
	writeState(w, host)
}

// syncPanelTunnelStart refreshes the VPN-only subnet policy before connecting
// this PC's panel profile, regardless of which tunnel is selected as primary.
func (host *dashboardHost) syncPanelTunnelStart(ctx context.Context, tunnel *manager.Tunnel, key string) error {
	host.mu.Lock()
	client := host.client
	own := host.own
	isAdmin := host.isAdmin
	ownProfile := host.settings.MatchesOwnTunnel(tunnel.Name, key)
	host.mu.Unlock()
	if !isAdmin || client == nil || own.ID <= 0 || !ownProfile {
		return nil
	}
	return syncAppVPNSubnets(ctx, client, own, tunnel, key)
}

func (host *dashboardHost) runTunnelAction(ctx context.Context, tunnel *manager.Tunnel, key string, start bool) error {
	if start {
		if err := host.syncPanelTunnelStart(ctx, tunnel, key); err != nil {
			return err
		}
	}
	return tunnel.SetRunningForKey(key, start)
}

// syncAppVPNSubnets refreshes the VPN-only subnet policy before connecting. It
// saves only the subnet list, never AllowedIPs, and never restarts a tunnel.
// The panel's SOCKS5 proxy address is included so selected applications and
// everything else on this PC can reach it through the tunnel.
func syncAppVPNSubnets(ctx context.Context, client *kaskad.Client, own kaskad.Config, tunnel *manager.Tunnel, key string) error {
	current, err := tunnel.StoredConfig()
	if err != nil {
		return err
	}
	if !current.VPNOnlyRouting() {
		return nil
	}
	var addresses []string
	for _, address := range current.Interface.Addresses {
		addresses = append(addresses, address.IP.String())
	}
	proxy := own.ProxyPrefix(addresses)
	if own.Socks && proxy == "" {
		log.Printf("panel proxy is enabled but has no usable address (gateway %q)", own.Gateway)
	}
	existing, err := conf.NormalizeSharedSubnets(current.SharedSubnets)
	if err != nil {
		return err
	}
	desired := existing
	requestCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
	rows, panelErr := client.Subnets(requestCtx, own.ID)
	cancel()
	if panelErr == nil {
		prefixes, err := kaskad.SubnetPrefixes(rows)
		if err != nil {
			return err
		}
		desired, err = sharedSubnetsWithProxy(prefixes, proxy, log.Printf)
		if err != nil {
			return err
		}
	} else if proxy != "" {
		// Keep the saved list and still add the proxy while the panel is down.
		desired, err = sharedSubnetsWithProxy(existing, proxy, log.Printf)
		if err != nil {
			return err
		}
	}
	if slices.Equal(existing, desired) {
		return nil
	}
	return tunnel.SetSharedSubnets(key, desired)
}

// sharedSubnetsWithProxy adds the panel proxy prefix to a shared subnet list.
// The driver limit counts panel and local subnets together; when the list is
// full the proxy is left out instead of failing the connection. warnf reports
// the skip the same way the caller logs: log.Printf from background sync,
// host.logger.Warn from request handlers.
func sharedSubnetsWithProxy(prefixes []string, proxy string, warnf func(string, ...any)) ([]string, error) {
	values := slices.Clone(prefixes)
	if proxy != "" {
		values = append(values, proxy)
	}
	result, err := conf.NormalizeSharedSubnets(values)
	if err != nil || proxy == "" || len(result) <= conf.MaxAppVPNSharedSubnets {
		return result, err
	}
	warnf("skipping the panel proxy route: more than %d shared subnets", conf.MaxAppVPNSharedSubnets)
	return conf.NormalizeSharedSubnets(prefixes)
}

// waitForTunnelStart waits for a restarted tunnel to report a connected state.
func waitForTunnelStart(ctx context.Context, tunnel *manager.Tunnel) error {
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := tunnel.State()
		if err != nil {
			return err
		}
		switch state {
		case manager.TunnelStarted:
			return nil
		case manager.TunnelStopped, manager.TunnelStopping:
			return errors.New(ktext("The VPN did not restart. Check the log.",
				"VPN не переподключился. Проверьте журнал."))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New(ktext("Timed out waiting for the VPN to start.",
				"Не удалось дождаться запуска VPN."))
		case <-ticker.C:
		}
	}
}
