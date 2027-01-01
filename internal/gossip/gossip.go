// Package gossip implements Master-to-Master anti-entropy diff synchronization,
// bounded async independent verification of gossiped game servers, and periodic re-verification.
package gossip

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"ow-tracker/internal/probe"
	"ow-tracker/internal/store"
	"ow-tracker/pkg/trackerproto"
)

// Config tunes Gossip cadence and verification workers.
type Config struct {
	Interval         time.Duration // Periodic Gossip sync cadence (default 45s).
	ReverifyInterval time.Duration // Re-probe admitted servers older than this (default 120s).
	Fanout           int           // Number of random peers synced per round (default 3).
	VerifyWorkers    int           // Concurrent async probe workers for gossiped servers (default 8).
	VerifyQueueSize  int           // Bounded async verification queue (default 256).
	AllowPrivate     bool          // Allow private IPs/URLs (tests/LAN only).
}

type verifyJob struct {
	env      trackerproto.SignedEnvelope
	payload  trackerproto.GameServerPayload
	serverID string
}

// Engine coordinates Master-to-Master Gossip sync, seed bootstrapping, and async server verification.
type Engine struct {
	cfg           Config
	store         *store.Store
	prober        *probe.Prober
	selfEnvelope  func() trackerproto.SignedEnvelope
	httpClient    *http.Client
	verifyCh      chan verifyJob
	logger        *log.Logger

	cooldownMu    sync.Mutex
	probeCooldown map[string]time.Time
}

// New creates a Gossip Engine.
func New(cfg Config, st *store.Store, pr *probe.Prober, selfEnvFn func() trackerproto.SignedEnvelope, logger *log.Logger) *Engine {
	if cfg.Interval <= 0 {
		cfg.Interval = 45 * time.Second
	}
	if cfg.ReverifyInterval <= 0 {
		cfg.ReverifyInterval = 120 * time.Second
	}
	if cfg.Fanout <= 0 {
		cfg.Fanout = 3
	}
	if cfg.VerifyWorkers <= 0 {
		cfg.VerifyWorkers = 8
	}
	if cfg.VerifyQueueSize <= 0 {
		cfg.VerifyQueueSize = 256
	}
	if logger == nil {
		logger = log.Default()
	}

	e := &Engine{
		cfg:           cfg,
		store:         st,
		prober:        pr,
		selfEnvelope:  selfEnvFn,
		verifyCh:      make(chan verifyJob, cfg.VerifyQueueSize),
		logger:        logger,
		probeCooldown: make(map[string]time.Time),
	}

	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ip, err := pr.ResolvePublicIPv4(ctx, host)
			if err != nil {
				return nil, err
			}
			return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port))
		},
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 6 * time.Second,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
	}
	e.httpClient = &http.Client{
		Transport: tr,
		Timeout:   8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return errors.New("redirects disabled for gossip")
		},
	}
	return e
}

// Start launches background verification workers, periodic Gossip sync, and periodic re-verification.
func (e *Engine) Start(ctx context.Context, seedURLs []string) {
	for i := 0; i < e.cfg.VerifyWorkers; i++ {
		go e.verifyWorker(ctx)
	}
	if len(seedURLs) > 0 {
		go func() {
			e.BootstrapSeeds(ctx, seedURLs)
			e.SyncOnce(ctx)
		}()
	}
	go e.gossipLoop(ctx)
	go e.reverifyLoop(ctx)
}

// BootstrapSeeds fetches /v1/info and /v1/peers from configured seed Master URLs and pins them.
func (e *Engine) BootstrapSeeds(ctx context.Context, seedURLs []string) {
	now := time.Now().Unix()
	for _, raw := range seedURLs {
		base, err := trackerproto.NormalizeMasterBaseURL(raw, e.cfg.AllowPrivate)
		if err != nil {
			e.logger.Printf("gossip: skip invalid seed %q: %v", raw, err)
			continue
		}
		if err := e.fetchAndAdmitPeer(ctx, base, true, now); err != nil {
			e.logger.Printf("gossip: seed %s unreachable: %v", base, err)
		}
	}
}

func (e *Engine) fetchAndAdmitPeer(ctx context.Context, baseURL string, pinned bool, nowUnix int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/info", nil)
	if err != nil {
		return err
	}
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	var info trackerproto.MasterInfoResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
		return err
	}
	desc, mid, err := trackerproto.VerifyMasterDescriptor(info.Envelope, nowUnix, e.cfg.AllowPrivate)
	if err != nil {
		return err
	}
	e.store.UpsertPeer(info.Envelope, desc, mid, true, pinned, nowUnix)
	return nil
}

// EnqueueServer validates a gossiped SignedEnvelope and either records a withdraw tombstone
// immediately or queues an announce record for independent active callback verification.
func (e *Engine) EnqueueServer(env trackerproto.SignedEnvelope, nowUnix int64) bool {
	payload, serverID, err := trackerproto.VerifyGameServer(env, nowUnix, false)
	if err != nil {
		return false
	}
	if payload.Action == trackerproto.ActionWithdraw {
		_ = e.store.UpsertServer(env, payload, serverID, trackerproto.VerificationInfo{}, false, nowUnix)
		return true
	}
	select {
	case e.verifyCh <- verifyJob{env: env, payload: payload, serverID: serverID}:
		return true
	default:
		return false
	}
}

// AdmitPeerEnvelope verifies and admits a neighbor Master descriptor learned via Gossip or PEX.
func (e *Engine) AdmitPeerEnvelope(env trackerproto.SignedEnvelope, healthy bool, nowUnix int64) bool {
	desc, mid, err := trackerproto.VerifyMasterDescriptor(env, nowUnix, e.cfg.AllowPrivate)
	if err != nil {
		return false
	}
	return e.store.UpsertPeer(env, desc, mid, healthy, false, nowUnix)
}

// SyncOnce executes one Gossip round against up to Fanout random peers.
func (e *Engine) SyncOnce(ctx context.Context) {
	now := time.Now().Unix()
	peers := e.store.ListPeersForGossip(e.cfg.Fanout, now)
	var wg sync.WaitGroup
	for _, peer := range peers {
		wg.Add(1)
		go func(pr store.PeerRecord) {
			defer wg.Done()
			e.syncWithPeer(ctx, pr)
		}(peer)
	}
	wg.Wait()
}

func (e *Engine) syncWithPeer(ctx context.Context, pr store.PeerRecord) {
	now := time.Now().Unix()
	sDigest, mDigest := e.store.BuildDigests(now)
	reqBody := trackerproto.GossipDiffRequest{
		Sender:        e.selfEnvelope(),
		ServersDigest: sDigest,
		MastersDigest: mDigest,
	}

	var respDoc trackerproto.GossipDiffResponse
	var usedURL string
	ok := false
	for _, u := range pr.Descriptor.URLs {
		if err := e.postJSON(ctx, u+"/v1/gossip/diff", reqBody, &respDoc); err == nil {
			usedURL = u
			ok = true
			break
		}
	}
	e.store.MarkPeerResult(pr.PubKey, ok, time.Now().Unix())
	if !ok {
		return
	}

	now = time.Now().Unix()
	if respDoc.Sender.PubKey != "" {
		e.AdmitPeerEnvelope(respDoc.Sender, true, now)
	}
	for _, mEnv := range respDoc.Masters {
		e.AdmitPeerEnvelope(mEnv, false, now)
	}
	for _, sEnv := range respDoc.Servers {
		e.EnqueueServer(sEnv, now)
	}

	// If peer needs newer items we have, push them in a follow-up diff request.
	if len(respDoc.NeedServers) > 0 || len(respDoc.NeedMasters) > 0 {
		pushS, pushM := e.store.GetEnvelopesByShortIDs(respDoc.NeedServers, respDoc.NeedMasters, now)
		if len(pushS) > 0 || len(pushM) > 0 {
			pushReq := trackerproto.GossipDiffRequest{
				Sender:      e.selfEnvelope(),
				PushServers: pushS,
				PushMasters: pushM,
			}
			var ignored trackerproto.GossipDiffResponse
			_ = e.postJSON(ctx, usedURL+"/v1/gossip/diff", pushReq, &ignored)
		}
	}
}

func (e *Engine) postJSON(ctx context.Context, url string, in any, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(out)
}

func (e *Engine) gossipLoop(ctx context.Context) {
	ticker := time.NewTicker(e.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.SyncOnce(ctx)
		}
	}
}

func (e *Engine) reverifyLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now().Unix()
			recs := e.store.ListServersForReverify(now, int64(e.cfg.ReverifyInterval.Seconds()))
			for _, rec := range recs {
				if ctx.Err() != nil {
					return
				}
				res, err := e.prober.ProbeGameServer(ctx, rec.Payload.Address, rec.Payload.LobbyPort, rec.Payload.SourceURL)
				if err != nil {
					e.store.MarkServerProbeResult(rec.PubKey, trackerproto.VerificationInfo{}, false, time.Now().Unix())
					continue
				}
				ver := BuildVerificationInfo(rec.PubKey, res, rec.Verified.OwnershipBound, time.Now().Unix())
				e.store.MarkServerProbeResult(rec.PubKey, ver, true, time.Now().Unix())
			}
		}
	}
}

func (e *Engine) verifyWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-e.verifyCh:
			e.handleVerifyJob(ctx, job)
		}
	}
}

func (e *Engine) handleVerifyJob(ctx context.Context, job verifyJob) {
	if !e.allowProbeTarget(job.payload.Address) {
		return
	}
	res, err := e.prober.ProbeGameServer(ctx, job.payload.Address, job.payload.LobbyPort, job.payload.SourceURL)
	if err != nil {
		return
	}
	ownership := trackerproto.OwnershipTOFU
	if res.ServerInfo.DirPub != "" {
		if res.ServerInfo.DirPub != job.env.PubKey {
			return
		}
		ownership = trackerproto.OwnershipCrypto
	}
	now := time.Now().Unix()
	ver := BuildVerificationInfo(job.env.PubKey, res, ownership, now)
	_ = e.store.UpsertServer(job.env, job.payload, job.serverID, ver, false, now)
}

func (e *Engine) allowProbeTarget(address string) bool {
	key := strings.ToLower(strings.TrimSpace(address))
	e.cooldownMu.Lock()
	defer e.cooldownMu.Unlock()
	now := time.Now()
	if len(e.probeCooldown) > 4096 {
		for k, t := range e.probeCooldown {
			if now.Sub(t) > 2*time.Minute {
				delete(e.probeCooldown, k)
			}
		}
	}
	if last, ok := e.probeCooldown[key]; ok && now.Sub(last) < 10*time.Second {
		return false
	}
	e.probeCooldown[key] = now
	return true
}

// BuildVerificationInfo converts a probe.Result into trackerproto.VerificationInfo.
func BuildVerificationInfo(pubKey string, res probe.Result, ownership string, nowUnix int64) trackerproto.VerificationInfo {
	return trackerproto.VerificationInfo{
		VerifiedAt:     nowUnix,
		ProbeOK:        true,
		OwnershipBound: ownership,
		ResolvedIP:     res.ResolvedIP,
		LobbyPort:      res.LobbyPort,
		Players:        res.LobbyStatus.Players,
		HasPlayers:     res.LobbyStatus.HasPlayers,
		ServerVersion:  res.ServerInfo.Version,
		ServerCommit:   res.ServerInfo.Commit,
		ServerProtocol: res.ServerInfo.Protocol,
		RTTMs:          res.TotalLatencyMs,
		SourceURLOK:    res.SourceURLOK,
	}
}

// Unused import guard for netip in case helper is needed later.
var _ = netip.Addr{}
