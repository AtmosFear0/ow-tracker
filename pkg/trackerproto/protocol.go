// Package trackerproto defines the wire types, Ed25519 signed envelopes, and validation rules
// for the decentralized OpenWatch Master Server & Discovery Protocol (RFC-0001 / ow-tracker-v1).
package trackerproto

import "crypto/sha1"

const (
	// ProtocolVersion is the envelope and payload schema version.
	ProtocolVersion = 1

	// Domain separation prefixes for Ed25519 signatures.
	DomainServer = "ow-tracker-v1:server:"
	DomainMaster = "ow-tracker-v1:master:"

	// Game server announce actions.
	ActionAnnounce = "announce"
	ActionWithdraw = "withdraw"

	// Ownership binding modes reported by a Master Server.
	OwnershipCrypto     = "crypto"
	OwnershipTOFU       = "tofu"
	OwnershipGossipOnly = "gossip-only"

	// Master peer sources in client masters.json.
	SourcePinned = "pinned"
	SourceUser   = "user"
	SourcePEX    = "pex"
	SourceDHT    = "dht"

	// Default OpenWatch server ports.
	DefaultSignOnPort = 13726
	DefaultLobbyPort  = 13724
	DefaultGamePort   = 13730

	// Default Master Server ports.
	DefaultMasterHTTPPort = 13739
	DefaultDHTHTTPPort    = 13740
	DefaultDHTUDPPort     = 13741

	// Protocol bounds and limits.
	MaxServerPayloadBytes = 2048
	MaxMasterPayloadBytes = 4096
	MaxClockSkewSec       = 120
	MaxServerTTLSec       = 360
	DefaultServerTTLSec   = 300
	DefaultWithdrawTTLSec = 120
	MaxMasterTTLSec       = 86400
	DefaultMasterTTLSec   = 3600

	MaxNameRunes        = 64
	MaxDescriptionRunes = 160
	MaxRegionRunes      = 32
	MaxSourceURLRunes   = 256
	MaxTags             = 8
	MaxTagRunes         = 24
	MaxMasterURLs       = 4
	MaxCapabilities     = 16
	MaxPlayersCap       = 4096

	// OpenWatch Launcher native servers.json constraints.
	OpenWatchServersVersion = 1
	MaxOpenWatchServers     = 64
	MaxOpenWatchServersSize = 64 << 10
	MaxOpenWatchLabelRunes  = 64

	// BEP-5 Mainline DHT rendezvous string.
	DHTRendezvousString = "ow-tracker:master:v1"
)

// DHTRendezvousInfoHash returns the 20-byte SHA-1 info_hash for BEP-5 Mainline DHT discovery:
// SHA-1("ow-tracker:master:v1") == c668eafba6898d105a29557385554548a24532e9.
func DHTRendezvousInfoHash() [20]byte {
	return sha1.Sum([]byte(DHTRendezvousString))
}

// SignedEnvelope wraps exact UTF-8 JSON payload bytes with an Ed25519 signature so that
// multi-hop Gossip forwarding never suffers from JSON re-serialization drift.
type SignedEnvelope struct {
	V          int    `json:"v"`
	PubKey     string `json:"pub_key"`
	PayloadB64 string `json:"payload_b64"`
	Sig        string `json:"sig"`
}

// GameServerPayload is the inner payload signed by a game server (or its announcer).
type GameServerPayload struct {
	V                int      `json:"v"`
	Action           string   `json:"action"`
	Seq              uint64   `json:"seq"`
	IssuedAt         int64    `json:"issued_at"`
	ExpiresAt        int64    `json:"expires_at"`
	Address          string   `json:"address"`
	SignOnPort       uint16   `json:"signon_port"`
	LobbyPort        uint16   `json:"lobby_port,omitempty"`
	GamePort         uint16   `json:"game_port,omitempty"`
	Name             string   `json:"name"`
	Region           string   `json:"region"`
	Description      string   `json:"description,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	MaxPlayers       int      `json:"max_players,omitempty"`
	SourceURL        string   `json:"source_url"`
	IntegrityMode    string   `json:"integrity_mode,omitempty"`
	PasswordRequired bool     `json:"password_required,omitempty"`
	VoiceEnabled     bool     `json:"voice_enabled,omitempty"`
}

// VerificationInfo holds independent observations made by a Master Server probing the game server.
type VerificationInfo struct {
	VerifiedAt      int64  `json:"verified_at"`
	ProbeOK         bool   `json:"probe_ok"`
	OwnershipBound  string `json:"ownership_bound"`
	ResolvedIP      string `json:"resolved_ip"`
	LobbyPort       uint16 `json:"lobby_port,omitempty"`
	Players         int    `json:"players"`
	HasPlayers      bool   `json:"has_players"`
	ServerVersion   string `json:"server_version,omitempty"`
	ServerCommit    string `json:"server_commit,omitempty"`
	ServerProtocol  int    `json:"server_protocol,omitempty"`
	RTTMs           int64  `json:"rtt_ms"`
	SourceURLOK     bool   `json:"source_url_ok,omitempty"`
	CommunityTrust  bool   `json:"community_verified,omitempty"`
	CommunityLabel  string `json:"community_label,omitempty"`
}

// VerifiedServerView is returned by GET /v1/servers.
type VerifiedServerView struct {
	ServerID string           `json:"server_id"`
	Envelope SignedEnvelope   `json:"envelope"`
	Verified VerificationInfo `json:"verified"`
}

// MasterDescriptor is the inner payload signed by a Master Server.
type MasterDescriptor struct {
	V            int      `json:"v"`
	Seq          uint64   `json:"seq"`
	IssuedAt     int64    `json:"issued_at"`
	ExpiresAt    int64    `json:"expires_at"`
	URLs         []string `json:"urls"`
	DHTPort      uint16   `json:"dht_port,omitempty"`
	Name         string   `json:"name"`
	Region       string   `json:"region,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	MaxServers   int      `json:"max_servers,omitempty"`
}

// MasterInfoResponse is returned by GET /v1/info.
type MasterInfoResponse struct {
	MasterID string         `json:"master_id"`
	Envelope SignedEnvelope `json:"envelope"`
	Stats    MasterStats    `json:"stats"`
}

// MasterStats summarizes live runtime counts for a Master Server.
type MasterStats struct {
	VerifiedServers int   `json:"verified_servers"`
	HealthyPeers    int   `json:"healthy_peers"`
	UptimeSec       int64 `json:"uptime_sec"`
}

// MyIPResponse is returned by GET /v1/myip.
type MyIPResponse struct {
	IP string `json:"ip"`
}

// AnnounceResponse is returned by POST /v1/announce.
type AnnounceResponse struct {
	Status          string            `json:"status"`
	ServerID        string            `json:"server_id"`
	Seq             uint64            `json:"seq"`
	NextAnnounceSec int               `json:"next_announce_sec,omitempty"`
	ExpiresAt       int64             `json:"expires_at,omitempty"`
	Verified        *VerificationInfo `json:"verified,omitempty"`
}

// ServersResponse is returned by GET /v1/servers (format=json).
type ServersResponse struct {
	GeneratedAt int64                `json:"generated_at"`
	MasterID    string               `json:"master_id"`
	Servers     []VerifiedServerView `json:"servers"`
	Masters     []SignedEnvelope     `json:"masters,omitempty"`
}

// PeersResponse is returned by GET /v1/peers.
type PeersResponse struct {
	GeneratedAt int64            `json:"generated_at"`
	Peers       []SignedEnvelope `json:"peers"`
}

// GossipDiffRequest is sent to POST /v1/gossip/diff.
type GossipDiffRequest struct {
	Sender        SignedEnvelope    `json:"sender"`
	ServersDigest map[string]uint64 `json:"servers_digest"`
	MastersDigest map[string]uint64 `json:"masters_digest"`
	PushServers   []SignedEnvelope  `json:"push_servers,omitempty"`
	PushMasters   []SignedEnvelope  `json:"push_masters,omitempty"`
}

// GossipDiffResponse is returned by POST /v1/gossip/diff.
type GossipDiffResponse struct {
	Sender      SignedEnvelope   `json:"sender"`
	Servers     []SignedEnvelope `json:"servers,omitempty"`
	Masters     []SignedEnvelope `json:"masters,omitempty"`
	NeedServers []string         `json:"need_servers,omitempty"`
	NeedMasters []string         `json:"need_masters,omitempty"`
}

// OpenWatchServerEntry matches cmd/openwatch/launcher_servers_windows.go externalServerEntry.
type OpenWatchServerEntry struct {
	Address string `json:"address"`
	Label   string `json:"label"`
}

// OpenWatchServersFile matches OpenWatchLauncher.exe's native servers.json (version 1).
type OpenWatchServersFile struct {
	Version int                    `json:"version"`
	Servers []OpenWatchServerEntry `json:"servers"`
}

// ClientMasterEntry is one Master Server entry persisted in a player's masters.json.
type ClientMasterEntry struct {
	URL          string `json:"url"`
	PubKey       string `json:"pub_key,omitempty"`
	Source       string `json:"source"`
	Priority     int    `json:"priority"`
	LastOK       int64  `json:"last_ok,omitempty"`
	LastFail     int64  `json:"last_fail,omitempty"`
	FailCount    int    `json:"fail_count,omitempty"`
	EWMARTTMs    int64  `json:"ewma_rtt_ms,omitempty"`
	BackoffUntil int64  `json:"backoff_until,omitempty"`
}

// ClientMastersFile is the player-side masters.json persistence schema.
type ClientMastersFile struct {
	Version   int                 `json:"version"`
	UpdatedAt int64               `json:"updated_at"`
	Masters   []ClientMasterEntry `json:"masters"`
}
