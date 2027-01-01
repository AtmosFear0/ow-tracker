// Command ow-master runs a decentralized OpenWatch Master Server node supporting
// Multi-Tracker announcements, active OpenWatch verification, Master-to-Master Gossip,
// PEX peer sharing, optional community verified-keys badges, and BEP-5 Mainline DHT fallback.
package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ow-tracker/internal/dht"
	"ow-tracker/internal/gossip"
	"ow-tracker/internal/httpapi"
	"ow-tracker/internal/probe"
	"ow-tracker/internal/store"
	"ow-tracker/pkg/trackerproto"
)

func main() {
	var (
		listenAddr       = flag.String("listen", fmt.Sprintf(":%d", trackerproto.DefaultMasterHTTPPort), "primary HTTP listen address (put behind Caddy/Nginx HTTPS in production)")
		publicURLsRaw    = flag.String("public-urls", "", "comma-separated public base URLs advertised to peers/clients (e.g. https://master.example.org)")
		name             = flag.String("name", "", "human-readable Master Server name")
		region           = flag.String("region", "global", "region tag (e.g. ap-east, eu-central, na-west)")
		dataDir          = flag.String("data-dir", "./master-data", "directory for master_identity.key and state.json")
		trustedKeysPath  = flag.String("trusted-keys", "", "optional path to community verified-keys JSON file")
		seedsRaw         = flag.String("seeds", "", "comma-separated seed Master URLs for Gossip bootstrap")
		dhtEnable        = flag.Bool("dht-enable", false, "enable BEP-5 Mainline DHT announce + read-only discovery HTTP listener")
		dhtHTTPListen    = flag.String("dht-http-listen", fmt.Sprintf(":%d", trackerproto.DefaultDHTHTTPPort), "read-only HTTP listener for DHT-bootstrapped clients (/v1/info, /v1/peers only)")
		dhtAnnouncePort  = flag.Int("dht-announce-port", trackerproto.DefaultDHTHTTPPort, "public TCP port announced to BEP-5 DHT")
		dhtUDPBind       = flag.String("dht-udp-bind", fmt.Sprintf(":%d", trackerproto.DefaultDHTUDPPort), "UDP bind address for BEP-5 DHT client")
		dhtRoutersRaw    = flag.String("dht-routers", "", "comma-separated BEP-5 DHT bootstrap routers (empty = default public routers)")
		checkSourceURL   = flag.Bool("check-source-url", true, "check that announced --source-url returns public HTTP 2xx/3xx")
		requireSourceURL = flag.Bool("require-source-url", false, "reject game servers whose --source-url is unreachable")
		strictSourceIP   = flag.Bool("strict-source-ip", true, "require direct /v1/announce caller IP to match resolved server IP")
		trustedProxies   = flag.String("trusted-proxies", "127.0.0.1/32,::1/128", "comma-separated reverse-proxy CIDRs trusted for X-Forwarded-For")
		allowPrivate     = flag.Bool("allow-private", false, "allow private/loopback IPs (for local LAN or testing ONLY)")
		maxServers       = flag.Int("max-servers", 2000, "maximum active game servers stored")
		maxPerIP         = flag.Int("max-per-ip", 3, "maximum active game servers per IP")
		maxPer24         = flag.Int("max-per-24", 5, "maximum active game servers per /24 subnet")
	)
	flag.Parse()

	logger := log.New(os.Stdout, "[ow-master] ", log.LstdFlags)

	if err := os.MkdirAll(*dataDir, 0755); err != nil {
		logger.Fatalf("create data-dir %s: %v", *dataDir, err)
	}
	idPath := filepath.Join(*dataDir, "master_identity.key")
	id, created, err := trackerproto.LoadOrCreateIdentity(idPath)
	if err != nil {
		logger.Fatalf("load identity: %v", err)
	}
	if created {
		logger.Printf("generated new Master Ed25519 identity at %s", idPath)
	}

	var pubURLs []string
	for _, raw := range splitCSV(*publicURLsRaw) {
		norm, err := trackerproto.NormalizeMasterBaseURL(raw, *allowPrivate)
		if err != nil {
			logger.Fatalf("invalid --public-urls entry %q: %v", raw, err)
		}
		pubURLs = append(pubURLs, norm)
	}
	if len(pubURLs) == 0 {
		if *allowPrivate {
			hostPort := *listenAddr
			if strings.HasPrefix(hostPort, ":") {
				hostPort = "127.0.0.1" + hostPort
			}
			pubURLs = []string{"http://" + hostPort}
			logger.Printf("warning: --public-urls omitted; defaulting to %s (-allow-private mode)", pubURLs[0])
		} else {
			logger.Fatal("--public-urls is required in public mode (e.g. --public-urls https://master.example.org)")
		}
	}

	var proxyPrefixes []netip.Prefix
	for _, cidr := range splitCSV(*trustedProxies) {
		p, err := netip.ParsePrefix(cidr)
		if err != nil {
			logger.Fatalf("invalid --trusted-proxies CIDR %q: %v", cidr, err)
		}
		proxyPrefixes = append(proxyPrefixes, p)
	}

	stCfg := store.DefaultConfig()
	stCfg.MaxServers = *maxServers
	stCfg.MaxServersPerIP = *maxPerIP
	stCfg.MaxServersPer24 = *maxPer24
	stCfg.AllowPrivateURLs = *allowPrivate
	stCfg.StatePath = filepath.Join(*dataDir, "state.json")
	stCfg.TrustedKeysPath = *trustedKeysPath
	st := store.New(stCfg, id.PubKeyString())

	pr := probe.New(probe.Options{
		AllowPrivate:   *allowPrivate,
		Timeout:        2 * time.Second,
		CheckSourceURL: *checkSourceURL,
		RequireSource:  *requireSourceURL,
	}, 32)

	var dhtPort uint16
	if *dhtEnable {
		dhtPort = uint16(*dhtAnnouncePort)
	}

	apiSrv := httpapi.New(httpapi.ServerConfig{
		Identity:            id,
		Name:                *name,
		Region:              *region,
		PublicURLs:          pubURLs,
		DHTPort:             dhtPort,
		MaxServers:          *maxServers,
		AllowPrivate:        *allowPrivate,
		StrictSourceIPMatch: *strictSourceIP,
		TrustedProxies:      proxyPrefixes,
	}, st, pr)

	gossipEng := gossip.New(gossip.Config{
		Interval:         45 * time.Second,
		ReverifyInterval: 120 * time.Second,
		Fanout:           3,
		VerifyWorkers:    8,
		VerifyQueueSize:  256,
		AllowPrivate:     *allowPrivate,
	}, st, pr, apiSrv.SelfEnvelope, logger)
	apiSrv.SetGossip(gossipEng)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	gossipEng.Start(ctx, splitCSV(*seedsRaw))

	// Periodic state persistence + trusted-keys hot reload.
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := st.SaveState(); err != nil {
					logger.Printf("save state error: %v", err)
				}
				if *trustedKeysPath != "" {
					if err := st.ReloadTrustedKeys(); err != nil {
						logger.Printf("reload trusted keys error: %v", err)
					}
				}
			}
		}
	}()

	// Optional BEP-5 DHT read-only HTTP discovery server + periodic announce_peer.
	var dhtHTTPServer *http.Server
	if *dhtEnable {
		dhtHTTPServer = &http.Server{
			Addr:              *dhtHTTPListen,
			Handler:           apiSrv.DHTDiscoveryHandler(),
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout:      10 * time.Second,
		}
		go func() {
			logger.Printf("DHT read-only discovery HTTP listening on %s (/v1/info, /v1/peers only)", *dhtHTTPListen)
			if err := dhtHTTPServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				logger.Printf("DHT HTTP error: %v", err)
			}
		}()

		dhtCfg := dht.Config{
			BindAddr:         *dhtUDPBind,
			BootstrapRouters: splitCSV(*dhtRoutersRaw),
			AllowPrivate:     *allowPrivate,
			QueryTimeout:     2 * time.Second,
		}
		infoHash := trackerproto.DHTRendezvousInfoHash()
		go func() {
			doAnnounce := func() int {
				annCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				acked, err := dht.Announce(annCtx, infoHash, dhtPort, dhtCfg)
				if err != nil {
					logger.Printf("DHT announce warning: %v (acked=%d)", err, acked)
				} else {
					logger.Printf("DHT announce_peer ok (info_hash=%s port=%d acked=%d)", hex.EncodeToString(infoHash[:]), dhtPort, acked)
				}
				return acked
			}
			acked := doAnnounce()
			for {
				wait := 20 * time.Minute
				if acked == 0 {
					wait = 30 * time.Second
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
					acked = doAnnounce()
				}
			}
		}()
	}

	mainHTTPServer := &http.Server{
		Addr:              *listenAddr,
		Handler:           apiSrv.MainHandler(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ih := trackerproto.DHTRendezvousInfoHash()
	logger.Printf("OpenWatch Master Server starting")
	logger.Printf("  Master ID:     %s", id.ShortID())
	logger.Printf("  Public Key:    %s", id.PubKeyString())
	logger.Printf("  Public URLs:   %s", strings.Join(pubURLs, ", "))
	logger.Printf("  Listen:        %s", *listenAddr)
	logger.Printf("  DHT InfoHash:  %s (enabled=%v)", hex.EncodeToString(ih[:]), *dhtEnable)

	go func() {
		if err := mainHTTPServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatalf("HTTP server error: %v", err)
		}
	}()

	<-ctx.Done()
	logger.Printf("shutting down Master Server...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = mainHTTPServer.Shutdown(shutCtx)
	if dhtHTTPServer != nil {
		_ = dhtHTTPServer.Shutdown(shutCtx)
	}
	if err := st.SaveState(); err != nil {
		logger.Printf("final state save failed: %v", err)
	}
	logger.Printf("shutdown complete")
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
