// Package store manages verified game servers, withdrawal tombstones, peer Masters,
// TOFU endpoint locks, Sybil IP/subnet quotas, community verification badges, and rate limiting.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"ow-tracker/pkg/trackerproto"
)

var (
	ErrSeqStale          = errors.New("store: sequence number is stale or conflicted")
	ErrEndpointLocked    = errors.New("store: endpoint (ip:port) is locked by another active pub_key")
	ErrQuotaExceeded     = errors.New("store: per-IP or /24 server quota exceeded")
	ErrStoreFull         = errors.New("store: maximum server capacity reached")
	ErrCryptoOwnerFailed = errors.New("store: ServerInfo dir_pub does not match envelope pub_key")
)

// Config defines Store capacity and anti-abuse bounds.
type Config struct {
	MaxServers         int
	MaxServersPerIP    int
	MaxServersPer24    int
	MaxPeers           int
	MaxPeersPer24      int
	AllowPrivateURLs   bool
	StatePath          string // Optional atomic JSON snapshot file.
	TrustedKeysPath    string // Optional community verified-keys JSON file.
}

// DefaultConfig returns RFC-0001 recommended defaults.
func DefaultConfig() Config {
	return Config{
		MaxServers:      2000,
		MaxServersPerIP: 3,
		MaxServersPer24: 5,
		MaxPeers:        64,
		MaxPeersPer24:   2,
	}
}

// TrustedKeyEntry represents one community-verified server public key in trusted-keys.json.
type TrustedKeyEntry struct {
	PubKey string `json:"pub_key"`
	Label  string `json:"label,omitempty"`
}

type trustedKeysFile struct {
	Version int               `json:"version"`
	Keys    []TrustedKeyEntry `json:"keys"`
}

// ServerRecord is the internal stored state for a single game server identity.
type ServerRecord struct {
	ServerID       string                    `json:"server_id"`
	PubKey         string                    `json:"pub_key"`
	Envelope       trackerproto.SignedEnvelope   `json:"envelope"`
	Payload        trackerproto.GameServerPayload `json:"payload"`
	Verified       trackerproto.VerificationInfo `json:"verified"`
	EndpointKey    string                    `json:"endpoint_key"` // "<resolved_ip>:<signon_port>"
	LastSeenAt     int64                     `json:"last_seen_at"`
	DirectAnnounce bool                      `json:"direct_announce"`
	FailCount      int                       `json:"fail_count"`
}

// PeerRecord is the internal stored state for a neighbor Master Server.
type PeerRecord struct {
	MasterID    string                    `json:"master_id"`
	PubKey      string                    `json:"pub_key"`
	Envelope    trackerproto.SignedEnvelope   `json:"envelope"`
	Descriptor  trackerproto.MasterDescriptor `json:"descriptor"`
	LastOKAt    int64                     `json:"last_ok_at"`
	LastFailAt  int64                     `json:"last_fail_at"`
	FailCount   int                       `json:"fail_count"`
	Pinned      bool                      `json:"pinned,omitempty"`
}

// Store is a thread-safe directory state engine.
type Store struct {
	mu           sync.RWMutex
	cfg          Config
	servers      map[string]*ServerRecord // keyed by pub_key
	byShortID    map[string]string        // server_id -> pub_key
	endpointLock map[string]string        // "<ip>:<port>" -> pub_key
	peers        map[string]*PeerRecord   // keyed by pub_key
	peerByShort  map[string]string        // master_id -> pub_key
	trustedKeys  map[string]string        // pub_key -> label
	selfPubKey   string
}

// New creates a Store and loads any existing persisted snapshot or trusted-keys file.
func New(cfg Config, selfPubKey string) *Store {
	if cfg.MaxServers <= 0 {
		cfg.MaxServers = 2000
	}
	if cfg.MaxServersPerIP <= 0 {
		cfg.MaxServersPerIP = 3
	}
	if cfg.MaxServersPer24 <= 0 {
		cfg.MaxServersPer24 = 5
	}
	if cfg.MaxPeers <= 0 {
		cfg.MaxPeers = 64
	}
	if cfg.MaxPeersPer24 <= 0 {
		cfg.MaxPeersPer24 = 2
	}
	s := &Store{
		cfg:          cfg,
		servers:      make(map[string]*ServerRecord),
		byShortID:    make(map[string]string),
		endpointLock: make(map[string]string),
		peers:        make(map[string]*PeerRecord),
		peerByShort:  make(map[string]string),
		trustedKeys:  make(map[string]string),
		selfPubKey:   selfPubKey,
	}
	if cfg.TrustedKeysPath != "" {
		_ = s.ReloadTrustedKeys()
	}
	if cfg.StatePath != "" {
		_ = s.loadState()
	}
	return s
}

// ReloadTrustedKeys reloads the optional community verified-keys JSON file.
func (s *Store) ReloadTrustedKeys() error {
	if s.cfg.TrustedKeysPath == "" {
		return nil
	}
	raw, err := os.ReadFile(s.cfg.TrustedKeysPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var doc trustedKeysFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	next := make(map[string]string, len(doc.Keys))
	for _, k := range doc.Keys {
		pk := strings.TrimSpace(k.PubKey)
		if _, err := trackerproto.DecodePubKey(pk); err != nil {
			continue
		}
		label := trackerproto.SanitizeText(k.Label, 32)
		if label == "" {
			label = "Verified"
		}
		next[pk] = label
	}
	s.mu.Lock()
	s.trustedKeys = next
	// Refresh cached trust flags on existing servers.
	for pk, rec := range s.servers {
		if label, ok := next[pk]; ok {
			rec.Verified.CommunityTrust = true
			rec.Verified.CommunityLabel = label
		} else {
			rec.Verified.CommunityTrust = false
			rec.Verified.CommunityLabel = ""
		}
	}
	s.mu.Unlock()
	return nil
}

// SetTrustedKey programmatically adds or updates a community-trusted server public key.
func (s *Store) SetTrustedKey(pubKey, label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if label == "" {
		label = "Verified"
	}
	s.trustedKeys[pubKey] = label
	if rec, ok := s.servers[pubKey]; ok {
		rec.Verified.CommunityTrust = true
		rec.Verified.CommunityLabel = label
	}
}

// UpsertServer validates seq monotonicity, TOFU endpoint locks, Sybil quotas, and stores a
// verified game server announce or withdraw tombstone.
func (s *Store) UpsertServer(env trackerproto.SignedEnvelope, payload trackerproto.GameServerPayload, serverID string, ver trackerproto.VerificationInfo, direct bool, nowUnix int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked(nowUnix)

	existing := s.servers[env.PubKey]
	if existing != nil {
		if payload.Seq < existing.Payload.Seq {
			return ErrSeqStale
		}
		if payload.Seq == existing.Payload.Seq && env.PayloadB64 != existing.Envelope.PayloadB64 {
			return ErrSeqStale
		}
	}

	// Withdraw tombstone handling: mark inactive and release endpoint lock.
	if payload.Action == trackerproto.ActionWithdraw {
		if existing != nil && existing.EndpointKey != "" && s.endpointLock[existing.EndpointKey] == env.PubKey {
			delete(s.endpointLock, existing.EndpointKey)
		}
		rec := &ServerRecord{
			ServerID:       serverID,
			PubKey:         env.PubKey,
			Envelope:       env,
			Payload:        payload,
			Verified:       trackerproto.VerificationInfo{ProbeOK: false},
			LastSeenAt:     nowUnix,
			DirectAnnounce: direct,
		}
		s.servers[env.PubKey] = rec
		s.byShortID[serverID] = env.PubKey
		return nil
	}

	endpointKey := fmt.Sprintf("%s:%d", ver.ResolvedIP, payload.SignOnPort)

	// TOFU endpoint lock check (Mode 2 crypto binding overrides stale TOFU if cryptographically proven).
	if holder, locked := s.endpointLock[endpointKey]; locked && holder != env.PubKey {
		if ver.OwnershipBound == trackerproto.OwnershipCrypto {
			// New server proved cryptographic ownership via ServerInfo.dir_pub -> evict old holder lock.
			if oldRec := s.servers[holder]; oldRec != nil {
				oldRec.EndpointKey = ""
				oldRec.Verified.ProbeOK = false
			}
			delete(s.endpointLock, endpointKey)
		} else {
			return ErrEndpointLocked
		}
	}

	// Sybil quotas (only when adding a new pub_key or moving to a new IP).
	if existing == nil || existing.Verified.ResolvedIP != ver.ResolvedIP {
		if existing == nil && len(s.servers) >= s.cfg.MaxServers {
			return ErrStoreFull
		}
		ipCount := 0
		subCount := 0
		targetSub := trackerproto.Slash24Prefix(ver.ResolvedIP)
		for pk, rec := range s.servers {
			if pk == env.PubKey || rec.Payload.Action != trackerproto.ActionAnnounce || !rec.Verified.ProbeOK {
				continue
			}
			if rec.Verified.ResolvedIP == ver.ResolvedIP {
				ipCount++
			}
			if trackerproto.Slash24Prefix(rec.Verified.ResolvedIP) == targetSub {
				subCount++
			}
		}
		if ipCount >= s.cfg.MaxServersPerIP || subCount >= s.cfg.MaxServersPer24 {
			return ErrQuotaExceeded
		}
	}

	// Release old endpoint lock if server changed IP/port.
	if existing != nil && existing.EndpointKey != "" && existing.EndpointKey != endpointKey {
		if s.endpointLock[existing.EndpointKey] == env.PubKey {
			delete(s.endpointLock, existing.EndpointKey)
		}
	}

	if label, ok := s.trustedKeys[env.PubKey]; ok {
		ver.CommunityTrust = true
		ver.CommunityLabel = label
	}

	rec := &ServerRecord{
		ServerID:       serverID,
		PubKey:         env.PubKey,
		Envelope:       env,
		Payload:        payload,
		Verified:       ver,
		EndpointKey:    endpointKey,
		LastSeenAt:     nowUnix,
		DirectAnnounce: direct,
		FailCount:      0,
	}
	s.servers[env.PubKey] = rec
	s.byShortID[serverID] = env.PubKey
	if ver.ProbeOK {
		s.endpointLock[endpointKey] = env.PubKey
	}
	return nil
}

// MarkServerProbeResult updates periodic re-verification results for an existing server.
func (s *Store) MarkServerProbeResult(pubKey string, ver trackerproto.VerificationInfo, ok bool, nowUnix int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.servers[pubKey]
	if rec == nil || rec.Payload.Action != trackerproto.ActionAnnounce {
		return
	}
	if ok {
		ver.CommunityTrust = rec.Verified.CommunityTrust
		ver.CommunityLabel = rec.Verified.CommunityLabel
		ver.OwnershipBound = rec.Verified.OwnershipBound
		rec.Verified = ver
		rec.FailCount = 0
		return
	}
	rec.FailCount++
	if rec.FailCount >= 2 {
		rec.Verified.ProbeOK = false
		if rec.EndpointKey != "" && s.endpointLock[rec.EndpointKey] == pubKey {
			delete(s.endpointLock, rec.EndpointKey)
		}
	}
}

// ServerFilter specifies optional query filters for ListVerifiedServers.
type ServerFilter struct {
	Protocol     int
	HasProtocol  bool
	Region       string
	Tags         []string
	VerifiedOnly bool
	Limit        int
}

// ListVerifiedServers returns all active, verified, non-expired game servers sorted by
// community trust -> players desc -> server name asc.
func (s *Store) ListVerifiedServers(f ServerFilter, nowUnix int64) []trackerproto.VerifiedServerView {
	s.mu.Lock()
	s.pruneLocked(nowUnix)
	out := make([]trackerproto.VerifiedServerView, 0, len(s.servers))
	for _, rec := range s.servers {
		if rec.Payload.Action != trackerproto.ActionAnnounce || !rec.Verified.ProbeOK {
			continue
		}
		if f.VerifiedOnly && !rec.Verified.CommunityTrust {
			continue
		}
		if f.HasProtocol && rec.Verified.ServerProtocol != f.Protocol {
			continue
		}
		if f.Region != "" && !strings.EqualFold(rec.Payload.Region, f.Region) {
			continue
		}
		if len(f.Tags) > 0 && !hasAllTags(rec.Payload.Tags, f.Tags) {
			continue
		}
		out = append(out, trackerproto.VerifiedServerView{
			ServerID: rec.ServerID,
			Envelope: rec.Envelope,
			Verified: rec.Verified,
		})
	}
	s.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Verified.CommunityTrust != out[j].Verified.CommunityTrust {
			return out[i].Verified.CommunityTrust
		}
		if out[i].Verified.Players != out[j].Verified.Players {
			return out[i].Verified.Players > out[j].Verified.Players
		}
		return out[i].ServerID < out[j].ServerID
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out
}

// ListServersForReverify returns active announce records whose last probe is older than minAgeSec.
func (s *Store) ListServersForReverify(nowUnix, minAgeSec int64) []*ServerRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowUnix)
	var out []*ServerRecord
	for _, rec := range s.servers {
		if rec.Payload.Action != trackerproto.ActionAnnounce {
			continue
		}
		if nowUnix-rec.Verified.VerifiedAt >= minAgeSec {
			cp := *rec
			out = append(out, &cp)
		}
	}
	return out
}

// UpsertPeer validates and stores a neighbor Master Server descriptor.
func (s *Store) UpsertPeer(env trackerproto.SignedEnvelope, desc trackerproto.MasterDescriptor, masterID string, healthy bool, pinned bool, nowUnix int64) bool {
	if env.PubKey == s.selfPubKey {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowUnix)

	if existing := s.peers[env.PubKey]; existing != nil {
		if desc.Seq < existing.Descriptor.Seq {
			return false
		}
		existing.Envelope = env
		existing.Descriptor = desc
		if pinned {
			existing.Pinned = true
		}
		if healthy {
			existing.LastOKAt = nowUnix
			existing.FailCount = 0
		}
		return true
	}

	if len(s.peers) >= s.cfg.MaxPeers {
		// Evict the oldest unhealthy non-pinned peer if possible.
		var evictKey string
		var evictScore int64 = 1<<62 - 1
		for pk, pr := range s.peers {
			if pr.Pinned {
				continue
			}
			score := pr.LastOKAt - int64(pr.FailCount)*3600
			if score < evictScore {
				evictScore = score
				evictKey = pk
			}
		}
		if evictKey == "" {
			return false
		}
		delete(s.peerByShort, s.peers[evictKey].MasterID)
		delete(s.peers, evictKey)
	}

	rec := &PeerRecord{
		MasterID:   masterID,
		PubKey:     env.PubKey,
		Envelope:   env,
		Descriptor: desc,
		Pinned:     pinned,
	}
	if healthy {
		rec.LastOKAt = nowUnix
	}
	s.peers[env.PubKey] = rec
	s.peerByShort[masterID] = env.PubKey
	return true
}

// MarkPeerResult updates health stats for a peer Master after a Gossip or /v1/info call.
func (s *Store) MarkPeerResult(pubKey string, ok bool, nowUnix int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pr := s.peers[pubKey]
	if pr == nil {
		return
	}
	if ok {
		pr.LastOKAt = nowUnix
		pr.FailCount = 0
	} else {
		pr.LastFailAt = nowUnix
		pr.FailCount++
	}
}

// SampleHealthyPeers returns up to limit randomly sampled healthy peer Master envelopes.
func (s *Store) SampleHealthyPeers(limit int, nowUnix int64) []trackerproto.SignedEnvelope {
	s.mu.Lock()
	s.pruneLocked(nowUnix)
	candidates := make([]trackerproto.SignedEnvelope, 0, len(s.peers))
	for _, pr := range s.peers {
		if pr.FailCount >= 3 {
			continue
		}
		candidates = append(candidates, pr.Envelope)
	}
	s.mu.Unlock()

	rand.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
	if limit > 0 && len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}

// ListPeersForGossip returns up to limit random peers to sync with (including newly added ones).
func (s *Store) ListPeersForGossip(limit int, nowUnix int64) []PeerRecord {
	s.mu.Lock()
	s.pruneLocked(nowUnix)
	out := make([]PeerRecord, 0, len(s.peers))
	for _, pr := range s.peers {
		// Back off heavily failing peers unless pinned.
		if !pr.Pinned && pr.FailCount >= 6 && nowUnix-pr.LastFailAt < 600 {
			continue
		}
		out = append(out, *pr)
	}
	s.mu.Unlock()

	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// BuildDigests returns compact shortID -> seq maps for POST /v1/gossip/diff.
func (s *Store) BuildDigests(nowUnix int64) (servers map[string]uint64, masters map[string]uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowUnix)
	servers = make(map[string]uint64, len(s.servers))
	for _, rec := range s.servers {
		if rec.Payload.Action == trackerproto.ActionWithdraw || rec.Verified.ProbeOK {
			servers[rec.ServerID] = rec.Payload.Seq
		}
	}
	masters = make(map[string]uint64, len(s.peers))
	for _, pr := range s.peers {
		if pr.FailCount < 3 {
			masters[pr.MasterID] = pr.Descriptor.Seq
		}
	}
	return servers, masters
}

// ComputeDiff compares a remote digest against local state and returns newer envelopes to send
// plus shortIDs that the remote has newer versions of.
func (s *Store) ComputeDiff(remoteServers, remoteMasters map[string]uint64, maxServers, maxMasters int, nowUnix int64) (
	sendServers []trackerproto.SignedEnvelope,
	sendMasters []trackerproto.SignedEnvelope,
	needServers []string,
	needMasters []string,
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowUnix)

	for _, rec := range s.servers {
		if rec.Payload.Action != trackerproto.ActionWithdraw && !rec.Verified.ProbeOK {
			continue
		}
		rSeq := remoteServers[rec.ServerID]
		if rec.Payload.Seq > rSeq && len(sendServers) < maxServers {
			sendServers = append(sendServers, rec.Envelope)
		}
	}
	for sid, rSeq := range remoteServers {
		pk, ok := s.byShortID[sid]
		if !ok || s.servers[pk] == nil || rSeq > s.servers[pk].Payload.Seq {
			if len(needServers) < maxServers {
				needServers = append(needServers, sid)
			}
		}
	}

	for _, pr := range s.peers {
		if pr.FailCount >= 3 {
			continue
		}
		rSeq := remoteMasters[pr.MasterID]
		if pr.Descriptor.Seq > rSeq && len(sendMasters) < maxMasters {
			sendMasters = append(sendMasters, pr.Envelope)
		}
	}
	for mid, rSeq := range remoteMasters {
		if mid == trackerproto.ShortIDFromPubKeyBytes([]byte(s.selfPubKey)) {
			continue
		}
		pk, ok := s.peerByShort[mid]
		if !ok || s.peers[pk] == nil || rSeq > s.peers[pk].Descriptor.Seq {
			if len(needMasters) < maxMasters {
				needMasters = append(needMasters, mid)
			}
		}
	}
	return sendServers, sendMasters, needServers, needMasters
}

// GetEnvelopesByShortIDs retrieves stored server/peer envelopes matching requested shortIDs.
func (s *Store) GetEnvelopesByShortIDs(serverIDs, masterIDs []string, nowUnix int64) (servers []trackerproto.SignedEnvelope, masters []trackerproto.SignedEnvelope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowUnix)
	for _, sid := range serverIDs {
		if pk, ok := s.byShortID[sid]; ok {
			if rec := s.servers[pk]; rec != nil && (rec.Payload.Action == trackerproto.ActionWithdraw || rec.Verified.ProbeOK) {
				servers = append(servers, rec.Envelope)
			}
		}
	}
	for _, mid := range masterIDs {
		if pk, ok := s.peerByShort[mid]; ok {
			if pr := s.peers[pk]; pr != nil && pr.FailCount < 3 {
				masters = append(masters, pr.Envelope)
			}
		}
	}
	return servers, masters
}

// Stats returns counts of active verified servers and healthy peer masters.
func (s *Store) Stats(nowUnix int64) (verifiedServers int, healthyPeers int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowUnix)
	for _, rec := range s.servers {
		if rec.Payload.Action == trackerproto.ActionAnnounce && rec.Verified.ProbeOK {
			verifiedServers++
		}
	}
	for _, pr := range s.peers {
		if pr.FailCount < 3 {
			healthyPeers++
		}
	}
	return verifiedServers, healthyPeers
}

// SaveState atomically persists current peers and servers to StatePath (if configured).
func (s *Store) SaveState() error {
	if s.cfg.StatePath == "" {
		return nil
	}
	type snapshot struct {
		Version int             `json:"version"`
		SavedAt int64           `json:"saved_at"`
		Peers   []*PeerRecord   `json:"peers"`
		Servers []*ServerRecord `json:"servers"`
	}
	s.mu.Lock()
	now := time.Now().Unix()
	s.pruneLocked(now)
	snap := snapshot{Version: 1, SavedAt: now}
	for _, pr := range s.peers {
		cp := *pr
		snap.Peers = append(snap.Peers, &cp)
	}
	for _, sr := range s.servers {
		cp := *sr
		snap.Servers = append(snap.Servers, &cp)
	}
	s.mu.Unlock()

	if dir := filepath.Dir(s.cfg.StatePath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.cfg.StatePath + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.cfg.StatePath)
}

func (s *Store) loadState() error {
	raw, err := os.ReadFile(s.cfg.StatePath)
	if err != nil {
		return err
	}
	type snapshot struct {
		Version int             `json:"version"`
		Peers   []*PeerRecord   `json:"peers"`
		Servers []*ServerRecord `json:"servers"`
	}
	var snap snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, pr := range snap.Peers {
		if pr == nil || pr.PubKey == s.selfPubKey {
			continue
		}
		if desc, mid, err := trackerproto.VerifyMasterDescriptor(pr.Envelope, now, s.cfg.AllowPrivateURLs); err == nil {
			s.UpsertPeer(pr.Envelope, desc, mid, pr.FailCount == 0, pr.Pinned, now)
		}
	}
	for _, sr := range snap.Servers {
		if sr == nil {
			continue
		}
		if p, sid, err := trackerproto.VerifyGameServer(sr.Envelope, now, false); err == nil {
			_ = s.UpsertServer(sr.Envelope, p, sid, sr.Verified, sr.DirectAnnounce, now)
		}
	}
	return nil
}

func (s *Store) pruneLocked(nowUnix int64) {
	for pk, rec := range s.servers {
		if nowUnix >= rec.Payload.ExpiresAt {
			if rec.EndpointKey != "" && s.endpointLock[rec.EndpointKey] == pk {
				delete(s.endpointLock, rec.EndpointKey)
			}
			delete(s.byShortID, rec.ServerID)
			delete(s.servers, pk)
		}
	}
	for pk, pr := range s.peers {
		if pr.Pinned {
			continue
		}
		if nowUnix >= pr.Descriptor.ExpiresAt || (pr.FailCount >= 10 && nowUnix-pr.LastFailAt > 43200) {
			delete(s.peerByShort, pr.MasterID)
			delete(s.peers, pk)
		}
	}
}

func hasAllTags(have, want []string) bool {
	set := make(map[string]bool, len(have))
	for _, t := range have {
		set[strings.ToLower(t)] = true
	}
	for _, w := range want {
		if !set[strings.ToLower(strings.TrimSpace(w))] {
			return false
		}
	}
	return true
}

// RateLimiter implements a lightweight per-IP token bucket limiter with periodic cleanup.
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*bucket
	lastGC  time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter creates a per-key token bucket limiter (perMinute requests/min, burst capacity).
func NewRateLimiter(perMinute int, burst int) *RateLimiter {
	if perMinute <= 0 {
		perMinute = 60
	}
	if burst <= 0 {
		burst = max(perMinute/4, 2)
	}
	return &RateLimiter{
		rate:    float64(perMinute) / 60.0,
		burst:   float64(burst),
		buckets: make(map[string]*bucket),
		lastGC:  time.Now(),
	}
}

// Allow reports whether key is permitted to perform one request now.
func (rl *RateLimiter) Allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	if now.Sub(rl.lastGC) > 2*time.Minute {
		for k, b := range rl.buckets {
			if now.Sub(b.last) > 5*time.Minute {
				delete(rl.buckets, k)
			}
		}
		rl.lastGC = now
	}
	b, ok := rl.buckets[key]
	if !ok {
		rl.buckets[key] = &bucket{tokens: rl.burst - 1, last: now}
		return true
	}
	elapsed := now.Sub(b.last).Seconds()
	b.tokens = min(rl.burst, b.tokens+elapsed*rl.rate)
	b.last = now
	if b.tokens < 1.0 {
		return false
	}
	b.tokens -= 1.0
	return true
}
