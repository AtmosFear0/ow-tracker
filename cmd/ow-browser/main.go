// Command ow-browser is a lightweight, player-only desktop Web GUI for OW-Tracker.
// Players use it solely to discover live OpenWatch servers (Multi-Tracker + PEX + BEP-5 DHT),
// measure local ping/players, and export or download servers.json for OpenWatchLauncher.exe.
package main

import (
	"context"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"ow-tracker/internal/dht"
	"ow-tracker/internal/probe"
	"ow-tracker/pkg/trackerproto"
)

//go:embed web/*
var webFS embed.FS

type playerServer struct {
	ServerID       string                          `json:"server_id"`
	PubKey         string                          `json:"pub_key"`
	Address        string                          `json:"address"`
	Name           string                          `json:"name"`
	Region         string                          `json:"region"`
	Description    string                          `json:"description,omitempty"`
	Tags           []string                        `json:"tags,omitempty"`
	MaxPlayers     int                             `json:"max_players,omitempty"`
	SourceURL      string                          `json:"source_url"`
	IntegrityMode  string                          `json:"integrity_mode,omitempty"`
	Players        int                             `json:"players"`
	HasPlayers     bool                            `json:"has_players"`
	RTTMs          int64                           `json:"rtt_ms"`
	LocalProbeOK   bool                            `json:"local_probe_ok"`
	Version        string                          `json:"version,omitempty"`
	CommunityTrust bool                            `json:"community_verified"`
	CommunityLabel string                          `json:"community_label,omitempty"`
	Sources        int                             `json:"sources"`
	RawView        trackerproto.VerifiedServerView `json:"-"`
}

type browserApp struct {
	dataDir          string
	mastersPath      string
	defaultExportOut string
	allowPrivateInit bool

	mu              sync.Mutex
	pool            trackerproto.ClientMastersFile
	servers         []playerServer
	lastSyncAt      int64
	lastSyncMasters int
	lastDHTFound    int
	lastDHTRan      bool
}

func main() {
	var (
		listenAddr   = flag.String("listen", "127.0.0.1:13752", "local loopback address for player browser GUI")
		dataDir      = flag.String("data-dir", "./browser-data", "directory for masters.json")
		seedsRaw     = flag.String("seeds", "", "optional comma-separated seed Master URLs")
		exportOut    = flag.String("export-out", "", "default output path for OpenWatchLauncher servers.json")
		noOpen       = flag.Bool("no-open", false, "do not auto-open browser on startup")
		allowPrivate = flag.Bool("allow-private", false, "allow private/LAN Master & server IPs (testing only)")
	)
	flag.Parse()

	if err := os.MkdirAll(*dataDir, 0755); err != nil {
		log.Fatalf("create data-dir: %v", err)
	}

	app := &browserApp{
		dataDir:          *dataDir,
		mastersPath:      filepath.Join(*dataDir, "masters.json"),
		defaultExportOut: detectDefaultExportPath(*exportOut),
		allowPrivateInit: *allowPrivate,
	}
	app.pool = loadMastersFile(app.mastersPath)
	for _, s := range splitCSV(*seedsRaw) {
		if norm, err := trackerproto.NormalizeMasterBaseURL(s, *allowPrivate); err == nil {
			upsertMasterIn(&app.pool, trackerproto.ClientMasterEntry{
				URL:      norm,
				Source:   trackerproto.SourcePinned,
				Priority: 10,
			})
		}
	}
	_ = app.savePool()

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", app.handleState)
	mux.HandleFunc("POST /api/sync", app.handleSync)
	mux.HandleFunc("POST /api/export", app.handleExport)
	mux.HandleFunc("GET /api/download-servers-json", app.handleDownloadServersJSON)
	mux.HandleFunc("POST /api/masters/add", app.handleAddMaster)
	mux.HandleFunc("POST /api/masters/remove", app.handleRemoveMaster)
	mux.Handle("/", http.FileServer(http.FS(sub)))

	ln, err := net.Listen("tcp4", *listenAddr)
	if err != nil {
		log.Fatalf("listen %s: %v", *listenAddr, err)
	}
	urlStr := "http://" + ln.Addr().String() + "/"
	srv := &http.Server{
		Handler:           app.securityMiddleware(mux),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("OW-Tracker Server Browser listening on %s", urlStr)
	if !*noOpen {
		go func() {
			time.Sleep(220 * time.Millisecond)
			openBrowser(urlStr)
		}()
	}

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("http error: %v", err)
		}
	}()

	<-ctx.Done()
	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}

func detectDefaultExportPath(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	// Check if OpenWatchLauncher.exe sits in current dir or sibling OpenWatch*/build.
	if _, err := os.Stat("OpenWatchLauncher.exe"); err == nil {
		if abs, err := filepath.Abs("servers.json"); err == nil {
			return abs
		}
		return "servers.json"
	}
	if matches, err := filepath.Glob(filepath.Join("..", "OpenWatch*", "build", "OpenWatchLauncher.exe")); err == nil && len(matches) > 0 {
		out := filepath.Join(filepath.Dir(matches[0]), "servers.json")
		if abs, err := filepath.Abs(out); err == nil {
			return abs
		}
		return out
	}
	if abs, err := filepath.Abs("servers.json"); err == nil {
		return abs
	}
	return "servers.json"
}

func (a *browserApp) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'")

		if r.Method == http.MethodPost {
			sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			if sfs != "" && sfs != "same-origin" && sfs != "none" {
				writeError(w, http.StatusForbidden, "cross_site_blocked", "cross-site request blocked")
				return
			}
			if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
				if u, err := url.Parse(orig); err != nil || !strings.EqualFold(u.Host, r.Host) {
					writeError(w, http.StatusForbidden, "origin_mismatch", "origin mismatch")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *browserApp) handleState(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	poolCopy := a.pool
	serversCopy := append([]playerServer(nil), a.servers...)
	lastSync := a.lastSyncAt
	lastMst := a.lastSyncMasters
	lastDHTFound := a.lastDHTFound
	lastDHTRan := a.lastDHTRan
	a.mu.Unlock()

	ih := trackerproto.DHTRendezvousInfoHash()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"dht_info_hash":      hex.EncodeToString(ih[:]),
		"default_export_out": a.defaultExportOut,
		"allow_private":      a.allowPrivateInit,
		"masters":            poolCopy.Masters,
		"servers":            serversCopy,
		"last_sync_at":       lastSync,
		"last_sync_masters":  lastMst,
		"last_dht_ran":       lastDHTRan,
		"last_dht_found":     lastDHTFound,
	})
}

func (a *browserApp) handleSync(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ForceDHT     bool   `json:"force_dht"`
		UseDHT       *bool  `json:"use_dht"`
		DirectProbe  *bool  `json:"direct_probe"`
		VerifiedOnly bool   `json:"verified_only"`
		Region       string `json:"region"`
		DHTRouters   string `json:"dht_routers"`
		AllowPrivate *bool  `json:"allow_private"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&body)

	useDHT := true
	if body.UseDHT != nil {
		useDHT = *body.UseDHT
	}
	doProbe := true
	if body.DirectProbe != nil {
		doProbe = *body.DirectProbe
	}
	allowPriv := a.allowPrivateInit
	if body.AllowPrivate != nil {
		allowPriv = *body.AllowPrivate
	}

	ctx, cancel := context.WithTimeout(r.Context(), 22*time.Second)
	defer cancel()

	client := &http.Client{Timeout: 5 * time.Second}
	prober := probe.New(probe.Options{AllowPrivate: allowPriv, Timeout: 2 * time.Second}, 16)

	a.mu.Lock()
	pool := a.pool
	a.mu.Unlock()

	now := time.Now().Unix()
	dhtRan := false
	dhtFound := 0
	if body.ForceDHT || (useDHT && countAvailable(pool, now) == 0) {
		dhtRan = true
		dhtFound = runRescueDHT(ctx, &pool, client, splitCSV(body.DHTRouters), allowPriv)
	}

	selected := selectMasters(pool, 3, time.Now().Unix())
	q := url.Values{}
	q.Set("include_masters", "1")
	if strings.TrimSpace(body.Region) != "" {
		q.Set("region", strings.TrimSpace(body.Region))
	}
	if body.VerifiedOnly {
		q.Set("verified_only", "1")
	}
	qStr := q.Encode()

	type acc struct {
		srv playerServer
		seq uint64
	}
	var (
		mu        sync.Mutex
		okMasters int
		byPub     = make(map[string]*acc)
		pexEnvs   []trackerproto.SignedEnvelope
		wg        sync.WaitGroup
	)
	queryMasters := func(indices []int) {
		for _, idx := range indices {
			wg.Add(1)
			go func(mi int) {
				defer wg.Done()
				m := pool.Masters[mi]
				start := time.Now()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL+"/v1/servers?"+qStr, nil)
				if err != nil {
					return
				}
				resp, err := client.Do(req)
				rtt := time.Since(start).Milliseconds()
				mu.Lock()
				defer mu.Unlock()
				now2 := time.Now().Unix()
				if err != nil || resp.StatusCode != http.StatusOK {
					if resp != nil {
						_ = resp.Body.Close()
					}
					recordFail(&pool.Masters[mi], now2)
					return
				}
				var sr trackerproto.ServersResponse
				derr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sr)
				_ = resp.Body.Close()
				if derr != nil {
					recordFail(&pool.Masters[mi], now2)
					return
				}
				recordOK(&pool.Masters[mi], now2, rtt)
				okMasters++
				pexEnvs = append(pexEnvs, sr.Masters...)
				for _, v := range sr.Servers {
					p, sid, err := trackerproto.VerifyGameServer(v.Envelope, now2, false)
					if err != nil || p.Action != trackerproto.ActionAnnounce {
						continue
					}
					cur := byPub[v.Envelope.PubKey]
					if cur == nil || p.Seq > cur.seq {
						byPub[v.Envelope.PubKey] = &acc{
							seq: p.Seq,
							srv: playerServer{
								ServerID:       sid,
								PubKey:         v.Envelope.PubKey,
								Address:        p.Address,
								Name:           p.Name,
								Region:         p.Region,
								Description:    p.Description,
								Tags:           p.Tags,
								MaxPlayers:     p.MaxPlayers,
								SourceURL:      p.SourceURL,
								IntegrityMode:  p.IntegrityMode,
								Players:        v.Verified.Players,
								HasPlayers:     v.Verified.HasPlayers,
								RTTMs:          v.Verified.RTTMs,
								Version:        v.Verified.ServerVersion,
								CommunityTrust: v.Verified.CommunityTrust,
								CommunityLabel: v.Verified.CommunityLabel,
								Sources:        1,
								RawView:        v,
							},
						}
					} else {
						cur.srv.Sources++
						if v.Verified.CommunityTrust {
							cur.srv.CommunityTrust = true
							cur.srv.CommunityLabel = v.Verified.CommunityLabel
						}
					}
				}
			}(idx)
		}
		wg.Wait()
	}

	queryMasters(selected)
	if okMasters == 0 && useDHT && !dhtRan {
		dhtRan = true
		dhtFound = runRescueDHT(ctx, &pool, client, splitCSV(body.DHTRouters), allowPriv)
		if dhtFound > 0 {
			queryMasters(selectMasters(pool, 3, time.Now().Unix()))
		}
	}

	now3 := time.Now().Unix()
	for _, env := range pexEnvs {
		if desc, _, err := trackerproto.VerifyMasterDescriptor(env, now3, allowPriv); err == nil && len(desc.URLs) > 0 {
			upsertMasterIn(&pool, trackerproto.ClientMasterEntry{
				URL:      desc.URLs[0],
				PubKey:   env.PubKey,
				Source:   trackerproto.SourcePEX,
				Priority: 50,
			})
		}
	}
	prunePool(&pool, 64)
	pool.UpdatedAt = now3

	list := make([]playerServer, 0, len(byPub))
	seenAddr := make(map[string]bool)
	for _, item := range byPub {
		k := strings.ToLower(item.srv.Address)
		if seenAddr[k] {
			continue
		}
		seenAddr[k] = true
		list = append(list, item.srv)
	}

	if doProbe && len(list) > 0 {
		var pwg sync.WaitGroup
		for i := range list {
			pwg.Add(1)
			go func(idx int) {
				defer pwg.Done()
				res, err := prober.ProbeGameServer(ctx, list[idx].Address, 0, "")
				if err != nil {
					return
				}
				list[idx].LocalProbeOK = true
				list[idx].RTTMs = res.TotalLatencyMs
				list[idx].Players = res.LobbyStatus.Players
				list[idx].HasPlayers = res.LobbyStatus.HasPlayers
				list[idx].RawView.Verified.Players = res.LobbyStatus.Players
				list[idx].RawView.Verified.HasPlayers = res.LobbyStatus.HasPlayers
				list[idx].RawView.Verified.RTTMs = res.TotalLatencyMs
				if res.ServerInfo.Version != "" {
					list[idx].Version = res.ServerInfo.Version
				}
			}(i)
		}
		pwg.Wait()
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].CommunityTrust != list[j].CommunityTrust {
			return list[i].CommunityTrust
		}
		if list[i].LocalProbeOK != list[j].LocalProbeOK {
			return list[i].LocalProbeOK
		}
		if list[i].Players != list[j].Players {
			return list[i].Players > list[j].Players
		}
		return list[i].RTTMs < list[j].RTTMs
	})

	a.mu.Lock()
	a.pool = pool
	a.servers = list
	a.lastSyncAt = now3
	a.lastSyncMasters = okMasters
	a.lastDHTRan = dhtRan
	a.lastDHTFound = dhtFound
	a.mu.Unlock()
	_ = a.savePool()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"ok_masters":   okMasters,
		"dht_ran":      dhtRan,
		"dht_found":    dhtFound,
		"masters":      pool.Masters,
		"servers":      list,
		"last_sync_at": now3,
	})
}

func (a *browserApp) buildServersJSON() (trackerproto.OpenWatchServersFile, []byte, error) {
	a.mu.Lock()
	views := make([]trackerproto.VerifiedServerView, 0, len(a.servers))
	for _, s := range a.servers {
		views = append(views, s.RawView)
	}
	a.mu.Unlock()
	return trackerproto.BuildOpenWatchServersFile(views)
}

func (a *browserApp) handleExport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body)
	target := strings.TrimSpace(body.Path)
	if target == "" {
		target = a.defaultExportOut
	}
	// If user typed a directory path (e.g. C:\OpenWatch\build), append servers.json automatically.
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, "servers.json")
	}

	doc, raw, err := a.buildServersJSON()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "export_failed", err.Error())
		return
	}
	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			writeError(w, http.StatusBadRequest, "export_failed", err.Error())
			return
		}
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		writeError(w, http.StatusBadRequest, "export_failed", err.Error())
		return
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		writeError(w, http.StatusBadRequest, "export_failed", err.Error())
		return
	}
	a.defaultExportOut = target
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"path":  target,
		"count": len(doc.Servers),
	})
}

func (a *browserApp) handleDownloadServersJSON(w http.ResponseWriter, r *http.Request) {
	_, raw, err := a.buildServersJSON()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "export_failed", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="servers.json"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (a *browserApp) handleAddMaster(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL          string `json:"url"`
		AllowPrivate bool   `json:"allow_private"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid json")
		return
	}
	norm, err := trackerproto.NormalizeMasterBaseURL(body.URL, body.AllowPrivate || a.allowPrivateInit)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_url", err.Error())
		return
	}
	a.mu.Lock()
	upsertMasterIn(&a.pool, trackerproto.ClientMasterEntry{
		URL:      norm,
		Source:   trackerproto.SourceUser,
		Priority: 20,
	})
	masters := append([]trackerproto.ClientMasterEntry(nil), a.pool.Masters...)
	a.mu.Unlock()
	_ = a.savePool()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "masters": masters})
}

func (a *browserApp) handleRemoveMaster(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid json")
		return
	}
	a.mu.Lock()
	next := make([]trackerproto.ClientMasterEntry, 0, len(a.pool.Masters))
	for _, m := range a.pool.Masters {
		if !strings.EqualFold(m.URL, strings.TrimSpace(body.URL)) {
			next = append(next, m)
		}
	}
	a.pool.Masters = next
	a.mu.Unlock()
	_ = a.savePool()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "masters": next})
}

func (a *browserApp) savePool() error {
	a.mu.Lock()
	doc := a.pool
	a.mu.Unlock()
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp := a.mastersPath + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, a.mastersPath)
}

func runRescueDHT(ctx context.Context, pool *trackerproto.ClientMastersFile, client *http.Client, routers []string, allowPrivate bool) int {
	ih := trackerproto.DHTRendezvousInfoHash()
	dCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := dht.Lookup(dCtx, ih, dht.Config{
		BootstrapRouters: routers,
		AllowPrivate:     allowPrivate,
		QueryTimeout:     2 * time.Second,
		MaxCandidates:    16,
	})
	if err != nil {
		return 0
	}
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
		upsertMasterIn(pool, trackerproto.ClientMasterEntry{
			URL:      desc.URLs[0],
			PubKey:   info.Envelope.PubKey,
			Source:   trackerproto.SourceDHT,
			Priority: 60,
			LastOK:   now,
		})
		admitted++
		if preq, err := http.NewRequestWithContext(dCtx, http.MethodGet, base+"/v1/peers", nil); err == nil {
			if presp, err := client.Do(preq); err == nil {
				var pr trackerproto.PeersResponse
				if json.NewDecoder(io.LimitReader(presp.Body, 128<<10)).Decode(&pr) == nil {
					for _, pEnv := range pr.Peers {
						if pDesc, _, err := trackerproto.VerifyMasterDescriptor(pEnv, now, allowPrivate); err == nil && len(pDesc.URLs) > 0 {
							upsertMasterIn(pool, trackerproto.ClientMasterEntry{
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

func loadMastersFile(path string) trackerproto.ClientMastersFile {
	doc := trackerproto.ClientMastersFile{Version: 1, Masters: []trackerproto.ClientMasterEntry{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		return doc
	}
	_ = json.Unmarshal(raw, &doc)
	if doc.Version == 0 {
		doc.Version = 1
	}
	if doc.Masters == nil {
		doc.Masters = []trackerproto.ClientMasterEntry{}
	}
	return doc
}

func upsertMasterIn(pool *trackerproto.ClientMastersFile, entry trackerproto.ClientMasterEntry) {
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

func countAvailable(pool trackerproto.ClientMastersFile, now int64) int {
	n := 0
	for _, m := range pool.Masters {
		if m.BackoffUntil <= now {
			n++
		}
	}
	return n
}

func selectMasters(pool trackerproto.ClientMastersFile, k int, now int64) []int {
	type cand struct {
		idx   int
		score int64
	}
	var cands []cand
	for i, m := range pool.Masters {
		if m.BackoffUntil > now {
			continue
		}
		cands = append(cands, cand{idx: i, score: int64(m.Priority)*1000 + m.EWMARTTMs + int64(m.FailCount)*500})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score < cands[j].score })
	out := make([]int, 0, min(k, len(cands)))
	for i := 0; i < len(cands) && i < k; i++ {
		out = append(out, cands[i].idx)
	}
	return out
}

func recordOK(m *trackerproto.ClientMasterEntry, now, rtt int64) {
	m.LastOK = now
	m.FailCount = 0
	m.BackoffUntil = 0
	if m.EWMARTTMs == 0 {
		m.EWMARTTMs = rtt
	} else {
		m.EWMARTTMs = (m.EWMARTTMs*7 + rtt*3) / 10
	}
}

func recordFail(m *trackerproto.ClientMasterEntry, now int64) {
	m.LastFail = now
	m.FailCount++
	m.BackoffUntil = now + (int64(30) << min(m.FailCount-1, 5))
}

func prunePool(pool *trackerproto.ClientMastersFile, limit int) {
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

func openBrowser(u string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	case "darwin":
		_ = exec.Command("open", u).Start()
	default:
		_ = exec.Command("xdg-open", u).Start()
	}
}

func splitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "code": code, "error": msg})
}
