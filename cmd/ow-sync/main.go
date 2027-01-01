// Command ow-sync is the player-side Multi-Tracker + PEX + BEP-5 DHT rescue discovery tool.
// It maintains a local masters.json node pool, merges and directly probes discovered OpenWatch
// servers, and exports OpenWatchLauncher.exe's native servers.json (version 1).
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"ow-tracker/internal/dht"
	"ow-tracker/internal/probe"
	"ow-tracker/pkg/trackerproto"
)

type mergedServer struct {
	serverID string
	pubKey   string
	seq      uint64
	payload  trackerproto.GameServerPayload
	view     trackerproto.VerifiedServerView
	sources  int
	localOK  bool
	localRTT int64
	localPl  int
	hasPl    bool
}

func main() {
	var (
		mastersFile   = flag.String("masters-file", "./masters.json", "persistent Master Server pool file (tiered pinned/user/pex/dht)")
		seedsRaw      = flag.String("seeds", "", "comma-separated Master Server URLs to add/pin into masters.json")
		outFile       = flag.String("out", "", "optional path to write OpenWatchLauncher.exe native servers.json")
		jsonOutFile   = flag.String("json-out", "", "optional path to write full merged JSON discovery output")
		region        = flag.String("region", "", "optional region filter (e.g. ap-east)")
		tag           = flag.String("tag", "", "optional tag filter")
		verifiedOnly  = flag.Bool("verified-only", false, "only include community-verified servers")
		directProbe   = flag.Bool("probe", true, "directly probe each discovered game server for true local RTT and players")
		dhtEnable     = flag.Bool("dht", true, "enable BEP-5 Mainline DHT fallback when all Masters fail")
		forceDHT      = flag.Bool("force-dht", false, "run BEP-5 Mainline DHT discovery immediately even if Masters are healthy")
		dhtRoutersRaw = flag.String("dht-routers", "", "comma-separated BEP-5 DHT bootstrap routers (empty = default public routers)")
		watchInterval = flag.Duration("watch", 0, "optional continuous sync interval (e.g. 60s; 0 = run once)")
		allowPrivate  = flag.Bool("allow-private", false, "allow private/loopback Master and game server IPs (LAN/tests ONLY)")
	)
	flag.Parse()

	logger := log.New(os.Stderr, "[ow-sync] ", log.LstdFlags)
	httpClient := &http.Client{Timeout: 6 * time.Second}
	prober := probe.New(probe.Options{AllowPrivate: *allowPrivate, Timeout: 2 * time.Second}, 16)

	pool := loadMastersFile(*mastersFile)
	for _, raw := range splitCSV(*seedsRaw) {
		norm, err := trackerproto.NormalizeMasterBaseURL(raw, *allowPrivate)
		if err != nil {
			logger.Printf("ignore invalid seed %q: %v", raw, err)
			continue
		}
		upsertMasterEntry(&pool, trackerproto.ClientMasterEntry{
			URL:      norm,
			Source:   trackerproto.SourcePinned,
			Priority: 10,
		})
	}

	runOnce := func(ctx context.Context) {
		now := time.Now().Unix()
		dhtAttempted := false

		if *forceDHT || countAvailableMasters(pool, now) == 0 {
			if *dhtEnable || *forceDHT {
				dhtAttempted = true
				runDHTRescue(ctx, &pool, httpClient, splitCSV(*dhtRoutersRaw), *allowPrivate, logger)
			}
		}

		// Multi-Tracker L1: select up to K=3 healthy Masters concurrently.
		selected := selectMastersForQuery(pool, 3, time.Now().Unix())

		var (
			mu          sync.Mutex
			okMasters   int
			byPubKey    = make(map[string]*mergedServer)
			pexEnvs     []trackerproto.SignedEnvelope
			wg          sync.WaitGroup
		)

		querySuffix := buildQueryString(*region, *tag, *verifiedOnly)
		for _, idx := range selected {
			wg.Add(1)
			go func(masterIdx int) {
				defer wg.Done()
				m := pool.Masters[masterIdx]
				start := time.Now()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL+"/v1/servers?"+querySuffix, nil)
				if err != nil {
					return
				}
				resp, err := httpClient.Do(req)
				rtt := time.Since(start).Milliseconds()
				mu.Lock()
				defer mu.Unlock()
				now2 := time.Now().Unix()
				if err != nil || resp.StatusCode != http.StatusOK {
					if resp != nil {
						_ = resp.Body.Close()
					}
					recordMasterFail(&pool.Masters[masterIdx], now2)
					logger.Printf("master %s failed (fail_count=%d)", m.URL, pool.Masters[masterIdx].FailCount)
					return
				}
				var sr trackerproto.ServersResponse
				derr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sr)
				_ = resp.Body.Close()
				if derr != nil {
					recordMasterFail(&pool.Masters[masterIdx], now2)
					return
				}
				recordMasterOK(&pool.Masters[masterIdx], now2, rtt)
				okMasters++
				pexEnvs = append(pexEnvs, sr.Masters...)

				for _, view := range sr.Servers {
					payload, sid, err := trackerproto.VerifyGameServer(view.Envelope, now2, false)
					if err != nil || payload.Action != trackerproto.ActionAnnounce {
						continue
					}
					cur := byPubKey[view.Envelope.PubKey]
					if cur == nil || payload.Seq > cur.seq {
						byPubKey[view.Envelope.PubKey] = &mergedServer{
							serverID: sid,
							pubKey:   view.Envelope.PubKey,
							seq:      payload.Seq,
							payload:  payload,
							view:     view,
							sources:  1,
						}
					} else {
						cur.sources++
						if view.Verified.CommunityTrust {
							cur.view.Verified.CommunityTrust = true
							cur.view.Verified.CommunityLabel = view.Verified.CommunityLabel
						}
					}
				}
			}(idx)
		}
		wg.Wait()

		// If all queried Masters failed, attempt DHT rescue once and retry.
		if okMasters == 0 && *dhtEnable && !dhtAttempted {
			dhtAttempted = true
			logger.Printf("all %d queried Masters failed; triggering BEP-5 DHT rescue...", len(selected))
			if found := runDHTRescue(ctx, &pool, httpClient, splitCSV(*dhtRoutersRaw), *allowPrivate, logger); found > 0 {
				retryIdx := selectMastersForQuery(pool, 3, time.Now().Unix())
				for _, idx := range retryIdx {
					m := pool.Masters[idx]
					req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.URL+"/v1/servers?"+querySuffix, nil)
					resp, err := httpClient.Do(req)
					if err != nil || resp.StatusCode != http.StatusOK {
						if resp != nil {
							_ = resp.Body.Close()
						}
						continue
					}
					var sr trackerproto.ServersResponse
					if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sr) == nil {
						now2 := time.Now().Unix()
						okMasters++
						recordMasterOK(&pool.Masters[idx], now2, 50)
						pexEnvs = append(pexEnvs, sr.Masters...)
						for _, view := range sr.Servers {
							payload, sid, err := trackerproto.VerifyGameServer(view.Envelope, now2, false)
							if err != nil || payload.Action != trackerproto.ActionAnnounce {
								continue
							}
							if cur := byPubKey[view.Envelope.PubKey]; cur == nil || payload.Seq > cur.seq {
								byPubKey[view.Envelope.PubKey] = &mergedServer{
									serverID: sid,
									pubKey:   view.Envelope.PubKey,
									seq:      payload.Seq,
									payload:  payload,
									view:     view,
									sources:  1,
								}
							}
						}
					}
					_ = resp.Body.Close()
				}
			}
		}

		// Merge PEX-discovered Masters into local pool (bounded to 64, never evicting pinned/user).
		now3 := time.Now().Unix()
		for _, env := range pexEnvs {
			desc, _, err := trackerproto.VerifyMasterDescriptor(env, now3, *allowPrivate)
			if err != nil || len(desc.URLs) == 0 {
				continue
			}
			upsertMasterEntry(&pool, trackerproto.ClientMasterEntry{
				URL:      desc.URLs[0],
				PubKey:   env.PubKey,
				Source:   trackerproto.SourcePEX,
				Priority: 50,
			})
		}
		pruneMastersPool(&pool, 64)
		pool.UpdatedAt = now3
		if err := saveMastersFile(*mastersFile, pool); err != nil {
			logger.Printf("save %s warning: %v", *mastersFile, err)
		}

		// Deduplicate by address and optionally perform direct client-side live probing.
		list := make([]*mergedServer, 0, len(byPubKey))
		seenAddr := make(map[string]bool)
		for _, ms := range byPubKey {
			addrKey := strings.ToLower(ms.payload.Address)
			if seenAddr[addrKey] {
				continue
			}
			seenAddr[addrKey] = true
			list = append(list, ms)
		}

		if *directProbe && len(list) > 0 {
			var pwg sync.WaitGroup
			for _, ms := range list {
				pwg.Add(1)
				go func(item *mergedServer) {
					defer pwg.Done()
					res, err := prober.ProbeGameServer(ctx, item.payload.Address, item.payload.LobbyPort, "")
					if err != nil {
						return
					}
					item.localOK = true
					item.localRTT = res.TotalLatencyMs
					item.localPl = res.LobbyStatus.Players
					item.hasPl = res.LobbyStatus.HasPlayers
					item.view.Verified.Players = res.LobbyStatus.Players
					item.view.Verified.HasPlayers = res.LobbyStatus.HasPlayers
					item.view.Verified.RTTMs = res.TotalLatencyMs
					if res.ServerInfo.Version != "" {
						item.view.Verified.ServerVersion = res.ServerInfo.Version
					}
				}(ms)
			}
			pwg.Wait()
		}

		sort.Slice(list, func(i, j int) bool {
			if list[i].view.Verified.CommunityTrust != list[j].view.Verified.CommunityTrust {
				return list[i].view.Verified.CommunityTrust
			}
			if list[i].localOK != list[j].localOK {
				return list[i].localOK
			}
			if list[i].view.Verified.Players != list[j].view.Verified.Players {
				return list[i].view.Verified.Players > list[j].view.Verified.Players
			}
			return list[i].localRTT < list[j].localRTT
		})

		views := make([]trackerproto.VerifiedServerView, 0, len(list))
		for _, item := range list {
			views = append(views, item.view)
		}

		// Export OpenWatchLauncher.exe native servers.json if requested.
		if *outFile != "" {
			_, raw, err := trackerproto.BuildOpenWatchServersFile(views)
			if err != nil {
				logger.Printf("build servers.json failed: %v", err)
			} else if err := writeAtomic(*outFile, raw, 0644); err != nil {
				logger.Printf("write %s failed: %v", *outFile, err)
			} else {
				logger.Printf("exported %d servers to %s (OpenWatchLauncher native servers.json)", min(len(views), trackerproto.MaxOpenWatchServers), *outFile)
			}
		}

		if *jsonOutFile != "" {
			raw, _ := json.MarshalIndent(views, "", "  ")
			if err := writeAtomic(*jsonOutFile, append(raw, '\n'), 0644); err != nil {
				logger.Printf("write %s failed: %v", *jsonOutFile, err)
			}
		}

		printSummary(list, okMasters, len(pool.Masters))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runOnce(ctx)
	if *watchInterval <= 0 {
		return
	}
	ticker := time.NewTicker(*watchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce(ctx)
		}
	}
}

func runDHTRescue(ctx context.Context, pool *trackerproto.ClientMastersFile, client *http.Client, routers []string, allowPrivate bool, logger *log.Logger) int {
	ih := trackerproto.DHTRendezvousInfoHash()
	logger.Printf("BEP-5 DHT lookup for info_hash=%s ...", hex.EncodeToString(ih[:]))
	dCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := dht.Lookup(dCtx, ih, dht.Config{
		BootstrapRouters: routers,
		AllowPrivate:     allowPrivate,
		QueryTimeout:     2 * time.Second,
		MaxCandidates:    16,
	})
	if err != nil {
		logger.Printf("DHT lookup error: %v", err)
		return 0
	}
	logger.Printf("DHT returned %d candidate endpoint(s)", len(res.Peers))
	admitted := 0
	now := time.Now().Unix()
	for _, peer := range res.Peers {
		base := "http://" + peer.String()
		req, err := http.NewRequestWithContext(dCtx, http.MethodGet, base+"/v1/info", nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		var info trackerproto.MasterInfoResponse
		derr := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info)
		_ = resp.Body.Close()
		if derr != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		desc, _, err := trackerproto.VerifyMasterDescriptor(info.Envelope, now, allowPrivate)
		if err != nil || len(desc.URLs) == 0 {
			continue
		}
		// Upgrade to canonical HTTPS URL from the signed descriptor!
		upsertMasterEntry(pool, trackerproto.ClientMasterEntry{
			URL:      desc.URLs[0],
			PubKey:   info.Envelope.PubKey,
			Source:   trackerproto.SourceDHT,
			Priority: 60,
			LastOK:   now,
		})
		admitted++
		logger.Printf("DHT verified Master %q -> upgraded to %s", desc.Name, desc.URLs[0])

		// Pull /v1/peers from the DHT-discovered node to immediately recover the mesh.
		if preq, err := http.NewRequestWithContext(dCtx, http.MethodGet, base+"/v1/peers", nil); err == nil {
			if presp, err := client.Do(preq); err == nil {
				var pr trackerproto.PeersResponse
				if json.NewDecoder(io.LimitReader(presp.Body, 128<<10)).Decode(&pr) == nil {
					for _, pEnv := range pr.Peers {
						if pDesc, _, err := trackerproto.VerifyMasterDescriptor(pEnv, now, allowPrivate); err == nil && len(pDesc.URLs) > 0 {
							upsertMasterEntry(pool, trackerproto.ClientMasterEntry{
								URL:      pDesc.URLs[0],
								PubKey:   pEnv.PubKey,
								Source:   trackerproto.SourcePEX,
								Priority: 50,
							})
						}
					}
				}
				_ = presp.Body.Close()
			}
		}
		if admitted >= 3 {
			break
		}
	}
	return admitted
}

func printSummary(list []*mergedServer, okMasters, totalMasters int) {
	fmt.Printf("OW-Tracker Sync: %d server(s) discovered from %d/%d Master(s)\n", len(list), okMasters, totalMasters)
	if len(list) == 0 {
		return
	}
	fmt.Printf("%-4s %-28s %-24s %-10s %-8s %-8s %-10s %s\n", "VER", "NAME", "ADDRESS", "REGION", "PLAYERS", "RTT", "VERSION", "SOURCE")
	for _, item := range list {
		badge := "-"
		if item.view.Verified.CommunityTrust {
			badge = "[V]"
		}
		pl := "-"
		if item.view.Verified.HasPlayers {
			pl = fmt.Sprintf("%d", item.view.Verified.Players)
		}
		rtt := "-"
		if item.localOK {
			rtt = fmt.Sprintf("%dms", item.localRTT)
		} else if item.view.Verified.RTTMs > 0 {
			rtt = fmt.Sprintf("~%dms", item.view.Verified.RTTMs)
		}
		fmt.Printf("%-4s %-28s %-24s %-10s %-8s %-8s %-10s %s\n",
			badge,
			trackerproto.SanitizeText(item.payload.Name, 28),
			item.payload.Address,
			item.payload.Region,
			pl,
			rtt,
			item.view.Verified.ServerVersion,
			item.payload.SourceURL,
		)
	}
}

func buildQueryString(region, tag string, verifiedOnly bool) string {
	v := url.Values{}
	v.Set("include_masters", "1")
	if region != "" {
		v.Set("region", region)
	}
	if tag != "" {
		v.Set("tag", tag)
	}
	if verifiedOnly {
		v.Set("verified_only", "1")
	}
	return v.Encode()
}

func loadMastersFile(path string) trackerproto.ClientMastersFile {
	doc := trackerproto.ClientMastersFile{Version: 1}
	raw, err := os.ReadFile(path)
	if err != nil {
		return doc
	}
	_ = json.Unmarshal(raw, &doc)
	if doc.Version == 0 {
		doc.Version = 1
	}
	return doc
}

func saveMastersFile(path string, doc trackerproto.ClientMastersFile) error {
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(raw, '\n'), 0644)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func upsertMasterEntry(pool *trackerproto.ClientMastersFile, entry trackerproto.ClientMasterEntry) {
	for i := range pool.Masters {
		if strings.EqualFold(pool.Masters[i].URL, entry.URL) {
			if entry.PubKey != "" {
				pool.Masters[i].PubKey = entry.PubKey
			}
			if entry.Source == trackerproto.SourcePinned {
				pool.Masters[i].Source = trackerproto.SourcePinned
				pool.Masters[i].Priority = 10
			}
			return
		}
	}
	pool.Masters = append(pool.Masters, entry)
}

func countAvailableMasters(pool trackerproto.ClientMastersFile, now int64) int {
	n := 0
	for _, m := range pool.Masters {
		if m.BackoffUntil <= now {
			n++
		}
	}
	return n
}

func selectMastersForQuery(pool trackerproto.ClientMastersFile, k int, now int64) []int {
	type cand struct {
		idx   int
		score int64
	}
	var cands []cand
	for i, m := range pool.Masters {
		if m.BackoffUntil > now {
			continue
		}
		score := int64(m.Priority)*1000 + m.EWMARTTMs + int64(m.FailCount)*500
		cands = append(cands, cand{idx: i, score: score})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score < cands[j].score })
	out := make([]int, 0, min(k, len(cands)))
	for i := 0; i < len(cands) && i < k; i++ {
		out = append(out, cands[i].idx)
	}
	return out
}

func recordMasterOK(m *trackerproto.ClientMasterEntry, now, rttMs int64) {
	m.LastOK = now
	m.FailCount = 0
	m.BackoffUntil = 0
	if m.EWMARTTMs == 0 {
		m.EWMARTTMs = rttMs
	} else {
		m.EWMARTTMs = (m.EWMARTTMs*7 + rttMs*3) / 10
	}
}

func recordMasterFail(m *trackerproto.ClientMasterEntry, now int64) {
	m.LastFail = now
	m.FailCount++
	backoff := int64(30) << min(m.FailCount-1, 5) // 30s..960s
	m.BackoffUntil = now + backoff
}

func pruneMastersPool(pool *trackerproto.ClientMastersFile, limit int) {
	if len(pool.Masters) <= limit {
		return
	}
	sort.SliceStable(pool.Masters, func(i, j int) bool {
		pi := pool.Masters[i].Source == trackerproto.SourcePinned || pool.Masters[i].Source == trackerproto.SourceUser
		pj := pool.Masters[j].Source == trackerproto.SourcePinned || pool.Masters[j].Source == trackerproto.SourceUser
		if pi != pj {
			return pi
		}
		if pool.Masters[i].FailCount != pool.Masters[j].FailCount {
			return pool.Masters[i].FailCount < pool.Masters[j].FailCount
		}
		return pool.Masters[i].LastOK > pool.Masters[j].LastOK
	})
	pool.Masters = pool.Masters[:limit]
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
