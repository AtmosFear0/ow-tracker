package dht

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"ow-tracker/pkg/trackerproto"
)

func TestBencodeRoundTrip(t *testing.T) {
	ih := trackerproto.DHTRendezvousInfoHash()
	in := map[string]any{
		"t": []byte("aa"),
		"y": "q",
		"q": "get_peers",
		"a": map[string]any{
			"id":        []byte("01234567890123456789"),
			"info_hash": ih[:],
			"port":      13740,
		},
	}
	enc, err := EncodeBencode(in)
	if err != nil {
		t.Fatalf("EncodeBencode: %v", err)
	}
	dec, err := DecodeBencode(enc)
	if err != nil {
		t.Fatalf("DecodeBencode: %v", err)
	}
	m, ok := dec.(map[string]any)
	if !ok {
		t.Fatalf("expected map, got %T", dec)
	}
	if string(m["q"].([]byte)) != "get_peers" {
		t.Fatalf("unexpected q: %v", m["q"])
	}
	a := m["a"].(map[string]any)
	if a["port"].(int64) != 13740 {
		t.Fatalf("unexpected port: %v", a["port"])
	}
}

func TestBEP5AnnounceAndLookupLoopback(t *testing.T) {
	// Start a mock BEP-5 DHT router on 127.0.0.1:0 that handles get_peers and announce_peer.
	srv, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	var (
		mu    sync.Mutex
		peers = make(map[string][][]byte) // info_hash -> compact 6-byte peers
	)
	nodeID := []byte("MOCKDHTROUTER0000001")
	token := []byte("tok123")

	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := srv.ReadFrom(buf)
			if err != nil {
				return
			}
			val, err := DecodeBencode(buf[:n])
			if err != nil {
				continue
			}
			msg, ok := val.(map[string]any)
			if !ok {
				continue
			}
			tx, _ := msg["t"].([]byte)
			q, _ := msg["q"].([]byte)
			a, _ := msg["a"].(map[string]any)
			ih, _ := a["info_hash"].([]byte)

			switch string(q) {
			case "get_peers":
				mu.Lock()
				list := append([][]byte(nil), peers[string(ih)]...)
				mu.Unlock()
				r := map[string]any{
					"id":    nodeID,
					"token": token,
				}
				if len(list) > 0 {
					vals := make([]any, 0, len(list))
					for _, p := range list {
						vals = append(vals, p)
					}
					r["values"] = vals
				}
				rep, _ := EncodeBencode(map[string]any{"t": tx, "y": "r", "r": r})
				_, _ = srv.WriteTo(rep, addr)

			case "announce_peer":
				port := uint16(a["port"].(int64))
				udpFrom := addr.(*net.UDPAddr)
				ip4 := udpFrom.IP.To4()
				compact := make([]byte, 6)
				copy(compact[0:4], ip4)
				binary.BigEndian.PutUint16(compact[4:6], port)
				mu.Lock()
				peers[string(ih)] = append(peers[string(ih)], compact)
				mu.Unlock()
				rep, _ := EncodeBencode(map[string]any{
					"t": tx,
					"y": "r",
					"r": map[string]any{"id": nodeID},
				})
				_, _ = srv.WriteTo(rep, addr)
			}
		}
	}()

	ih := trackerproto.DHTRendezvousInfoHash()
	cfg := Config{
		BootstrapRouters: []string{srv.LocalAddr().String()},
		AllowPrivate:     true,
		QueryTimeout:     time.Second,
	}

	acked, err := Announce(context.Background(), ih, 13740, cfg)
	if err != nil || acked != 1 {
		t.Fatalf("Announce: acked=%d err=%v", acked, err)
	}

	res, err := Lookup(context.Background(), ih, cfg)
	if err != nil {
		t.Fatalf("Lookup failed: %v", err)
	}
	if len(res.Peers) != 1 || res.Peers[0].IP != netip.MustParseAddr("127.0.0.1") || res.Peers[0].Port != 13740 {
		t.Fatalf("unexpected Lookup peers: %+v", res.Peers)
	}
}
