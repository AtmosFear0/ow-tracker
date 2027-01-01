// Command ow-announcer is an external, zero-invasion companion / OpenWatch Add-on
// that registers a running OpenWatch server with multiple Master Servers (Multi-Tracker),
// discovers backup Masters via PEX, and sends signed withdraw tombstones on shutdown.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"ow-tracker/internal/probe"
	"ow-tracker/pkg/trackerproto"
)

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	var (
		mastersRaw       = flag.String("masters", envOr("OW_TRACKER_MASTERS", ""), "comma-separated Master Server base URLs (up to 5 active)")
		address          = flag.String("address", envOr("OW_TRACKER_ADDRESS", ""), "public host:port of your OpenWatch server (if empty, auto-detects public IP via /v1/myip)")
		signOnPort       = flag.Int("signon-port", trackerproto.DefaultSignOnPort, "OpenWatch sign-on TCP port")
		lobbyPort        = flag.Int("lobby-port", trackerproto.DefaultLobbyPort, "OpenWatch lobby TCP port")
		gamePort         = flag.Int("game-port", trackerproto.DefaultGamePort, "OpenWatch game UDP port")
		name             = flag.String("name", envOr("OW_TRACKER_NAME", ""), "server display name (1..64 chars)")
		region           = flag.String("region", envOr("OW_TRACKER_REGION", "global"), "region tag (e.g. ap-east, eu-central, na-west)")
		description      = flag.String("description", envOr("OW_TRACKER_DESC", ""), "short server description (<=160 chars)")
		tagsRaw          = flag.String("tags", envOr("OW_TRACKER_TAGS", ""), "comma-separated tags (e.g. 6v6,casual)")
		maxPlayers       = flag.Int("max-players", 0, "optional advertised max players")
		sourceURL        = flag.String("source-url", envOr("OW_TRACKER_SOURCE_URL", ""), "public http(s) URL of your OpenWatch Corresponding Source (required)")
		integrityMode    = flag.String("integrity", envOr("OW_TRACKER_INTEGRITY", "enforce"), "integrity policy hint: enforce, log, or off")
		passwordRequired = flag.Bool("password-required", false, "whether server requires an invite/signup code")
		voiceEnabled     = flag.Bool("voice", false, "whether built-in voice server is enabled")
		identityPath     = flag.String("identity", envOr("OW_TRACKER_IDENTITY", "./tracker_identity.key"), "path to persistent Ed25519 identity key")
		interval         = flag.Duration("interval", 90*time.Second, "heartbeat announce interval")
		ttlSec           = flag.Int("ttl", trackerproto.DefaultServerTTLSec, "record TTL in seconds (<=360)")
		localCheck       = flag.Bool("local-check", true, "verify local OpenWatch server responds on 127.0.0.1:<signon-port> before announcing")
		allowPrivate     = flag.Bool("allow-private", false, "allow private/loopback URLs (for local LAN or testing ONLY)")
		once             = flag.Bool("once", false, "send one announce round and exit (without withdraw)")
	)
	flag.Parse()

	logger := log.New(os.Stdout, "[ow-announcer] ", log.LstdFlags)

	seeds := parseMasters(*mastersRaw, *allowPrivate, logger)
	if len(seeds) == 0 {
		logger.Fatal("at least one Master Server URL is required via --masters or OW_TRACKER_MASTERS")
	}
	if strings.TrimSpace(*name) == "" {
		logger.Fatal("--name (or OW_TRACKER_NAME) is required")
	}
	if strings.TrimSpace(*sourceURL) == "" {
		logger.Fatal("--source-url (or OW_TRACKER_SOURCE_URL) is required")
	}
	if *ttlSec <= 0 || *ttlSec > trackerproto.MaxServerTTLSec {
		*ttlSec = trackerproto.DefaultServerTTLSec
	}

	id, created, err := trackerproto.LoadOrCreateIdentity(*identityPath)
	if err != nil {
		logger.Fatalf("load identity: %v", err)
	}
	if created {
		logger.Printf("generated new Game Server Ed25519 identity at %s", *identityPath)
	}
	logger.Printf("Server ID:  %s", id.ShortID())
	logger.Printf("Public Key: %s  (share this with community Masters for a Verified badge)", id.PubKeyString())

	httpClient := &http.Client{Timeout: 8 * time.Second}
	localProber := probe.New(probe.Options{AllowPrivate: true, Timeout: 2 * time.Second}, 2)

	var (
		seq      atomic.Uint64
		poolMu   sync.Mutex
		pool     = append([]string(nil), seeds...)
		activeMu sync.Mutex
		active   = make(map[string]bool)
	)
	seq.Store(uint64(time.Now().Unix()))

	discoverPeers := func(ctx context.Context, baseURL string) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/peers", nil)
		if err != nil {
			return
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return
		}
		var pr trackerproto.PeersResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&pr); err != nil {
			return
		}
		now := time.Now().Unix()
		poolMu.Lock()
		defer poolMu.Unlock()
		seen := make(map[string]bool, len(pool))
		for _, u := range pool {
			seen[u] = true
		}
		for _, env := range pr.Peers {
			desc, _, err := trackerproto.VerifyMasterDescriptor(env, now, *allowPrivate)
			if err != nil || len(desc.URLs) == 0 {
				continue
			}
			u := desc.URLs[0]
			if !seen[u] && len(pool) < 16 {
				seen[u] = true
				pool = append(pool, u)
			}
		}
	}

	resolvePublicAddress := func(ctx context.Context) (string, error) {
		raw := strings.TrimSpace(*address)
		if raw != "" && !strings.HasPrefix(raw, ":") {
			if _, _, err := net.SplitHostPort(raw); err == nil {
				return raw, nil
			}
			return net.JoinHostPort(raw, strconv.Itoa(*signOnPort)), nil
		}
		// Auto-detect external IP via Master /v1/myip.
		poolMu.Lock()
		targets := append([]string(nil), pool...)
		poolMu.Unlock()
		for _, base := range targets {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/myip", nil)
			if err != nil {
				continue
			}
			resp, err := httpClient.Do(req)
			if err != nil {
				continue
			}
			var mip trackerproto.MyIPResponse
			err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&mip)
			_ = resp.Body.Close()
			if err == nil && strings.TrimSpace(mip.IP) != "" {
				return net.JoinHostPort(strings.TrimSpace(mip.IP), strconv.Itoa(*signOnPort)), nil
			}
		}
		return "", fmt.Errorf("failed to auto-detect public IP from /v1/myip; set --address explicitly")
	}

	var lastAddr string
	sendRound := func(ctx context.Context) {
		if *localCheck {
			localTarget := net.JoinHostPort("127.0.0.1", strconv.Itoa(*signOnPort))
			if _, err := localProber.ProbeGameServer(ctx, localTarget, uint16(*lobbyPort), ""); err != nil {
				logger.Printf("local OpenWatch server not ready at %s (%v); skipping announce round", localTarget, err)
				return
			}
		}

		pubAddr, err := resolvePublicAddress(ctx)
		if err != nil {
			logger.Printf("address resolution failed: %v", err)
			return
		}
		lastAddr = pubAddr

		_, portStr, _ := net.SplitHostPort(pubAddr)
		portNum, _ := strconv.Atoi(portStr)
		now := time.Now().Unix()
		payload := trackerproto.GameServerPayload{
			V:                trackerproto.ProtocolVersion,
			Action:           trackerproto.ActionAnnounce,
			Seq:              seq.Add(1),
			IssuedAt:         now,
			ExpiresAt:        now + int64(*ttlSec),
			Address:          pubAddr,
			SignOnPort:       uint16(portNum),
			LobbyPort:        uint16(*lobbyPort),
			GamePort:         uint16(*gamePort),
			Name:             *name,
			Region:           *region,
			Description:      *description,
			Tags:             splitCSV(*tagsRaw),
			MaxPlayers:       *maxPlayers,
			SourceURL:        *sourceURL,
			IntegrityMode:    *integrityMode,
			PasswordRequired: *passwordRequired,
			VoiceEnabled:     *voiceEnabled,
		}
		env, err := trackerproto.SignGameServer(id, payload)
		if err != nil {
			logger.Printf("sign announce error: %v", err)
			return
		}
		raw, _ := json.Marshal(env)

		poolMu.Lock()
		targets := append([]string(nil), pool...)
		poolMu.Unlock()
		if len(targets) > 5 {
			targets = targets[:5]
		}

		var wg sync.WaitGroup
		for _, base := range targets {
			wg.Add(1)
			go func(masterURL string) {
				defer wg.Done()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, masterURL+"/v1/announce", bytes.NewReader(raw))
				if err != nil {
					return
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := httpClient.Do(req)
				if err != nil {
					logger.Printf("announce -> %s failed: %v", masterURL, err)
					return
				}
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
					activeMu.Lock()
					active[masterURL] = true
					activeMu.Unlock()
					var ar trackerproto.AnnounceResponse
					_ = json.Unmarshal(body, &ar)
					playersStr := "?"
					if ar.Verified != nil && ar.Verified.HasPlayers {
						playersStr = strconv.Itoa(ar.Verified.Players)
					}
					logger.Printf("announce -> %s OK (status=%s seq=%d players=%s addr=%s)", masterURL, ar.Status, payload.Seq, playersStr, pubAddr)
					discoverPeers(ctx, masterURL)
				} else {
					logger.Printf("announce -> %s rejected (%s): %s", masterURL, resp.Status, strings.TrimSpace(string(body)))
				}
			}(base)
		}
		wg.Wait()
	}

	sendWithdraw := func() {
		if lastAddr == "" {
			return
		}
		_, portStr, _ := net.SplitHostPort(lastAddr)
		portNum, _ := strconv.Atoi(portStr)
		now := time.Now().Unix()
		env, err := trackerproto.SignGameServer(id, trackerproto.GameServerPayload{
			V:          trackerproto.ProtocolVersion,
			Action:     trackerproto.ActionWithdraw,
			Seq:        seq.Add(1),
			IssuedAt:   now,
			ExpiresAt:  now + trackerproto.DefaultWithdrawTTLSec,
			Address:    lastAddr,
			SignOnPort: uint16(portNum),
		})
		if err != nil {
			return
		}
		raw, _ := json.Marshal(env)
		activeMu.Lock()
		targets := make([]string, 0, len(active))
		for u := range active {
			targets = append(targets, u)
		}
		activeMu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, base := range targets {
			wg.Add(1)
			go func(masterURL string) {
				defer wg.Done()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, masterURL+"/v1/announce", bytes.NewReader(raw))
				if err != nil {
					return
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := httpClient.Do(req)
				if err == nil {
					_ = resp.Body.Close()
					logger.Printf("withdraw -> %s sent (%s)", masterURL, resp.Status)
				}
			}(base)
		}
		wg.Wait()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sendRound(ctx)
	if *once {
		return
	}

	for {
		// Add ±15% jitter per RFC-0001.
		jitter := 0.85 + rand.Float64()*0.30
		wait := time.Duration(float64(*interval) * jitter)
		select {
		case <-ctx.Done():
			logger.Printf("received stop signal, withdrawing server...")
			sendWithdraw()
			return
		case <-time.After(wait):
			sendRound(ctx)
		}
	}
}

func parseMasters(raw string, allowPrivate bool, logger *log.Logger) []string {
	var out []string
	seen := make(map[string]bool)
	for _, s := range splitCSV(raw) {
		norm, err := trackerproto.NormalizeMasterBaseURL(s, allowPrivate)
		if err != nil {
			logger.Printf("ignoring invalid master URL %q: %v", s, err)
			continue
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
