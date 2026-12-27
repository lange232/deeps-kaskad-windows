package kaskad

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"deepskaskad/windows/version"
)

type Config struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	DeviceID string `json:"device_id"`
	IP       string `json:"ip"`
	Enabled  bool   `json:"enabled"`
	Internet bool   `json:"internet"`
	// Socks reports that the panel's SOCKS5 proxy is switched on for this
	// configuration. The API does not expose the proxy address or port.
	Socks     bool     `json:"socks"`
	Handshake int64    `json:"handshake"`
	RX        uint64   `json:"rx"`
	TX        uint64   `json:"tx"`
	RemoteIP  string   `json:"remote_ip"`
	Exits     []string `json:"exits"`
	// Gateway is the server's address inside the client network; the panel
	// may not send it yet.
	Gateway string `json:"gateway"`
}

// Panel carries the release of the panel the client talks to. Version and
// commit may be "dev" or empty on non-release builds.
type Panel struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

type Account struct {
	Email   string   `json:"email"`
	Configs []Config `json:"configs"`
	Panel   Panel    `json:"panel"`
}

type Session struct {
	Account
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
}

type Exit struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Country     string   `json:"country"`
	StatusFresh bool     `json:"status_fresh"`
	Alive       *bool    `json:"alive"`
	Degraded    *bool    `json:"degraded"`
	Current     *bool    `json:"current"`
	Pinned      bool     `json:"pinned"`
	RTTMS       *float64 `json:"rtt_ms"`
}

type Subnet struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Routes  string `json:"routes"`
	Enabled bool   `json:"enabled"`
}

type Traffic struct {
	StepSeconds int `json:"step_seconds"`
	Points      []struct {
		TS int64  `json:"ts"`
		RX uint64 `json:"rx"` // Client upload.
		TX uint64 `json:"tx"` // Client download.
	} `json:"points"`
}

// RoutePreset is one curated CIDR set from the panel. The panel serves them
// for the client's own split tunneling and does not route them itself.
type RoutePreset struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	CIDRs       []string `json:"cidrs"`
	Source      string   `json:"source"`
	Fetched     int64    `json:"fetched"`
	// Icon is the panel path for the original artwork (SVG or PNG).
	Icon string `json:"icon"`
	// IconPNG is an optional PNG rendition of the same artwork.
	IconPNG string `json:"icon_png"`
}

type PresetCatalog struct {
	Version string        `json:"version"`
	Stale   bool          `json:"stale"`
	Presets []RoutePreset `json:"presets"`
}

type HTTPError struct {
	Status int
	Path   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("Kaskad %s: HTTP %d", e.Path, e.Status)
}

type Client struct {
	base  string
	host  string
	port  string
	token string
	http  *http.Client

	mu           sync.Mutex
	tunnel       *tunnelState
	tunnelUp     bool
	routeReadyBy time.Time
}

func New(server, token string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("enter the panel address as https://host[:port], without a path")
	}
	return &Client{
		base: "https://" + u.Host, host: u.Hostname(), port: u.Port(), token: token,
		http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

func (c *Client) Server() string { return c.base }

const tunnelAttemptTimeout = 8 * time.Second

// ErrRequestResultUnknown reports a write whose response was lost after the
// request may already have reached the panel. Callers must reload the changed
// state before retrying.
var ErrRequestResultUnknown = errors.New("the panel may have processed the request")

func safeRequestMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func resultUnknown(err error) error {
	if errors.Is(err, ErrRequestResultUnknown) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrRequestResultUnknown, err)
}

// resetOutput clears a reused response value before a retry so fields from a
// partial failed decode cannot remain.
func resetOutput(out any) {
	if out == nil {
		return
	}
	value := reflect.ValueOf(out)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return
	}
	value.Elem().Set(reflect.Zero(value.Elem().Type()))
}

// tunnelAttemptContext bounds the in-tunnel attempt to a share of the caller's
// remaining time, leaving the public address a chance to answer.
func tunnelAttemptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return context.WithCancel(ctx)
		}
		budget := remaining / 2
		if budget > tunnelAttemptTimeout {
			budget = tunnelAttemptTimeout
		}
		return context.WithTimeout(ctx, budget)
	}
	return context.WithTimeout(ctx, tunnelAttemptTimeout)
}

func traceRequestWrite(ctx context.Context) (context.Context, *atomic.Bool) {
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaders: func() { wrote.Store(true) },
	})
	return ctx, &wrote
}

func (c *Client) request(ctx context.Context, method, path string, query, form url.Values, out any) error {
	var lastErr error
	safe := safeRequestMethod(method)
targets:
	for _, target := range c.requestTargets() {
		attemptCtx := ctx
		cancel := func() {}
		if target.tunnel != nil {
			attemptCtx, cancel = tunnelAttemptContext(ctx)
		}
		tracedCtx, wroteHeaders := traceRequestWrite(attemptCtx)
		resetOutput(out)
		var err error
		for {
			err = c.requestBase(tracedCtx, target.http, target.base+path, method, path, query, form, out)
			if err == nil || target.tunnel == nil || wroteHeaders.Load() || !time.Now().Before(target.routeReadyBy) {
				break
			}
			var op *net.OpError
			if !errors.As(err, &op) || op.Op != "dial" || !routeUnavailable(op.Err) {
				break
			}
			if !c.waitForRoute(attemptCtx, target) {
				// A short request can fall back without disabling the tunnel
				// for subsequent requests, or poisoning a new connection.
				cancel()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				continue targets
			}
		}
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		var httpErr *HTTPError
		httpFailure := errors.As(err, &httpErr)
		if target.tunnel != nil && !httpFailure {
			if ctx.Err() != nil {
				if !safe && wroteHeaders.Load() {
					return resultUnknown(err)
				}
				return err
			}
			// The in-tunnel address is preferred but not required: remember it
			// as broken and retry over the public address. A write that may
			// already have reached the panel is not repeated automatically.
			c.failTunnel(target.tunnel, err)
			if !safe && wroteHeaders.Load() {
				return resultUnknown(err)
			}
			continue
		}
		if !httpFailure && !safe && wroteHeaders.Load() {
			return resultUnknown(err)
		}
		return err
	}
	if lastErr == nil {
		lastErr = errors.New("cannot reach the Kaskad panel")
	}
	return lastErr
}

func (c *Client) requestBase(ctx context.Context, httpClient *http.Client, address, method, path string, query, form url.Values, out any) error {
	if len(query) != 0 {
		address += "?" + query.Encode()
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", version.HTTPProduct)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the Kaskad panel: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &HTTPError{resp.StatusCode, path}
	}
	const maxBody = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(data) > maxBody {
		return errors.New("Kaskad response is too large")
	}
	if dst, ok := out.(*string); ok {
		*dst = string(data)
		return nil
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return errors.New("invalid Kaskad response")
		}
	}
	return nil
}

func (c *Client) Login(ctx context.Context, email, password string) (s Session, err error) {
	err = c.request(ctx, "POST", "/api/login", nil, url.Values{"email": {email}, "password": {password}}, &s)
	if err == nil && (s.Token == "" || s.ExpiresAt <= time.Now().Unix()) {
		err = errors.New("Kaskad returned an invalid session")
	}
	return
}

func (c *Client) Me(ctx context.Context) (a Account, err error) {
	err = c.request(ctx, "GET", "/api/me", nil, nil, &a)
	return
}

func (c *Client) Logout(ctx context.Context) error {
	return c.request(ctx, "POST", "/api/logout", nil, nil, nil)
}

func (c *Client) Create(ctx context.Context, device string) (cfg Config, err error) {
	var result struct{ Config Config }
	err = c.request(ctx, "POST", "/api/me/configs", nil, url.Values{"device_id": {device}, "name": {"windows"}}, &result)
	if err == nil && result.Config.ID <= 0 {
		err = errors.New("Kaskad returned an invalid configuration")
	}
	return result.Config, err
}

// CreateNamed creates a configuration for another device. It deliberately
// omits device_id: the server must generate independent keys instead of
// returning this PC's configuration.
func (c *Client) CreateNamed(ctx context.Context, name string) (cfg Config, err error) {
	form := url.Values{}
	if name != "" {
		form.Set("name", name)
	}
	var result struct{ Config Config }
	err = c.request(ctx, "POST", "/api/me/configs", nil, form, &result)
	if err == nil && result.Config.ID <= 0 {
		err = errors.New("Kaskad returned an invalid configuration")
	}
	return result.Config, err
}

func configPath(id int) string { return "/api/me/configs/" + strconv.Itoa(id) }
func configParam(id int) url.Values {
	return url.Values{"config_id": {strconv.Itoa(id)}}
}

func (c *Client) Download(ctx context.Context, id int) (text string, err error) {
	err = c.request(ctx, "GET", configPath(id)+"/conf", nil, nil, &text)
	return
}

func (c *Client) Toggle(ctx context.Context, id int) error {
	return c.request(ctx, "POST", configPath(id)+"/toggle", nil, nil, nil)
}

func (c *Client) Delete(ctx context.Context, id int) error {
	return c.request(ctx, "DELETE", configPath(id), nil, nil, nil)
}

func (c *Client) Traffic(ctx context.Context, id int) (t Traffic, err error) {
	err = c.request(ctx, "GET", configPath(id)+"/traffic", url.Values{"hours": {"24"}}, nil, &t)
	return
}

func (c *Client) Exits(ctx context.Context, id int) (exits []Exit, err error) {
	err = c.request(ctx, "GET", "/api/me/exits", configParam(id), nil, &exits)
	return
}

func (c *Client) Pin(ctx context.Context, id, exit int) error {
	form := configParam(id)
	if exit == 0 {
		form.Set("action", "auto")
	} else {
		form.Set("action", "pin")
		form.Set("exit_id", strconv.Itoa(exit))
	}
	return c.request(ctx, "POST", "/api/me/exits/pin", nil, form, nil)
}

func (c *Client) Order(ctx context.Context, id int, exits []int) error {
	return c.setIDs(ctx, "/api/me/exits/order", "exit_id", id, exits)
}

var (
	ErrExitOrderChanged = errors.New("the exit list or order changed on the panel")
	ErrInvalidExitOrder = errors.New("invalid exit order")
)

// UpdateExitOrder checks the editor's original order before writing the new
// order, then returns the exit rows in their saved order.
func (c *Client) UpdateExitOrder(ctx context.Context, id int, original, order []int) ([]Exit, error) {
	before, after := slices.Clone(original), slices.Clone(order)
	slices.Sort(before)
	slices.Sort(after)
	if id <= 0 || len(before) == 0 || before[0] <= 0 || !slices.Equal(before, after) ||
		len(slices.Compact(before)) != len(before) {
		return nil, ErrInvalidExitOrder
	}
	exits, err := c.Exits(ctx, id)
	if err != nil {
		return nil, err
	}
	current := make([]int, len(exits))
	byID := make(map[int]Exit, len(exits))
	for i, exit := range exits {
		current[i] = exit.ID
		byID[exit.ID] = exit
	}
	if slices.Equal(current, order) {
		return exits, nil
	}
	if !slices.Equal(current, original) {
		return nil, ErrExitOrderChanged
	}
	if err := c.Order(ctx, id, order); err != nil {
		return nil, err
	}
	for i, exitID := range order {
		exits[i] = byID[exitID]
	}
	return exits, nil
}

func (c *Client) Subnets(ctx context.Context, id int) (subnets []Subnet, err error) {
	err = c.request(ctx, "GET", "/api/me/subnets", configParam(id), nil, &subnets)
	return
}

func (c *Client) SetSubnets(ctx context.Context, id int, subnets []int) error {
	return c.setIDs(ctx, "/api/me/subnets", "subnet_id", id, subnets)
}

func (c *Client) setIDs(ctx context.Context, path, field string, id int, ids []int) error {
	form := configParam(id)
	for _, value := range ids {
		form.Add(field, strconv.Itoa(value))
	}
	return c.request(ctx, "POST", path, nil, form, nil)
}

// Presets fetches the curated route preset catalogue. An empty etag means no
// conditional request. On 304 the returned catalogue is empty, notModified is
// true and the caller keeps its cached copy and etag.
func (c *Client) Presets(ctx context.Context, etag string) (catalog PresetCatalog, newETag string, notModified bool, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+"/api/me/presets", nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", version.HTTPProduct)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		err = fmt.Errorf("cannot reach the Kaskad panel: %w", err)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		return PresetCatalog{}, etag, true, nil
	case http.StatusOK:
	default:
		err = &HTTPError{resp.StatusCode, "/api/me/presets"}
		return
	}
	// The catalogue holds a few thousand prefixes per preset.
	const maxPresetsBody = 4 << 20
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPresetsBody+1))
	if readErr != nil {
		err = readErr
		return
	}
	if len(data) > maxPresetsBody {
		err = errors.New("Kaskad response is too large")
		return
	}
	if err = json.Unmarshal(data, &catalog); err != nil {
		err = errors.New("invalid Kaskad response")
		return
	}
	newETag = resp.Header.Get("ETag")
	return
}
