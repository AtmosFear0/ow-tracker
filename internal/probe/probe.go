// Package probe implements wire-compatible unauthenticated probing of OpenWatch v1.0.8+
// servers (signon DiscoverServerInfo / DiscoverLobby and jamhandshake GetLobbyStatus),
// plus anti-SSRF IP resolution and optional --source-url HTTP reachability checking.
package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"ow-tracker/pkg/trackerproto"
)

const (
	// OpenWatch signon wire constants (internal/signon/signon.go, server_info.go, lobby_port.go).
	signOnMagic       = "OWS3"
	kindLobbyPort     = 7
	kindServerInfo    = 10
	maxServerInfoJSON = 512

	// OpenWatch lobby wire constants (internal/jamhandshake/lobby_status.go, jamhandshake.go).
	lobbyStatusHello     = "OWLP1"
	lobbyStatusReply     = "OWLR1"
	lobbyStatusNonceSize = 12
)

var (
	legacyHelloClient = []byte("HELLO PRO CLIENT\x00")
	legacyHelloServer = []byte("HELLO PRO SERVER\x00")

	ErrNonPublicIP    = errors.New("probe: resolved address is not a public IPv4")
	ErrBadProtocol    = errors.New("probe: unexpected OpenWatch wire response")
	ErrSourceURLCheck = errors.New("probe: source_url not publicly reachable")
)

// ServerInfo mirrors OpenWatch internal/signon.ServerInfo, plus optional Mode-2 dir_pub.
type ServerInfo struct {
	LobbyPort uint16 `json:"lobby_port,omitempty"`
	Version   string `json:"version,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Protocol  int    `json:"protocol,omitempty"`
	DirPub    string `json:"dir_pub,omitempty"` // Optional Mode-2 cryptographic ownership binding.
}

// LobbyStatus mirrors OpenWatch internal/jamhandshake.LobbyStatus.
type LobbyStatus struct {
	Connected  bool
	Latency    time.Duration
	Players    int
	HasPlayers bool
}

// Result summarizes a full active callback verification against an OpenWatch server.
type Result struct {
	ResolvedIP     string
	SignOnPort     uint16
	LobbyPort      uint16
	ServerInfo     ServerInfo
	HasServerInfo  bool
	LobbyStatus    LobbyStatus
	SourceURLOK    bool
	TotalLatencyMs int64
}

// Options configures prober safety and timeouts.
type Options struct {
	AllowPrivate   bool          // Must remain false in public production; true only for LAN/unit tests.
	Timeout        time.Duration // Per-step TCP timeout (default 2s).
	CheckSourceURL bool          // Whether to HEAD/GET source_url to verify public availability.
	RequireSource  bool          // If true, fail probe when source_url check fails.
}

// Prober performs bounded, SSRF-safe active verification of OpenWatch game servers.
type Prober struct {
	opts       Options
	sem        chan struct{}
	httpClient *http.Client
}

// New creates a Prober with a concurrency cap (default 32).
func New(opts Options, maxConcurrent int) *Prober {
	if opts.Timeout <= 0 {
		opts.Timeout = 2 * time.Second
	}
	if maxConcurrent <= 0 {
		maxConcurrent = 32
	}
	p := &Prober{
		opts: opts,
		sem:  make(chan struct{}, maxConcurrent),
	}
	transport := &http.Transport{
		DialContext:           p.safeDialContext,
		MaxIdleConns:          16,
		IdleConnTimeout:       15 * time.Second,
		TLSHandshakeTimeout:   opts.Timeout,
		ResponseHeaderTimeout: opts.Timeout,
		DisableKeepAlives:     true,
	}
	p.httpClient = &http.Client{
		Transport: transport,
		Timeout:   opts.Timeout * 2,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			// Never allow https -> http downgrade.
			if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("https downgrade refused")
			}
			return nil
		},
	}
	return p
}

// ResolvePublicIPv4 resolves host to an IPv4 address and enforces public-IP rules unless AllowPrivate is true.
func (p *Prober) ResolvePublicIPv4(ctx context.Context, host string) (netip.Addr, error) {
	host = strings.TrimSpace(host)
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if !ip.Is4() {
			return netip.Addr{}, ErrNonPublicIP
		}
		if !p.opts.AllowPrivate && !trackerproto.IsPublicIPv4(ip) {
			return netip.Addr{}, ErrNonPublicIP
		}
		return ip, nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(addrs) == 0 {
		return netip.Addr{}, fmt.Errorf("resolve %q: %w", host, err)
	}
	for _, a := range addrs {
		a = a.Unmap()
		if !a.Is4() {
			continue
		}
		if !p.opts.AllowPrivate && !trackerproto.IsPublicIPv4(a) {
			// Reject the hostname completely if ANY A record points to private space (anti-DNS-rebinding).
			return netip.Addr{}, ErrNonPublicIP
		}
	}
	return addrs[0].Unmap(), nil
}

func (p *Prober) safeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ip, err := p.ResolvePublicIPv4(ctx, host)
	if err != nil {
		return nil, err
	}
	return (&net.Dialer{Timeout: p.opts.Timeout}).DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port))
}

// ProbeGameServer actively dials an OpenWatch server's sign-on port and lobby port to verify
// protocol compliance, liveness, build metadata, and live player count.
func (p *Prober) ProbeGameServer(ctx context.Context, address string, hintLobbyPort uint16, sourceURL string) (Result, error) {
	select {
	case p.sem <- struct{}{}:
		defer func() { <-p.sem }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}

	host, portStr, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		return Result{}, fmt.Errorf("invalid server address %q: %w", address, err)
	}
	signOnPortNum, err := strconv.Atoi(portStr)
	if err != nil || signOnPortNum < 1 || signOnPortNum > 65535 {
		return Result{}, fmt.Errorf("invalid signon port %q", portStr)
	}
	ip, err := p.ResolvePublicIPv4(ctx, host)
	if err != nil {
		return Result{}, err
	}

	signOnTarget := net.JoinHostPort(ip.String(), portStr)
	res := Result{
		ResolvedIP: ip.String(),
		SignOnPort: uint16(signOnPortNum),
	}

	// Step 1: DiscoverServerInfo (kindServerInfo = 10) with fallback to DiscoverLobby (kindLobbyPort = 7).
	if info, err := p.discoverServerInfo(ctx, signOnTarget); err == nil {
		res.ServerInfo = info
		res.HasServerInfo = true
		res.LobbyPort = info.LobbyPort
	} else if lobbyPort, err2 := p.discoverLobbyPort(ctx, signOnTarget); err2 == nil {
		res.LobbyPort = lobbyPort
	} else {
		// Older servers on default signon port may omit kindServerInfo/kindLobbyPort; only fallback to
		// hintLobbyPort or DefaultLobbyPort if TCP signon at least refused cleanly? No: require signon
		// reachability to prove it's an OpenWatch server, not just a random port.
		return res, fmt.Errorf("signon discovery failed: %w (fallback: %v)", err, err2)
	}

	if res.LobbyPort == 0 {
		if hintLobbyPort > 0 {
			res.LobbyPort = hintLobbyPort
		} else {
			res.LobbyPort = trackerproto.DefaultLobbyPort
		}
	}

	// Step 2: GetLobbyStatus on the discovered lobby port on the SAME resolved IP.
	lobbyTarget := net.JoinHostPort(ip.String(), strconv.Itoa(int(res.LobbyPort)))
	lobbyStatus, err := p.getLobbyStatus(ctx, lobbyTarget)
	if err != nil {
		return res, fmt.Errorf("lobby status failed on %s: %w", lobbyTarget, err)
	}
	res.LobbyStatus = lobbyStatus
	res.TotalLatencyMs = lobbyStatus.Latency.Milliseconds()

	// Step 3: Optional --source-url public reachability verification.
	if p.opts.CheckSourceURL && sourceURL != "" {
		if err := p.CheckSourceURL(ctx, sourceURL); err == nil {
			res.SourceURLOK = true
		} else if p.opts.RequireSource {
			return res, fmt.Errorf("%w: %v", ErrSourceURLCheck, err)
		}
	}
	return res, nil
}

// CheckSourceURL verifies that source_url responds with 2xx/3xx over public HTTP(S) without login.
func (p *Prober) CheckSourceURL(ctx context.Context, rawURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "OW-Tracker-Prober/1.0")
	resp, err := p.httpClient.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			return nil
		}
		if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotImplemented {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
	}
	// Fallback to range GET for servers that reject HEAD.
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req2.Header.Set("User-Agent", "OW-Tracker-Prober/1.0")
	req2.Header.Set("Range", "bytes=0-63")
	resp2, err := p.httpClient.Do(req2)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp2.Body, 4096))
	_ = resp2.Body.Close()
	if resp2.StatusCode >= 200 && resp2.StatusCode < 400 {
		return nil
	}
	return fmt.Errorf("HTTP %d", resp2.StatusCode)
}

func (p *Prober) discoverServerInfo(ctx context.Context, target string) (ServerInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, p.opts.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: p.opts.Timeout}).DialContext(ctx, "tcp4", target)
	if err != nil {
		return ServerInfo{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	req := [len(signOnMagic) + 1]byte{}
	copy(req[:], signOnMagic)
	req[len(signOnMagic)] = kindServerInfo
	if _, err := conn.Write(req[:]); err != nil {
		return ServerInfo{}, err
	}
	var head [len(signOnMagic) + 1 + 2]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return ServerInfo{}, err
	}
	size := int(binary.BigEndian.Uint16(head[len(signOnMagic)+1:]))
	if string(head[:len(signOnMagic)]) != signOnMagic || head[len(signOnMagic)] != kindServerInfo || size == 0 || size > maxServerInfoJSON {
		return ServerInfo{}, fmt.Errorf("%w: server info header", ErrBadProtocol)
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(conn, raw); err != nil {
		return ServerInfo{}, err
	}
	var info ServerInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return ServerInfo{}, fmt.Errorf("%w: server info json: %v", ErrBadProtocol, err)
	}
	info.Version = trackerproto.SanitizeText(info.Version, 64)
	info.Commit = trackerproto.SanitizeText(info.Commit, 64)
	info.DirPub = trackerproto.SanitizeText(info.DirPub, 64)
	if info.Protocol < 0 || info.Protocol > 10000 {
		info.Protocol = 0
	}
	return info, nil
}

func (p *Prober) discoverLobbyPort(ctx context.Context, target string) (uint16, error) {
	ctx, cancel := context.WithTimeout(ctx, p.opts.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: p.opts.Timeout}).DialContext(ctx, "tcp4", target)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	req := [len(signOnMagic) + 1]byte{}
	copy(req[:], signOnMagic)
	req[len(signOnMagic)] = kindLobbyPort
	if _, err := conn.Write(req[:]); err != nil {
		return 0, err
	}
	var reply [len(signOnMagic) + 1 + 2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return 0, err
	}
	port := binary.BigEndian.Uint16(reply[len(signOnMagic)+1:])
	if string(reply[:len(signOnMagic)]) != signOnMagic || reply[len(signOnMagic)] != kindLobbyPort || port == 0 {
		return 0, fmt.Errorf("%w: lobby port reply", ErrBadProtocol)
	}
	return port, nil
}

func (p *Prober) getLobbyStatus(ctx context.Context, target string) (LobbyStatus, error) {
	var request [len(lobbyStatusHello) + lobbyStatusNonceSize]byte
	copy(request[:], lobbyStatusHello)
	_, _ = rand.Read(request[len(lobbyStatusHello):])
	var reply [len(lobbyStatusReply) + lobbyStatusNonceSize + 4]byte

	status, err := p.lobbyRoundTrip(ctx, target, request[:], reply[:])
	if err == nil &&
		string(reply[:len(lobbyStatusReply)]) == lobbyStatusReply &&
		bytes.Equal(reply[len(lobbyStatusReply):len(reply)-4], request[len(lobbyStatusHello):]) {
		players := binary.BigEndian.Uint32(reply[len(reply)-4:])
		if players <= math.MaxInt32 {
			status.Players, status.HasPlayers = int(players), true
			return status, nil
		}
	}
	if !status.Connected {
		return status, err
	}
	// Legacy lobby hello fallback (matches OpenWatch jamhandshake.GetLobbyStatus).
	hello := make([]byte, len(legacyHelloServer))
	legacy, err := p.lobbyRoundTrip(ctx, target, legacyHelloClient, hello)
	if err == nil && bytes.Equal(hello, legacyHelloServer) {
		return legacy, nil
	}
	if err == nil {
		err = fmt.Errorf("%w: bad lobby hello", ErrBadProtocol)
	}
	return LobbyStatus{Connected: true}, err
}

func (p *Prober) lobbyRoundTrip(ctx context.Context, target string, request, reply []byte) (LobbyStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, p.opts.Timeout)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: p.opts.Timeout}).DialContext(ctx, "tcp4", target)
	if err != nil {
		return LobbyStatus{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	status := LobbyStatus{Connected: true}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	start := time.Now()
	if _, err := conn.Write(request); err != nil {
		return status, err
	}
	if _, err := io.ReadFull(conn, reply); err != nil {
		return status, err
	}
	status.Latency = time.Since(start)
	return status, nil
}
