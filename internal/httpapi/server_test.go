package httpapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"ow-tracker/internal/gossip"
	"ow-tracker/internal/probe"
	"ow-tracker/internal/store"
	"ow-tracker/pkg/trackerproto"
)

func startFakeGameServer(t *testing.T, players uint32) (addr string, signOnPort, lobbyPort uint16, stop func()) {
	t.Helper()
	lobbyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lobbyPort = uint16(lobbyLn.Addr().(*net.TCPAddr).Port)
	signOnLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		lobbyLn.Close()
		t.Fatal(err)
	}
	signOnPort = uint16(signOnLn.Addr().(*net.TCPAddr).Port)

	go func() {
		for {
			c, err := lobbyLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var req [17]byte
				if _, err := io.ReadFull(conn, req[:]); err != nil {
					return
				}
				var rep [21]byte
				copy(rep[:5], "OWLR1")
				copy(rep[5:17], req[5:17])
				binary.BigEndian.PutUint32(rep[17:21], players)
				_, _ = conn.Write(rep[:])
			}(c)
		}
	}()

	go func() {
		infoJSON, _ := json.Marshal(probe.ServerInfo{
			LobbyPort: lobbyPort,
			Version:   "v1.0.8",
			Commit:    "feedbeef",
			Protocol:  1,
		})
		for {
			c, err := signOnLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var req [5]byte
				if _, err := io.ReadFull(conn, req[:]); err != nil {
					return
				}
				if string(req[:4]) == "OWS3" && req[4] == 10 {
					rep := make([]byte, 0, 7+len(infoJSON))
					rep = append(rep, "OWS3"...)
					rep = append(rep, 10)
					var sz [2]byte
					binary.BigEndian.PutUint16(sz[:], uint16(len(infoJSON)))
					rep = append(rep, sz[:]...)
					rep = append(rep, infoJSON...)
					_, _ = conn.Write(rep)
				}
			}(c)
		}
	}()

	return signOnLn.Addr().String(), signOnPort, lobbyPort, func() {
		_ = signOnLn.Close()
		_ = lobbyLn.Close()
	}
}

func startTestMaster(t *testing.T, name string) (*Server, *gossip.Engine, *httptest.Server, func()) {
	t.Helper()
	id, err := trackerproto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	stCfg := store.DefaultConfig()
	stCfg.AllowPrivateURLs = true
	st := store.New(stCfg, id.PubKeyString())
	pr := probe.New(probe.Options{AllowPrivate: true, Timeout: time.Second}, 8)

	var srv *Server
	var ts *httptest.Server
	srv = New(ServerConfig{
		Identity:            id,
		Name:                name,
		Region:              "ap-east",
		PublicURLs:          []string{"http://127.0.0.1:1"}, // updated after ts.Start
		AllowPrivate:        true,
		StrictSourceIPMatch: true,
		AnnounceRatePerMin:  60,
		ReadRatePerMin:      300,
	}, st, pr)
	ts = httptest.NewServer(srv.MainHandler())
	srv.cfg.PublicURLs = []string{ts.URL}

	ctx, cancel := context.WithCancel(context.Background())
	ge := gossip.New(gossip.Config{
		Interval:         time.Minute,
		ReverifyInterval: time.Minute,
		Fanout:           3,
		VerifyWorkers:    4,
		AllowPrivate:     true,
	}, st, pr, srv.SelfEnvelope, nil)
	srv.SetGossip(ge)
	ge.Start(ctx, nil)

	return srv, ge, ts, func() {
		cancel()
		ts.Close()
	}
}

func TestTwoMasterAnnounceGossipPEXAndOpenWatchExport(t *testing.T) {
	gameAddr, signOnPort, lobbyPort, stopGame := startFakeGameServer(t, 12)
	defer stopGame()

	masterA, _, tsA, stopA := startTestMaster(t, "Master-A")
	defer stopA()
	_, gossipB, tsB, stopB := startTestMaster(t, "Master-B")
	defer stopB()

	// Seed Master B with Master A.
	gossipB.BootstrapSeeds(context.Background(), []string{tsA.URL})

	// Game Server announces to Master A.
	gsID, _ := trackerproto.GenerateIdentity()
	masterA.store.SetTrustedKey(gsID.PubKeyString(), "Verified")
	now := time.Now().Unix()
	env, err := trackerproto.SignGameServer(gsID, trackerproto.GameServerPayload{
		V:          1,
		Action:     trackerproto.ActionAnnounce,
		Seq:        1,
		IssuedAt:   now,
		ExpiresAt:  now + 300,
		Address:    gameAddr,
		SignOnPort: signOnPort,
		LobbyPort:  lobbyPort,
		Name:       "Live Mock OpenWatch",
		Region:     "ap-east",
		MaxPlayers: 24,
		SourceURL:  "https://example.org/openwatch",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(env)
	resp, err := http.Post(tsA.URL+"/v1/announce", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("announce failed: %s: %s", resp.Status, string(body))
	}

	// Trigger one Gossip round on Master B -> Master B pulls from A & independently probes game server!
	gossipB.SyncOnce(context.Background())

	// Poll Master B until async verification worker admits the game server.
	deadline := time.Now().Add(3 * time.Second)
	var listResp trackerproto.ServersResponse
	for time.Now().Before(deadline) {
		r, err := http.Get(tsB.URL + "/v1/servers?include_masters=1")
		if err == nil {
			_ = json.NewDecoder(r.Body).Decode(&listResp)
			_ = r.Body.Close()
			if len(listResp.Servers) == 1 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(listResp.Servers) != 1 {
		t.Fatalf("Master B did not converge game server via Gossip+Verify; got %d servers", len(listResp.Servers))
	}
	if listResp.Servers[0].Verified.Players != 12 || listResp.Servers[0].Verified.ServerVersion != "v1.0.8" {
		t.Fatalf("Master B verification mismatch: %+v", listResp.Servers[0].Verified)
	}
	if len(listResp.Masters) != 1 {
		t.Fatalf("Master B PEX did not return Master A; got %d masters", len(listResp.Masters))
	}

	// Verify OpenWatch native servers.json export on Master A.
	owResp, err := http.Get(tsA.URL + "/v1/servers?format=openwatch")
	if err != nil {
		t.Fatal(err)
	}
	defer owResp.Body.Close()
	var owFile trackerproto.OpenWatchServersFile
	if err := json.NewDecoder(owResp.Body).Decode(&owFile); err != nil {
		t.Fatal(err)
	}
	if owFile.Version != 1 || len(owFile.Servers) != 1 || owFile.Servers[0].Address != gameAddr {
		t.Fatalf("unexpected openwatch export: %+v", owFile)
	}

	// Verify DHT Discovery handler is strictly read-only (blocks POST /v1/announce).
	dhtTS := httptest.NewServer(masterA.DHTDiscoveryHandler())
	defer dhtTS.Close()
	infoResp, err := http.Get(dhtTS.URL + "/v1/info")
	if err != nil || infoResp.StatusCode != http.StatusOK {
		t.Fatalf("DHT /v1/info failed: err=%v status=%v", err, infoResp)
	}
	_ = infoResp.Body.Close()
	badAnn, err := http.Post(dhtTS.URL+"/v1/announce", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_ = badAnn.Body.Close()
	if badAnn.StatusCode == http.StatusOK {
		t.Fatal("DHT read-only listener accepted POST /v1/announce")
	}

	// Verify withdraw removes server on Master A and propagates to Master B.
	wEnv, _ := trackerproto.SignGameServer(gsID, trackerproto.GameServerPayload{
		V:          1,
		Action:     trackerproto.ActionWithdraw,
		Seq:        2,
		IssuedAt:   now + 2,
		ExpiresAt:  now + 122,
		Address:    gameAddr,
		SignOnPort: signOnPort,
	})
	wRaw, _ := json.Marshal(wEnv)
	wResp, err := http.Post(tsA.URL+"/v1/announce", "application/json", bytes.NewReader(wRaw))
	if err != nil || wResp.StatusCode != http.StatusOK {
		t.Fatalf("withdraw failed: err=%v", err)
	}
	_ = wResp.Body.Close()

	gossipB.SyncOnce(context.Background())
	r2, err := http.Get(tsB.URL + "/v1/servers")
	if err != nil {
		t.Fatal(err)
	}
	var list2 trackerproto.ServersResponse
	_ = json.NewDecoder(r2.Body).Decode(&list2)
	_ = r2.Body.Close()
	if len(list2.Servers) != 0 {
		t.Fatalf("withdrawn server still present on Master B: %d", len(list2.Servers))
	}

	// Also ensure GET /v1/myip and GET / HTML render cleanly.
	myIPResp, err := http.Get(tsA.URL + "/v1/myip")
	if err != nil || myIPResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/myip failed: %v", err)
	}
	_ = myIPResp.Body.Close()

	homeResp, err := http.Get(tsA.URL + "/")
	if err != nil || homeResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / failed: %v", err)
	}
	_ = homeResp.Body.Close()
	_ = strconv.Itoa(int(signOnPort))
}
