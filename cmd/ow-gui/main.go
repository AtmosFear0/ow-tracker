// Command ow-gui provides a lightweight, zero-dependency local desktop Web GUI for
// OW-Tracker: browse & sync Multi-Tracker/PEX/DHT servers, export native
// OpenWatchLauncher servers.json, announce your game server, or run a local Master node.
package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"ow-tracker/internal/dht"
	"ow-tracker/internal/gossip"
	"ow-tracker/internal/httpapi"
	"ow-tracker/internal/probe"
	"ow-tracker/internal/store"
	"ow-tracker/pkg/trackerproto"
)

//go:embed web/*
var webFS embed.FS

type discoveredServer struct {
	ServerID        string   `json:"server_id"`
	PubKey          string   `json:"pub_key"`
	Address         string   `json:"address"`
	Name            string   `json:"name"`
	Region          string   `json:"region"`
	Description     string   `json:"description,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	MaxPlayers      int      `json:"max_players,omitempty"`
	SourceURL       string   `json:"source_url"`
	IntegrityMode   string   `json:"integrity_mode,omitempty"`
	Players         int      `json:"players"`
	HasPlayers      bool     `json:"has_players"`
	RTTMs           int64    `json:"rtt_ms"`
	LocalProbeOK    bool     `json:"local_probe_ok"`
	Version         string   `json:"version,omitempty"`
	CommunityTrust  bool     `json:"community_verified"`
	CommunityLabel  string   `json:"community_label,omitempty"`
	Sources         int      `json:"sources"`
	RawView         trackerproto.VerifiedServerView `json:"-"`
}

type announcerCfg struct {
	Masters       string `json:"masters"`
	Address       string `json:"address"`
	SignOnPort    int    `json:"signon_port"`
	LobbyPort     int    `json:"lobby_port"`
	GamePort      int    `json:"game_port"`
	Name          string `json:"name"`
	Region        string `json:"region"`
	Description   string `json:"description"`
	Tags          string `json:"tags"`
	MaxPlayers    int    `json:"max_players"`
	SourceURL     string `json:"source_url"`
	IntegrityMode string `json:"integrity_mode"`
	LocalCheck    bool   `json:"local_check"`
	AllowPrivate  bool   `json:"allow_private"`
}

type masterCfg struct {
	Listen       string `json:"listen"`
	PublicURLs   string `json:"public_urls"`
	Name         string `json:"name"`
	Region       string `json:"region"`
	Seeds        string `json:"seeds"`
	TrustedKeys  string `json:"trusted_keys"`
	DHTEnable    bool   `json:"dht_enable"`
	DHTHTTPPort  int    `json:"dht_http_port"`
	DHTUDPPort   int    `json:"dht_udp_port"`
	DHTRouters   string `json:"dht_routers"`
	AllowPrivate bool   `json:"allow_private"`
}

type guiApp struct {
	dataDir          string
	mastersPath      string
	annIDPath        string
	masterDataDir    string
	defaultExportOut string
	allowPrivateInit bool

	mu               sync.Mutex
	pool             trackerproto.ClientMastersFile
	servers          []discoveredServer
	lastSyncAt       int64
	lastSyncMasters  int
	lastSyncSummary  string

	// In-process Announcer state
	annMu      sync.Mutex
	annRunning bool
	annCancel  context.CancelFunc
	annCfg     announcerCfg
	annID      trackerproto.Identity
	annLogs    []string
	annSeq     atomic.Uint64
	annLastAdr string
	annActive  []string

	// In-process Embedded Master state
	mstMu      sync.Mutex
	mstRunning bool
	mstCancel  context.CancelFunc
	mstHTTP    *http.Server
	mstDHTHTTP *http.Server
	mstStore   *store.Store
	mstCfg     masterCfg
	mstID      trackerproto.Identity
	mstLogs    []string
}

func main() {
	var (
		listenAddr   = flag.String("listen", "127.0.0.1:13750", "local loopback address for GUI web server")
		dataDir      = flag.String("data-dir", "./gui-data", "directory for masters.json and identity keys")
		seedsRaw     = flag.String("seeds", "", "optional comma-separated seed Master URLs")
		exportOut    = flag.String("export-out", "", "default path for exporting OpenWatchLauncher servers.json")
		noOpen       = flag.Bool("no-open", false, "do not auto-open browser on startup")
		allowPrivate = flag.Bool("allow-private", false, "allow private/loopback IPs by default (LAN/testing)")
	)
	flag.Parse()

	if err := os.MkdirAll(*dataDir, 0755); err != nil {
		log.Fatalf("create data-dir: %v", err)
	}

	app := newGUIApp(*dataDir, *exportOut, *allowPrivate)
	for _, s := range splitCSV(*seedsRaw) {
		if norm, err := trackerproto.NormalizeMasterBaseURL(s, *allowPrivate); err == nil {
			app.upsertMaster(trackerproto.ClientMasterEntry{URL: norm, Source: trackerproto.SourcePinned, Priority: 10})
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
	mux.HandleFunc("POST /api/masters/add", app.handleAddMaster)
	mux.HandleFunc("POST /api/masters/remove", app.handleRemoveMaster)
	mux.HandleFunc("POST /api/announcer/start", app.handleAnnouncerStart)
	mux.HandleFunc("POST /api/announcer/stop", app.handleAnnouncerStop)
	mux.HandleFunc("POST /api/master/start", app.handleMasterStart)
	mux.HandleFunc("POST /api/master/stop", app.handleMasterStop)
	mux.Handle("/", http.FileServer(http.FS(sub)))

	handler := app.securityMiddleware(mux)

	ln, err := net.Listen("tcp4", *listenAddr)
	if err != nil {
		log.Fatalf("listen %s: %v", *listenAddr, err)
	}
	urlStr := "http://" + ln.Addr().String() + "/"

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("OW-Tracker GUI listening on %s", urlStr)
	if !*noOpen {
		go func() {
			time.Sleep(250 * time.Millisecond)
			openBrowser(urlStr)
		}()
	}

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("http serve error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down GUI...")
	app.stopAnnouncer()
	app.stopMaster()
	shutCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}

func newGUIApp(dataDir, exportOut string, allowPrivate bool) *guiApp {
	app := &guiApp{
		dataDir:          dataDir,
		mastersPath:      filepath.Join(dataDir, "masters.json"),
		annIDPath:        filepath.Join(dataDir, "tracker_identity.key"),
		masterDataDir:    filepath.Join(dataDir, "master-node"),
		defaultExportOut: detectDefaultExportPath(exportOut),
		allowPrivateInit: allowPrivate,
		annCfg: announcerCfg{
			SignOnPort:    trackerproto.DefaultSignOnPort,
			LobbyPort:     trackerproto.DefaultLobbyPort,
			GamePort:      trackerproto.DefaultGamePort,
			Region:        "ap-east",
			IntegrityMode: "enforce",
			LocalCheck:    true,
			AllowPrivate:  allowPrivate,
		},
		mstCfg: masterCfg{
			Listen:       "127.0.0.1:13739",
			Name:         "Local OpenWatch Master",
			Region:       "ap-east",
			DHTHTTPPort:  trackerproto.DefaultDHTHTTPPort,
			DHTUDPPort:   trackerproto.DefaultDHTUDPPort,
			AllowPrivate: allowPrivate,
		},
	}
	app.annSeq.Store(uint64(time.Now().Unix()))
	app.pool = loadMastersFile(app.mastersPath)
	if id, _, err := trackerproto.LoadOrCreateIdentity(app.annIDPath); err == nil {
		app.annID = id
	}
	_ = os.MkdirAll(app.masterDataDir, 0755)
	if id, _, err := trackerproto.LoadOrCreateIdentity(filepath.Join(app.masterDataDir, "master_identity.key")); err == nil {
		app.mstID = id
	}
	return app
}

func detectDefaultExportPath(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	candidates := []string{
		filepath.Join("..", "OpenWatch-v1.0.8", "build", "servers.json"),
		filepath.Join(".", "servers.json"),
	}
	for _, c := range candidates {
		dir := filepath.Dir(c)
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			if abs, err := filepath.Abs(c); err == nil {
				return abs
			}
			return c
		}
	}
	return "servers.json"
}

func (a *guiApp) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'")

		if r.Method == http.MethodPost {
			// Guard against cross-site browser CSRF / DNS rebinding on local GUI.
			sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			if sfs != "" && sfs != "same-origin" && sfs != "none" {
				writeError(w, http.StatusForbidden, "cross-site request blocked")
				return
			}
			if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
				if u, err := url.Parse(orig); err != nil || !strings.EqualFold(u.Host, r.Host) {
					writeError(w, http.StatusForbidden, "origin mismatch")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *guiApp) handleState(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	poolCopy := a.pool
	serversCopy := append([]discoveredServer(nil), a.servers...)
	lastSync := a.lastSyncAt
	lastMst := a.lastSyncMasters
	lastSum := a.lastSyncSummary
	a.mu.Unlock()

	a.annMu.Lock()
	annState := map[string]any{
		"running":   a.annRunning,
		"server_id": a.annID.ShortID(),
		"pub_key":   a.annID.PubKeyString(),
		"config":    a.annCfg,
		"logs":      append([]string(nil), a.annLogs...),
	}
	a.annMu.Unlock()

	a.mstMu.Lock()
	var srvCnt, peerCnt int
	if a.mstStore != nil {
		srvCnt, peerCnt = a.mstStore.Stats(time.Now().Unix())
	}
	mstState := map[string]any{
		"running":          a.mstRunning,
		"master_id":        a.mstID.ShortID(),
		"pub_key":          a.mstID.PubKeyString(),
		"config":           a.mstCfg,
		"verified_servers": srvCnt,
		"healthy_peers":    peerCnt,
		"logs":             append([]string(nil), a.mstLogs...),
	}
	a.mstMu.Unlock()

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
		"last_sync_summary":  lastSum,
		"announcer":          annState,
		"master":             mstState,
	})
}

func (a *guiApp) handleSync(w http.ResponseWriter, r *http.Request) {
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
		dhtFound = runGUIRescueDHT(ctx, &pool, client, splitCSV(body.DHTRouters), allowPriv)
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
		srv discoveredServer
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
							srv: discoveredServer{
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
		dhtFound = runGUIRescueDHT(ctx, &pool, client, splitCSV(body.DHTRouters), allowPriv)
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

	// Deduplicate by address & optional direct probe.
	list := make([]discoveredServer, 0, len(byPub))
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

	summary := fmt.Sprintf("从 %d/%d 个 Master 发现 %d 台服务器", okMasters, len(pool.Masters), len(list))
	if dhtRan {
		summary += fmt.Sprintf("（DHT 发现 %d 个节点）", dhtFound)
	}

	a.mu.Lock()
	a.pool = pool
	a.servers = list
	a.lastSyncAt = now3
	a.lastSyncMasters = okMasters
	a.lastSyncSummary = summary
	a.mu.Unlock()
	_ = a.savePool()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"summary":     summary,
		"ok_masters":  okMasters,
		"dht_ran":     dhtRan,
		"dht_found":   dhtFound,
		"masters":     pool.Masters,
		"servers":     list,
		"last_sync_at": now3,
	})
}

func (a *guiApp) handleExport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body)
	target := strings.TrimSpace(body.Path)
	if target == "" {
		target = a.defaultExportOut
	}

	a.mu.Lock()
	views := make([]trackerproto.VerifiedServerView, 0, len(a.servers))
	for _, s := range a.servers {
		views = append(views, s.RawView)
	}
	a.mu.Unlock()

	doc, raw, err := trackerproto.BuildOpenWatchServersFile(views)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.defaultExportOut = target
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"path":  target,
		"count": len(doc.Servers),
	})
}

func (a *guiApp) handleAddMaster(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL          string `json:"url"`
		Source       string `json:"source"`
		AllowPrivate bool   `json:"allow_private"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	norm, err := trackerproto.NormalizeMasterBaseURL(body.URL, body.AllowPrivate || a.allowPrivateInit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	src := trackerproto.SourceUser
	prio := 20
	if body.Source == trackerproto.SourcePinned {
		src = trackerproto.SourcePinned
		prio = 10
	}
	a.upsertMaster(trackerproto.ClientMasterEntry{URL: norm, Source: src, Priority: prio})
	_ = a.savePool()

	a.mu.Lock()
	masters := append([]trackerproto.ClientMasterEntry(nil), a.pool.Masters...)
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "masters": masters})
}

func (a *guiApp) handleRemoveMaster(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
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

func (a *guiApp) handleAnnouncerStart(w http.ResponseWriter, r *http.Request) {
	var cfg announcerCfg
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if cfg.SignOnPort <= 0 {
		cfg.SignOnPort = trackerproto.DefaultSignOnPort
	}
	if cfg.LobbyPort <= 0 {
		cfg.LobbyPort = trackerproto.DefaultLobbyPort
	}
	if cfg.GamePort <= 0 {
		cfg.GamePort = trackerproto.DefaultGamePort
	}
	if strings.TrimSpace(cfg.Region) == "" {
		cfg.Region = "global"
	}
	var masters []string
	for _, s := range splitCSV(cfg.Masters) {
		norm, err := trackerproto.NormalizeMasterBaseURL(s, cfg.AllowPrivate)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Master 地址无效 %q: %v", s, err))
			return
		}
		masters = append(masters, norm)
	}
	if len(masters) == 0 {
		writeError(w, http.StatusBadRequest, "请填写至少一个 Master Server 地址")
		return
	}
	if strings.TrimSpace(cfg.Name) == "" {
		writeError(w, http.StatusBadRequest, "请填写服务器展示名称")
		return
	}
	if _, err := trackerproto.ValidateHTTPURL(cfg.SourceURL, trackerproto.MaxSourceURLRunes, false, true); err != nil {
		writeError(w, http.StatusBadRequest, "源码公示 URL 无效: "+err.Error())
		return
	}

	a.stopAnnouncer()

	ctx, cancel := context.WithCancel(context.Background())
	a.annMu.Lock()
	a.annCfg = cfg
	a.annRunning = true
	a.annCancel = cancel
	a.annActive = masters
	a.annLogs = appendLog(a.annLogs, fmt.Sprintf("已启动注册循环 -> %d 个 Master", len(masters)))
	a.annMu.Unlock()

	go a.runAnnouncerLoop(ctx, cfg, masters)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": true})
}

func (a *guiApp) handleAnnouncerStop(w http.ResponseWriter, r *http.Request) {
	a.stopAnnouncer()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": false})
}

func (a *guiApp) runAnnouncerLoop(ctx context.Context, cfg announcerCfg, masters []string) {
	client := &http.Client{Timeout: 8 * time.Second}
	localProber := probe.New(probe.Options{AllowPrivate: true, Timeout: 2 * time.Second}, 2)

	send := func() {
		if cfg.LocalCheck {
			target := net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.SignOnPort))
			if _, err := localProber.ProbeGameServer(ctx, target, uint16(cfg.LobbyPort), ""); err != nil {
				a.logAnn(fmt.Sprintf("本机 OpenWatch 未就绪 (%s): %v", target, err))
				return
			}
		}
		pubAddr := strings.TrimSpace(cfg.Address)
		if pubAddr == "" || strings.HasPrefix(pubAddr, ":") {
			for _, m := range masters {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m+"/v1/myip", nil)
				resp, err := client.Do(req)
				if err != nil {
					continue
				}
				var mip trackerproto.MyIPResponse
				err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&mip)
				_ = resp.Body.Close()
				if err == nil && mip.IP != "" {
					pubAddr = net.JoinHostPort(mip.IP, strconv.Itoa(cfg.SignOnPort))
					break
				}
			}
		} else if _, _, err := net.SplitHostPort(pubAddr); err != nil {
			pubAddr = net.JoinHostPort(pubAddr, strconv.Itoa(cfg.SignOnPort))
		}
		if pubAddr == "" {
			a.logAnn("无法自动获取公网 IP，请手动填写公网地址")
			return
		}

		a.annMu.Lock()
		a.annLastAdr = pubAddr
		id := a.annID
		a.annMu.Unlock()

		_, portStr, _ := net.SplitHostPort(pubAddr)
		portNum, _ := strconv.Atoi(portStr)
		now := time.Now().Unix()
		env, err := trackerproto.SignGameServer(id, trackerproto.GameServerPayload{
			V:             1,
			Action:        trackerproto.ActionAnnounce,
			Seq:           a.annSeq.Add(1),
			IssuedAt:      now,
			ExpiresAt:     now + trackerproto.DefaultServerTTLSec,
			Address:       pubAddr,
			SignOnPort:    uint16(portNum),
			LobbyPort:     uint16(cfg.LobbyPort),
			GamePort:      uint16(cfg.GamePort),
			Name:          cfg.Name,
			Region:        cfg.Region,
			Description:   cfg.Description,
			Tags:          splitCSV(cfg.Tags),
			MaxPlayers:    cfg.MaxPlayers,
			SourceURL:     cfg.SourceURL,
			IntegrityMode: cfg.IntegrityMode,
		})
		if err != nil {
			a.logAnn("签名失败: " + err.Error())
			return
		}
		raw, _ := json.Marshal(env)
		for _, m := range masters {
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, m+"/v1/announce", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				a.logAnn(fmt.Sprintf("注册 %s 失败: %v", m, err))
				continue
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
				a.logAnn(fmt.Sprintf("注册 %s 成功 (%s)", m, pubAddr))
			} else {
				a.logAnn(fmt.Sprintf("注册 %s 被拒绝 (%s): %s", m, resp.Status, strings.TrimSpace(string(body))))
			}
		}
	}

	send()
	for {
		wait := time.Duration(float64(90*time.Second) * (0.85 + rand.Float64()*0.30))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			send()
		}
	}
}

func (a *guiApp) stopAnnouncer() {
	a.annMu.Lock()
	if !a.annRunning {
		a.annMu.Unlock()
		return
	}
	cancel := a.annCancel
	lastAddr := a.annLastAdr
	masters := append([]string(nil), a.annActive...)
	id := a.annID
	a.annRunning = false
	a.annCancel = nil
	a.annMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if lastAddr != "" && len(masters) > 0 {
		_, portStr, _ := net.SplitHostPort(lastAddr)
		portNum, _ := strconv.Atoi(portStr)
		now := time.Now().Unix()
		if env, err := trackerproto.SignGameServer(id, trackerproto.GameServerPayload{
			V:          1,
			Action:     trackerproto.ActionWithdraw,
			Seq:        a.annSeq.Add(1),
			IssuedAt:   now,
			ExpiresAt:  now + trackerproto.DefaultWithdrawTTLSec,
			Address:    lastAddr,
			SignOnPort: uint16(portNum),
		}); err == nil {
			raw, _ := json.Marshal(env)
			client := &http.Client{Timeout: 3 * time.Second}
			for _, m := range masters {
				resp, err := client.Post(m+"/v1/announce", "application/json", bytes.NewReader(raw))
				if err == nil {
					_ = resp.Body.Close()
					a.logAnn("已发送下线通知 (withdraw) -> " + m)
				}
			}
		}
	}
	a.logAnn("注册服务已停止")
}

func (a *guiApp) handleMasterStart(w http.ResponseWriter, r *http.Request) {
	var cfg masterCfg
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(cfg.Listen) == "" {
		cfg.Listen = "127.0.0.1:13739"
	}
	var pubURLs []string
	for _, s := range splitCSV(cfg.PublicURLs) {
		norm, err := trackerproto.NormalizeMasterBaseURL(s, cfg.AllowPrivate)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("公开 URL 无效 %q: %v", s, err))
			return
		}
		pubURLs = append(pubURLs, norm)
	}
	if len(pubURLs) == 0 {
		if cfg.AllowPrivate {
			hp := cfg.Listen
			if strings.HasPrefix(hp, ":") {
				hp = "127.0.0.1" + hp
			}
			pubURLs = []string{"http://" + hp}
		} else {
			writeError(w, http.StatusBadRequest, "公网模式必须填写公开 HTTPS URL（或开启允许内网测试模式）")
			return
		}
	}

	a.stopMaster()

	ln, err := net.Listen("tcp4", cfg.Listen)
	if err != nil {
		writeError(w, http.StatusBadRequest, "监听端口失败: "+err.Error())
		return
	}

	stCfg := store.DefaultConfig()
	stCfg.AllowPrivateURLs = cfg.AllowPrivate
	stCfg.StatePath = filepath.Join(a.masterDataDir, "state.json")
	stCfg.TrustedKeysPath = strings.TrimSpace(cfg.TrustedKeys)
	st := store.New(stCfg, a.mstID.PubKeyString())
	pr := probe.New(probe.Options{AllowPrivate: cfg.AllowPrivate, Timeout: 2 * time.Second, CheckSourceURL: true}, 32)

	var dhtPort uint16
	if cfg.DHTEnable {
		if cfg.DHTHTTPPort <= 0 {
			cfg.DHTHTTPPort = trackerproto.DefaultDHTHTTPPort
		}
		if cfg.DHTUDPPort <= 0 {
			cfg.DHTUDPPort = trackerproto.DefaultDHTUDPPort
		}
		dhtPort = uint16(cfg.DHTHTTPPort)
	}

	apiSrv := httpapi.New(httpapi.ServerConfig{
		Identity:            a.mstID,
		Name:                cfg.Name,
		Region:              cfg.Region,
		PublicURLs:          pubURLs,
		DHTPort:             dhtPort,
		AllowPrivate:        cfg.AllowPrivate,
		StrictSourceIPMatch: !cfg.AllowPrivate,
	}, st, pr)

	ctx, cancel := context.WithCancel(context.Background())
	ge := gossip.New(gossip.Config{
		Interval:         45 * time.Second,
		ReverifyInterval: 120 * time.Second,
		Fanout:           3,
		VerifyWorkers:    8,
		AllowPrivate:     cfg.AllowPrivate,
	}, st, pr, apiSrv.SelfEnvelope, log.New(io.Discard, "", 0))
	apiSrv.SetGossip(ge)
	ge.Start(ctx, splitCSV(cfg.Seeds))

	mainSrv := &http.Server{Handler: apiSrv.MainHandler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second}
	go func() {
		if err := mainSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.logMst("HTTP 错误: " + err.Error())
		}
	}()

	var dhtSrv *http.Server
	if cfg.DHTEnable {
		dhtLn, derr := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.DHTHTTPPort))
		if derr == nil {
			dhtSrv = &http.Server{Handler: apiSrv.DHTDiscoveryHandler(), ReadHeaderTimeout: 5 * time.Second}
			go func() { _ = dhtSrv.Serve(dhtLn) }()
			a.logMst(fmt.Sprintf("DHT 只读发现端口已监听 :%d", cfg.DHTHTTPPort))

			dhtCfg := dht.Config{
				BindAddr:         fmt.Sprintf(":%d", cfg.DHTUDPPort),
				BootstrapRouters: splitCSV(cfg.DHTRouters),
				AllowPrivate:     cfg.AllowPrivate,
				QueryTimeout:     2 * time.Second,
			}
			ih := trackerproto.DHTRendezvousInfoHash()
			go func() {
				for {
					annCtx, c := context.WithTimeout(ctx, 20*time.Second)
					acked, err := dht.Announce(annCtx, ih, dhtPort, dhtCfg)
					c()
					if err != nil {
						a.logMst(fmt.Sprintf("DHT 宣告告警: %v (acked=%d)", err, acked))
					} else {
						a.logMst(fmt.Sprintf("DHT announce_peer 成功 (acked=%d, port=%d)", acked, dhtPort))
					}
					wait := 20 * time.Minute
					if acked == 0 {
						wait = 30 * time.Second
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(wait):
					}
				}
			}()
		} else {
			a.logMst("DHT 端口监听失败: " + derr.Error())
		}
	}

	a.mstMu.Lock()
	a.mstCfg = cfg
	a.mstRunning = true
	a.mstCancel = cancel
	a.mstHTTP = mainSrv
	a.mstDHTHTTP = dhtSrv
	a.mstStore = st
	a.mstLogs = appendLog(a.mstLogs, fmt.Sprintf("Master 节点已启动: %s (对外地址: %s)", ln.Addr().String(), strings.Join(pubURLs, ", ")))
	a.mstMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": true, "public_urls": pubURLs})
}

func (a *guiApp) handleMasterStop(w http.ResponseWriter, r *http.Request) {
	a.stopMaster()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": false})
}

func (a *guiApp) stopMaster() {
	a.mstMu.Lock()
	if !a.mstRunning {
		a.mstMu.Unlock()
		return
	}
	cancel := a.mstCancel
	mainSrv := a.mstHTTP
	dhtSrv := a.mstDHTHTTP
	st := a.mstStore
	a.mstRunning = false
	a.mstCancel = nil
	a.mstHTTP = nil
	a.mstDHTHTTP = nil
	a.mstMu.Unlock()

	if cancel != nil {
		cancel()
	}
	ctx, c := context.WithTimeout(context.Background(), 3*time.Second)
	defer c()
	if mainSrv != nil {
		_ = mainSrv.Shutdown(ctx)
	}
	if dhtSrv != nil {
		_ = dhtSrv.Shutdown(ctx)
	}
	if st != nil {
		_ = st.SaveState()
	}
	a.logMst("Master 节点已停止")
}

func (a *guiApp) logAnn(msg string) {
	a.annMu.Lock()
	a.annLogs = appendLog(a.annLogs, msg)
	a.annMu.Unlock()
}

func (a *guiApp) logMst(msg string) {
	a.mstMu.Lock()
	a.mstLogs = appendLog(a.mstLogs, msg)
	a.mstMu.Unlock()
}

func appendLog(logs []string, msg string) []string {
	line := time.Now().Format("15:04:05") + "  " + msg
	logs = append(logs, line)
	if len(logs) > 80 {
		logs = logs[len(logs)-80:]
	}
	return logs
}

func (a *guiApp) upsertMaster(entry trackerproto.ClientMasterEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	upsertMasterIn(&a.pool, entry)
}

func (a *guiApp) savePool() error {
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

func runGUIRescueDHT(ctx context.Context, pool *trackerproto.ClientMastersFile, client *http.Client, routers []string, allowPrivate bool) int {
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

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}
