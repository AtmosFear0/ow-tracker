package dht

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"time"

	"ow-tracker/pkg/trackerproto"
)

// DefaultBootstrapRouters are well-known public BitTorrent Mainline DHT bootstrap nodes.
// Operators can override or clear these via CLI flags/config so nothing is forced.
var DefaultBootstrapRouters = []string{
	"router.bittorrent.com:6881",
	"dht.transmissionbt.com:6881",
	"router.utorrent.com:6881",
}

// Config configures the BEP-5 DHT lookup/announcer client.
type Config struct {
	BindAddr         string        // UDP bind address (default ":0" for ephemeral client, or ":13741" for Master).
	BootstrapRouters []string      // Initial DHT routers; defaults to DefaultBootstrapRouters if empty.
	AllowPrivate     bool          // Allow private/loopback peers (ONLY for local integration testing).
	QueryTimeout     time.Duration // Per-UDP RPC timeout (default 2s).
	MaxCandidates    int           // Max unique peer endpoints returned by Lookup (default 16).
}

// PeerAddr is a discovered IPv4:Port endpoint from BEP-5 get_peers.
type PeerAddr struct {
	IP   netip.Addr
	Port uint16
}

// String returns "ip:port".
func (p PeerAddr) String() string {
	return net.JoinHostPort(p.IP.String(), strconv.Itoa(int(p.Port)))
}

type compactNode struct {
	ID   [20]byte
	Addr *net.UDPAddr
}

type responderToken struct {
	ID    [20]byte
	Addr  *net.UDPAddr
	Token []byte
}

// LookupResult holds discovered peers and the closest responding DHT nodes (with tokens for announce_peer).
type LookupResult struct {
	Peers      []PeerAddr
	Responders []responderToken
}

// Lookup performs an ephemeral BEP-5 iterative get_peers traversal for infoHash and returns
// up to cfg.MaxCandidates unique IPv4:Port peers.
func Lookup(ctx context.Context, infoHash [20]byte, cfg Config) (LookupResult, error) {
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = 2 * time.Second
	}
	if cfg.MaxCandidates <= 0 {
		cfg.MaxCandidates = 16
	}
	if len(cfg.BootstrapRouters) == 0 {
		cfg.BootstrapRouters = DefaultBootstrapRouters
	}
	bind := cfg.BindAddr
	if bind == "" {
		bind = ":0"
	}

	var selfID [20]byte
	_, _ = rand.Read(selfID[:])

	conn, err := net.ListenPacket("udp4", bind)
	if err != nil {
		return LookupResult{}, fmt.Errorf("dht listen %s: %w", bind, err)
	}
	defer conn.Close()

	return runIterativeGetPeers(ctx, conn, selfID, infoHash, cfg)
}

// Announce performs a BEP-5 get_peers traversal for infoHash and sends announce_peer(port)
// to the closest responding DHT nodes (up to 8 nodes). Returns number of successful announces.
func Announce(ctx context.Context, infoHash [20]byte, announcePort uint16, cfg Config) (int, error) {
	if announcePort == 0 {
		return 0, errors.New("dht: announce port must be > 0")
	}
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = 2 * time.Second
	}
	if cfg.MaxCandidates <= 0 {
		cfg.MaxCandidates = 16
	}
	if len(cfg.BootstrapRouters) == 0 {
		cfg.BootstrapRouters = DefaultBootstrapRouters
	}
	bind := cfg.BindAddr
	if bind == "" {
		bind = ":0"
	}

	var selfID [20]byte
	_, _ = rand.Read(selfID[:])

	conn, err := net.ListenPacket("udp4", bind)
	if err != nil {
		return 0, fmt.Errorf("dht listen %s: %w", bind, err)
	}
	defer conn.Close()

	res, err := runIterativeGetPeers(ctx, conn, selfID, infoHash, cfg)
	if err != nil && len(res.Responders) == 0 {
		return 0, err
	}

	// Sort responders by XOR distance to infoHash and announce to the closest 8.
	sort.Slice(res.Responders, func(i, j int) bool {
		return xorLess(res.Responders[i].ID, res.Responders[j].ID, infoHash)
	})
	targets := res.Responders
	if len(targets) > 8 {
		targets = targets[:8]
	}

	// Send announce_peer concurrently to closest nodes with valid tokens.
	var (
		wg       sync.WaitGroup
		readWG   sync.WaitGroup
		mu       sync.Mutex
		acked    int
		pending  = make(map[string]chan map[string]any)
		pendMu   sync.Mutex
		stopRead = make(chan struct{})
	)
	readWG.Add(1)
	go func() {
		defer readWG.Done()
		buf := make([]byte, 2048)
		for {
			select {
			case <-stopRead:
				return
			default:
			}
			_ = conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			n, _, rerr := conn.ReadFrom(buf)
			select {
			case <-stopRead:
				return
			default:
			}
			if rerr != nil {
				continue
			}
			val, derr := DecodeBencode(buf[:n])
			if derr != nil {
				continue
			}
			msg, ok := val.(map[string]any)
			if !ok {
				continue
			}
			txBytes, _ := msg["t"].([]byte)
			if len(txBytes) == 0 {
				continue
			}
			pendMu.Lock()
			ch := pending[string(txBytes)]
			pendMu.Unlock()
			if ch != nil {
				select {
				case ch <- msg:
				default:
				}
			}
		}
	}()
	defer func() {
		close(stopRead)
		_ = conn.SetReadDeadline(time.Now())
		readWG.Wait()
	}()

	for i, target := range targets {
		if len(target.Token) == 0 {
			continue
		}
		wg.Add(1)
		go func(idx int, rt responderToken) {
			defer wg.Done()
			tx := []byte{byte('a'), byte(idx)}
			ch := make(chan map[string]any, 1)
			pendMu.Lock()
			pending[string(tx)] = ch
			pendMu.Unlock()
			defer func() {
				pendMu.Lock()
				delete(pending, string(tx))
				pendMu.Unlock()
			}()

			pkt, err := EncodeBencode(map[string]any{
				"t": tx,
				"y": "q",
				"q": "announce_peer",
				"a": map[string]any{
					"id":           selfID[:],
					"implied_port": 0,
					"info_hash":    infoHash[:],
					"port":         int(announcePort),
					"token":        rt.Token,
				},
			})
			if err != nil {
				return
			}
			if _, err := conn.WriteTo(pkt, rt.Addr); err != nil {
				return
			}
			select {
			case resp := <-ch:
				if y, _ := resp["y"].([]byte); string(y) == "r" {
					mu.Lock()
					acked++
					mu.Unlock()
				}
			case <-time.After(cfg.QueryTimeout):
			case <-ctx.Done():
			}
		}(i, target)
	}
	wg.Wait()
	return acked, nil
}

func runIterativeGetPeers(ctx context.Context, conn net.PacketConn, selfID, infoHash [20]byte, cfg Config) (LookupResult, error) {
	if cfg.MaxCandidates <= 0 {
		cfg.MaxCandidates = 16
	}
	// Resolve bootstrap routers into initial candidate nodes.
	var (
		frontier  []compactNode
		queried   = make(map[string]bool)
		seenPeers = make(map[string]bool)
		result    LookupResult
	)
	for _, r := range cfg.BootstrapRouters {
		udpAddr, err := net.ResolveUDPAddr("udp4", r)
		if err != nil || udpAddr == nil {
			continue
		}
		frontier = append(frontier, compactNode{Addr: udpAddr})
	}
	if len(frontier) == 0 {
		return result, errors.New("dht: no bootstrap routers resolved")
	}

	// Background UDP reader dispatching by transaction ID.
	type incoming struct {
		msg  map[string]any
		from *net.UDPAddr
	}
	var (
		pendMu   sync.Mutex
		readWG   sync.WaitGroup
		pending  = make(map[string]chan incoming)
		stopRead = make(chan struct{})
	)
	readWG.Add(1)
	go func() {
		defer readWG.Done()
		buf := make([]byte, 4096)
		for {
			select {
			case <-stopRead:
				return
			default:
			}
			_ = conn.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			n, addr, err := conn.ReadFrom(buf)
			select {
			case <-stopRead:
				return
			default:
			}
			if err != nil {
				continue
			}
			udpFrom, _ := addr.(*net.UDPAddr)
			val, derr := DecodeBencode(buf[:n])
			if derr != nil {
				continue
			}
			msg, ok := val.(map[string]any)
			if !ok {
				continue
			}
			txBytes, _ := msg["t"].([]byte)
			if len(txBytes) == 0 {
				continue
			}
			pendMu.Lock()
			ch := pending[string(txBytes)]
			pendMu.Unlock()
			if ch != nil {
				select {
				case ch <- incoming{msg: msg, from: udpFrom}:
				default:
				}
			}
		}
	}()
	defer func() {
		close(stopRead)
		_ = conn.SetReadDeadline(time.Now())
		readWG.Wait()
	}()

	// Iterative Kademlia lookup: up to 6 rounds, alpha=6 concurrent queries per round.
	const (
		maxRounds = 6
		alpha     = 6
	)
	txSeq := uint16(1)
	for round := 0; round < maxRounds; round++ {
		if ctx.Err() != nil || len(result.Peers) >= cfg.MaxCandidates {
			break
		}
		// Pick up to alpha unqueried nodes closest to infoHash.
		sort.Slice(frontier, func(i, j int) bool {
			return xorLess(frontier[i].ID, frontier[j].ID, infoHash)
		})
		var batch []compactNode
		for _, n := range frontier {
			key := n.Addr.String()
			if queried[key] {
				continue
			}
			queried[key] = true
			batch = append(batch, n)
			if len(batch) >= alpha {
				break
			}
		}
		if len(batch) == 0 {
			break
		}

		var (
			wg        sync.WaitGroup
			roundMu   sync.Mutex
			nextNodes []compactNode
		)
		for _, node := range batch {
			txSeq++
			var tx [2]byte
			binary.BigEndian.PutUint16(tx[:], txSeq)
			ch := make(chan incoming, 1)
			pendMu.Lock()
			pending[string(tx[:])] = ch
			pendMu.Unlock()

			wg.Add(1)
			go func(target compactNode, txID [2]byte, respCh chan incoming) {
				defer wg.Done()
				defer func() {
					pendMu.Lock()
					delete(pending, string(txID[:]))
					pendMu.Unlock()
				}()

				pkt, err := EncodeBencode(map[string]any{
					"t": txID[:],
					"y": "q",
					"q": "get_peers",
					"a": map[string]any{
						"id":        selfID[:],
						"info_hash": infoHash[:],
					},
				})
				if err != nil {
					return
				}
				if _, err := conn.WriteTo(pkt, target.Addr); err != nil {
					return
				}
				select {
				case inc := <-respCh:
					rDict, ok := inc.msg["r"].(map[string]any)
					if !ok {
						return
					}
					var nodeID [20]byte
					if idBytes, ok := rDict["id"].([]byte); ok && len(idBytes) == 20 {
						copy(nodeID[:], idBytes)
					}
					token, _ := rDict["token"].([]byte)

					roundMu.Lock()
					if len(token) > 0 {
						result.Responders = append(result.Responders, responderToken{
							ID:    nodeID,
							Addr:  target.Addr,
							Token: token,
						})
					}
					// Parse "values" (list of 6-byte compact IPv4+Port peers).
					if vals, ok := rDict["values"].([]any); ok {
						for _, rawVal := range vals {
							b, ok := rawVal.([]byte)
							if !ok || len(b) != 6 {
								continue
							}
							ip := netip.AddrFrom4([4]byte{b[0], b[1], b[2], b[3]})
							port := binary.BigEndian.Uint16(b[4:6])
							if port == 0 {
								continue
							}
							if !cfg.AllowPrivate && !trackerproto.IsPublicIPv4(ip) {
								continue
							}
							pa := PeerAddr{IP: ip, Port: port}
							if !seenPeers[pa.String()] && len(result.Peers) < cfg.MaxCandidates {
								seenPeers[pa.String()] = true
								result.Peers = append(result.Peers, pa)
							}
						}
					}
					// Parse "nodes" (concatenated 26-byte compact IPv4 node records).
					if nodesBytes, ok := rDict["nodes"].([]byte); ok {
						for off := 0; off+26 <= len(nodesBytes); off += 26 {
							var nid [20]byte
							copy(nid[:], nodesBytes[off:off+20])
							ip := netip.AddrFrom4([4]byte{
								nodesBytes[off+20], nodesBytes[off+21], nodesBytes[off+22], nodesBytes[off+23],
							})
							port := binary.BigEndian.Uint16(nodesBytes[off+24 : off+26])
							if port == 0 || (!cfg.AllowPrivate && !trackerproto.IsPublicIPv4(ip)) {
								continue
							}
							nextNodes = append(nextNodes, compactNode{
								ID:   nid,
								Addr: &net.UDPAddr{IP: ip.AsSlice(), Port: int(port)},
							})
						}
					}
					roundMu.Unlock()
				case <-time.After(cfg.QueryTimeout):
				case <-ctx.Done():
				}
			}(node, tx, ch)
		}
		wg.Wait()
		frontier = append(frontier, nextNodes...)
	}

	return result, nil
}

func xorLess(a, b, target [20]byte) bool {
	var da, db [20]byte
	for i := 0; i < 20; i++ {
		da[i] = a[i] ^ target[i]
		db[i] = b[i] ^ target[i]
	}
	return bytes.Compare(da[:], db[:]) < 0
}
