// Package httpapi implements the Master Server HTTP endpoints (/v1/*), the dedicated
// read-only DHT discovery HTTP handler, and a lightweight browser status page at /.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ow-tracker/internal/gossip"
	"ow-tracker/internal/probe"
	"ow-tracker/internal/store"
	"ow-tracker/pkg/trackerproto"
)

// ServerConfig configures the Master HTTP API server.
type ServerConfig struct {
	Identity             trackerproto.Identity
	Name                 string
	Region               string
	PublicURLs           []string
	DHTPort              uint16
	MaxServers           int
	AllowPrivate         bool
	StrictSourceIPMatch  bool           // If true (recommended), direct announce remote IP must match resolved server IP.
	TrustedProxies       []netip.Prefix // Optional reverse-proxy CIDRs allowed to pass X-Forwarded-For.
	AnnounceRatePerMin   int
	ReadRatePerMin       int
}

// Server serves the Master Server HTTP API and manages its self-signed MasterDescriptor.
type Server struct {
	cfg        ServerConfig
	store      *store.Store
	prober     *probe.Prober
	gossip     *gossip.Engine
	startedAt  time.Time
	seq        atomic.Uint64
	announceRL *store.RateLimiter
	readRL     *store.RateLimiter

	descMu      sync.RWMutex
	cachedEnv   trackerproto.SignedEnvelope
	cachedUntil int64
}

// New creates a new Master HTTP API Server.
func New(cfg ServerConfig, st *store.Store, pr *probe.Prober) *Server {
	if cfg.Name == "" {
		cfg.Name = "OpenWatch Master " + cfg.Identity.ShortID()[:6]
	}
	if cfg.Region == "" {
		cfg.Region = "global"
	}
	if cfg.MaxServers <= 0 {
		cfg.MaxServers = 2000
	}
	if cfg.AnnounceRatePerMin <= 0 {
		cfg.AnnounceRatePerMin = 12
	}
	if cfg.ReadRatePerMin <= 0 {
		cfg.ReadRatePerMin = 120
	}
	s := &Server{
		cfg:        cfg,
		store:      st,
		prober:     pr,
		startedAt:  time.Now(),
		announceRL: store.NewRateLimiter(cfg.AnnounceRatePerMin, max(cfg.AnnounceRatePerMin/2, 4)),
		readRL:     store.NewRateLimiter(cfg.ReadRatePerMin, max(cfg.ReadRatePerMin/2, 15)),
	}
	s.seq.Store(uint64(time.Now().Unix()))
	return s
}

// SetGossip attaches the Gossip engine so /v1/gossip/diff can enqueue gossiped servers.
func (s *Server) SetGossip(g *gossip.Engine) {
	s.gossip = g
}

// SelfEnvelope returns a fresh self-signed SignedEnvelope for this Master Server.
func (s *Server) SelfEnvelope() trackerproto.SignedEnvelope {
	now := time.Now().Unix()
	s.descMu.RLock()
	if s.cachedEnv.Sig != "" && now < s.cachedUntil {
		env := s.cachedEnv
		s.descMu.RUnlock()
		return env
	}
	s.descMu.RUnlock()

	s.descMu.Lock()
	defer s.descMu.Unlock()
	if s.cachedEnv.Sig != "" && now < s.cachedUntil {
		return s.cachedEnv
	}
	caps := []string{"announce", "servers", "peers", "gossip", "openwatch-json"}
	if s.cfg.DHTPort > 0 {
		caps = append(caps, "dht")
	}
	desc := trackerproto.MasterDescriptor{
		V:            trackerproto.ProtocolVersion,
		Seq:          s.seq.Add(1),
		IssuedAt:     now,
		ExpiresAt:    now + trackerproto.DefaultMasterTTLSec,
		URLs:         s.cfg.PublicURLs,
		DHTPort:      s.cfg.DHTPort,
		Name:         s.cfg.Name,
		Region:       s.cfg.Region,
		Capabilities: caps,
		MaxServers:   s.cfg.MaxServers,
	}
	env, err := trackerproto.SignMasterDescriptor(s.cfg.Identity, desc)
	if err == nil {
		s.cachedEnv = env
		s.cachedUntil = now + trackerproto.DefaultMasterTTLSec/2
	}
	return s.cachedEnv
}

// MainHandler returns the full Master Server HTTP handler for the primary HTTPS listener.
func (s *Server) MainHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleHome)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/info", s.handleInfo)
	mux.HandleFunc("GET /v1/myip", s.handleMyIP)
	mux.HandleFunc("POST /v1/announce", s.handleAnnounce)
	mux.HandleFunc("GET /v1/servers", s.handleServers)
	mux.HandleFunc("GET /v1/peers", s.handlePeers)
	mux.HandleFunc("POST /v1/gossip/diff", s.handleGossipDiff)
	return withSecurityHeaders(mux)
}

// DHTDiscoveryHandler returns the strictly read-only handler for the BEP-5 DHT discovery port
// (ONLY GET /v1/info and GET /v1/peers are exposed; write endpoints are completely absent).
func (s *Server) DHTDiscoveryHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", s.handleInfo)
	mux.HandleFunc("GET /v1/peers", s.handlePeers)
	return withSecurityHeaders(mux)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remoteAddr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return host
	}
	remoteAddr = remoteAddr.Unmap()
	if len(s.cfg.TrustedProxies) > 0 && s.isTrustedProxy(remoteAddr) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if ip, err := netip.ParseAddr(strings.TrimSpace(parts[0])); err == nil {
				return ip.Unmap().String()
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if ip, err := netip.ParseAddr(xri); err == nil {
				return ip.Unmap().String()
			}
		}
	}
	return remoteAddr.String()
}

func (s *Server) isTrustedProxy(addr netip.Addr) bool {
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if !s.readRL.Allow(s.clientIP(r)) {
		writeRateLimit(w)
		return
	}
	now := time.Now().Unix()
	srvCount, peerCount := s.store.Stats(now)
	writeJSON(w, http.StatusOK, trackerproto.MasterInfoResponse{
		MasterID: s.cfg.Identity.ShortID(),
		Envelope: s.SelfEnvelope(),
		Stats: trackerproto.MasterStats{
			VerifiedServers: srvCount,
			HealthyPeers:    peerCount,
			UptimeSec:       int64(time.Since(s.startedAt).Seconds()),
		},
	})
}

func (s *Server) handleMyIP(w http.ResponseWriter, r *http.Request) {
	if !s.readRL.Allow(s.clientIP(r)) {
		writeRateLimit(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, trackerproto.MyIPResponse{IP: s.clientIP(r)})
}

func (s *Server) handleAnnounce(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.announceRL.Allow(ip) {
		writeRateLimit(w)
		return
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		writeError(w, http.StatusBadRequest, "Content-Type must be application/json")
		return
	}
	var env trackerproto.SignedEnvelope
	if err := decodeLimitedJSON(r.Body, 16<<10, &env); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	now := time.Now().Unix()
	payload, serverID, err := trackerproto.VerifyGameServer(env, now, true)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, trackerproto.ErrInvalidSignature) {
			status = http.StatusForbidden
		}
		writeError(w, status, err.Error())
		return
	}

	if payload.Action == trackerproto.ActionWithdraw {
		if err := s.store.UpsertServer(env, payload, serverID, trackerproto.VerificationInfo{}, true, now); err != nil {
			if errors.Is(err, store.ErrSeqStale) {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, trackerproto.AnnounceResponse{
			Status:   "withdrawn",
			ServerID: serverID,
			Seq:      payload.Seq,
		})
		return
	}

	// Resolve server address & check SSRF / source IP match before dialing.
	host, _, err := net.SplitHostPort(payload.Address)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid server address")
		return
	}
	resolvedIP, err := s.prober.ResolvePublicIPv4(r.Context(), host)
	if err != nil {
		writeError(w, http.StatusForbidden, "server address must resolve to a public IPv4")
		return
	}
	if s.cfg.StrictSourceIPMatch && ip != resolvedIP.String() {
		writeError(w, http.StatusForbidden, fmt.Sprintf("announce source IP %s does not match server IP %s", ip, resolvedIP.String()))
		return
	}

	// Active callback probe to OpenWatch signon + lobby ports.
	probeCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	res, err := s.prober.ProbeGameServer(probeCtx, payload.Address, payload.LobbyPort, payload.SourceURL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "active OpenWatch verification failed: "+err.Error())
		return
	}

	ownership := trackerproto.OwnershipTOFU
	if res.ServerInfo.DirPub != "" {
		if res.ServerInfo.DirPub != env.PubKey {
			writeError(w, http.StatusForbidden, store.ErrCryptoOwnerFailed.Error())
			return
		}
		ownership = trackerproto.OwnershipCrypto
	}

	ver := gossip.BuildVerificationInfo(env.PubKey, res, ownership, now)
	if err := s.store.UpsertServer(env, payload, serverID, ver, true, now); err != nil {
		switch {
		case errors.Is(err, store.ErrSeqStale), errors.Is(err, store.ErrEndpointLocked):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, store.ErrQuotaExceeded), errors.Is(err, store.ErrStoreFull):
			writeError(w, http.StatusTooManyRequests, err.Error())
		default:
			writeError(w, http.StatusBadRequest, err.Error())
		}
		return
	}

	writeJSON(w, http.StatusOK, trackerproto.AnnounceResponse{
		Status:          "accepted",
		ServerID:        serverID,
		Seq:             payload.Seq,
		NextAnnounceSec: 90,
		ExpiresAt:       payload.ExpiresAt,
		Verified:        &ver,
	})
}

func (s *Server) handleServers(w http.ResponseWriter, r *http.Request) {
	if !s.readRL.Allow(s.clientIP(r)) {
		writeRateLimit(w)
		return
	}
	q := r.URL.Query()
	filter := store.ServerFilter{
		Region:       strings.TrimSpace(q.Get("region")),
		VerifiedOnly: q.Get("verified_only") == "1" || strings.EqualFold(q.Get("verified_only"), "true"),
		Limit:        128,
	}
	if pStr := strings.TrimSpace(q.Get("protocol")); pStr != "" {
		if pVal, err := strconv.Atoi(pStr); err == nil {
			filter.Protocol = pVal
			filter.HasProtocol = true
		}
	}
	if lStr := strings.TrimSpace(q.Get("limit")); lStr != "" {
		if lVal, err := strconv.Atoi(lStr); err == nil && lVal > 0 {
			filter.Limit = min(lVal, 512)
		}
	}
	if tags := q["tag"]; len(tags) > 0 {
		if len(tags) > 4 {
			tags = tags[:4]
		}
		filter.Tags = tags
	}

	now := time.Now().Unix()
	views := s.store.ListVerifiedServers(filter, now)

	if strings.EqualFold(q.Get("format"), "openwatch") {
		_, raw, err := trackerproto.BuildOpenWatchServersFile(views)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}

	resp := trackerproto.ServersResponse{
		GeneratedAt: now,
		MasterID:    s.cfg.Identity.ShortID(),
		Servers:     views,
	}
	if q.Get("include_masters") == "1" || strings.EqualFold(q.Get("include_masters"), "true") {
		resp.Masters = s.store.SampleHealthyPeers(8, now)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request) {
	if !s.readRL.Allow(s.clientIP(r)) {
		writeRateLimit(w)
		return
	}
	now := time.Now().Unix()
	writeJSON(w, http.StatusOK, trackerproto.PeersResponse{
		GeneratedAt: now,
		Peers:       s.store.SampleHealthyPeers(32, now),
	})
}

func (s *Server) handleGossipDiff(w http.ResponseWriter, r *http.Request) {
	if !s.readRL.Allow(s.clientIP(r)) {
		writeRateLimit(w)
		return
	}
	var req trackerproto.GossipDiffRequest
	if err := decodeLimitedJSON(r.Body, 256<<10, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	now := time.Now().Unix()
	if s.gossip != nil {
		if req.Sender.PubKey != "" {
			s.gossip.AdmitPeerEnvelope(req.Sender, true, now)
		}
		for _, mEnv := range req.PushMasters {
			s.gossip.AdmitPeerEnvelope(mEnv, false, now)
		}
		for _, sEnv := range req.PushServers {
			s.gossip.EnqueueServer(sEnv, now)
		}
	}

	sendS, sendM, needS, needM := s.store.ComputeDiff(req.ServersDigest, req.MastersDigest, 64, 16, now)
	writeJSON(w, http.StatusOK, trackerproto.GossipDiffResponse{
		Sender:      s.SelfEnvelope(),
		Servers:     sendS,
		Masters:     sendM,
		NeedServers: needS,
		NeedMasters: needM,
	})
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	now := time.Now().Unix()
	views := s.store.ListVerifiedServers(store.ServerFilter{Limit: 128}, now)
	srvCount, peerCount := s.store.Stats(now)

	type row struct {
		Name       string
		Address    string
		Region     string
		Players    string
		Version    string
		Verified   bool
		Badge      string
		SourceURL  string
		RTTMs      int64
	}
	rows := make([]row, 0, len(views))
	for _, v := range views {
		p, _, err := trackerproto.VerifyGameServer(v.Envelope, 0, false)
		if err != nil {
			continue
		}
		pl := "-"
		if v.Verified.HasPlayers {
			if p.MaxPlayers > 0 {
				pl = fmt.Sprintf("%d / %d", v.Verified.Players, p.MaxPlayers)
			} else {
				pl = strconv.Itoa(v.Verified.Players)
			}
		}
		rows = append(rows, row{
			Name:      p.Name,
			Address:   p.Address,
			Region:    p.Region,
			Players:   pl,
			Version:   v.Verified.ServerVersion,
			Verified:  v.Verified.CommunityTrust,
			Badge:     v.Verified.CommunityLabel,
			SourceURL: p.SourceURL,
			RTTMs:     v.Verified.RTTMs,
		})
	}

	data := struct {
		Name            string
		MasterID        string
		Region          string
		VerifiedServers int
		HealthyPeers    int
		Uptime          string
		DHTInfoHash     string
		Rows            []row
	}{
		Name:            s.cfg.Name,
		MasterID:        s.cfg.Identity.ShortID(),
		Region:          s.cfg.Region,
		VerifiedServers: srvCount,
		HealthyPeers:    peerCount,
		Uptime:          time.Since(s.startedAt).Truncate(time.Second).String(),
		DHTInfoHash:     fmt.Sprintf("%x", trackerproto.DHTRendezvousInfoHash()),
		Rows:            rows,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_ = homeTmpl.Execute(w, data)
}

func decodeLimitedJSON(body io.ReadCloser, maxBytes int64, dst any) error {
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > maxBytes {
		return errors.New("request body too large")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid json: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeRateLimit(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "15")
	writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
}

var homeTmpl = template.Must(template.New("home").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Name}} - OW-Tracker</title>
<style>
  :root { color-scheme: dark; }
  body { margin: 0; font-family: system-ui, -apple-system, sans-serif; background: #0b0f17; color: #e5edf8; }
  .wrap { max-width: 1020px; margin: 32px auto; padding: 0 20px; }
  h1 { margin: 0 0 8px; font-size: 24px; }
  .meta { color: #93a4bd; font-size: 13px; margin-bottom: 20px; line-height: 1.7; }
  .cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; margin-bottom: 22px; }
  .card { background: #131b29; border: 1px solid #223049; border-radius: 10px; padding: 14px 16px; }
  .card .k { font-size: 12px; color: #8da0bc; }
  .card .v { font-size: 22px; font-weight: 700; margin-top: 4px; color: #f6b23c; }
  table { width: 100%; border-collapse: collapse; background: #111827; border: 1px solid #223049; border-radius: 10px; overflow: hidden; }
  th, td { padding: 10px 12px; text-align: left; border-bottom: 1px solid #1e293b; font-size: 13px; }
  th { color: #93a4bd; background: #162033; }
  code { background: #1a2438; padding: 2px 6px; border-radius: 4px; font-size: 12px; }
  .badge { display: inline-block; background: #134e32; color: #7ef2b8; border: 1px solid #1f7a4e; padding: 1px 6px; border-radius: 999px; font-size: 11px; margin-left: 6px; }
  a { color: #67b8ff; text-decoration: none; }
  a:hover { text-decoration: underline; }
  .links { margin-top: 16px; font-size: 13px; color: #93a4bd; }
</style>
</head>
<body>
<div class="wrap">
  <h1>{{.Name}}</h1>
  <div class="meta">
    Master ID: <code>{{.MasterID}}</code> · Region: <code>{{.Region}}</code> · Uptime: <code>{{.Uptime}}</code><br>
    BEP-5 DHT Rendezvous: <code>{{.DHTInfoHash}}</code>
  </div>
  <div class="cards">
    <div class="card"><div class="k">Verified Online Servers / 已验活在线服务器</div><div class="v">{{.VerifiedServers}}</div></div>
    <div class="card"><div class="k">Healthy Peer Masters (PEX) / 健康邻居 Master</div><div class="v">{{.HealthyPeers}}</div></div>
  </div>
  <table>
    <thead><tr><th>Server Name / 服务器名称</th><th>Address / 连接地址</th><th>Region / 地区</th><th>Players / 人数</th><th>Version / 版本</th><th>Source / 源码公示</th></tr></thead>
    <tbody>
    {{range .Rows}}
      <tr>
        <td>{{.Name}}{{if .Verified}}<span class="badge">{{.Badge}}</span>{{end}}</td>
        <td><code>{{.Address}}</code></td>
        <td>{{.Region}}</td>
        <td>{{.Players}}</td>
        <td>{{.Version}}</td>
        <td><a href="{{.SourceURL}}" target="_blank" rel="noopener noreferrer">Source</a></td>
      </tr>
    {{else}}
      <tr><td colspan="6" style="text-align:center;color:#7e8fa8;padding:24px;">No verified live servers yet / 当前暂无已验活的在线游戏服务器</td></tr>
    {{end}}
    </tbody>
  </table>
  <div class="links">
    JSON API: <a href="/v1/info">/v1/info</a> · <a href="/v1/servers?include_masters=1">/v1/servers</a> · <a href="/v1/servers?format=openwatch">servers.json (OpenWatch Native / 原生格式)</a> · <a href="/v1/peers">/v1/peers</a>
  </div>
</div>
</body>
</html>`))
