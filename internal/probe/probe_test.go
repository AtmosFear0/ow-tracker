package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// startMockOpenWatch starts wire-compatible mock sign-on and lobby TCP servers.
func startMockOpenWatch(t *testing.T, info ServerInfo, players uint32) (signOnAddr string, cleanup func()) {
	t.Helper()
	lobbyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lobbyPort := uint16(lobbyLn.Addr().(*net.TCPAddr).Port)
	info.LobbyPort = lobbyPort

	signOnLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		lobbyLn.Close()
		t.Fatal(err)
	}

	go func() {
		for {
			conn, err := lobbyLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var req [len(lobbyStatusHello) + lobbyStatusNonceSize]byte
				if _, err := io.ReadFull(c, req[:]); err != nil {
					return
				}
				if string(req[:len(lobbyStatusHello)]) != lobbyStatusHello {
					return
				}
				var rep [len(lobbyStatusReply) + lobbyStatusNonceSize + 4]byte
				copy(rep[:], lobbyStatusReply)
				copy(rep[len(lobbyStatusReply):], req[len(lobbyStatusHello):])
				binary.BigEndian.PutUint32(rep[len(rep)-4:], players)
				_, _ = c.Write(rep[:])
			}(conn)
		}
	}()

	go func() {
		raw, _ := json.Marshal(info)
		for {
			conn, err := signOnLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var req [len(signOnMagic) + 1]byte
				if _, err := io.ReadFull(c, req[:]); err != nil {
					return
				}
				if string(req[:len(signOnMagic)]) != signOnMagic {
					return
				}
				if req[len(signOnMagic)] == kindServerInfo {
					rep := make([]byte, 0, len(signOnMagic)+1+2+len(raw))
					rep = append(rep, signOnMagic...)
					rep = append(rep, kindServerInfo)
					var sz [2]byte
					binary.BigEndian.PutUint16(sz[:], uint16(len(raw)))
					rep = append(rep, sz[:]...)
					rep = append(rep, raw...)
					_, _ = c.Write(rep)
				}
			}(conn)
		}
	}()

	return signOnLn.Addr().String(), func() {
		_ = signOnLn.Close()
		_ = lobbyLn.Close()
	}
}

func TestProbeGameServerSuccessAndSourceCheck(t *testing.T) {
	signOnAddr, cleanup := startMockOpenWatch(t, ServerInfo{
		Version:  "v1.0.8",
		Commit:   "abc123def",
		Protocol: 1,
	}, 9)
	defer cleanup()

	srcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srcSrv.Close()

	p := New(Options{
		AllowPrivate:   true,
		Timeout:        time.Second,
		CheckSourceURL: true,
	}, 8)

	res, err := p.ProbeGameServer(context.Background(), signOnAddr, 0, srcSrv.URL)
	if err != nil {
		t.Fatalf("ProbeGameServer failed: %v", err)
	}
	if !res.HasServerInfo || res.ServerInfo.Version != "v1.0.8" || res.ServerInfo.Protocol != 1 {
		t.Fatalf("unexpected ServerInfo: %+v", res.ServerInfo)
	}
	if !res.LobbyStatus.HasPlayers || res.LobbyStatus.Players != 9 {
		t.Fatalf("unexpected LobbyStatus: %+v", res.LobbyStatus)
	}
	if !res.SourceURLOK {
		t.Fatal("expected SourceURLOK=true")
	}
}

func TestProbeRejectsPrivateIPByDefault(t *testing.T) {
	p := New(Options{AllowPrivate: false, Timeout: time.Second}, 4)
	if _, err := p.ProbeGameServer(context.Background(), "127.0.0.1:13726", 0, ""); err == nil {
		t.Fatal("expected private IP to be rejected when AllowPrivate=false")
	}
}

func TestProbeLegacyFallback(t *testing.T) {
	lobbyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lobbyLn.Close()
	lobbyPort := uint16(lobbyLn.Addr().(*net.TCPAddr).Port)

	go func() {
		for {
			c, err := lobbyLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, len(legacyHelloClient))
				if _, err := io.ReadFull(conn, buf); err != nil {
					return
				}
				if bytes.Equal(buf, legacyHelloClient) {
					_, _ = conn.Write(legacyHelloServer)
				}
			}(c)
		}
	}()

	signOnLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer signOnLn.Close()
	go func() {
		for {
			c, err := signOnLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var req [len(signOnMagic) + 1]byte
				if _, err := io.ReadFull(conn, req[:]); err != nil {
					return
				}
				if req[len(signOnMagic)] == kindLobbyPort {
					var rep [len(signOnMagic) + 1 + 2]byte
					copy(rep[:], signOnMagic)
					rep[len(signOnMagic)] = kindLobbyPort
					binary.BigEndian.PutUint16(rep[len(signOnMagic)+1:], lobbyPort)
					_, _ = conn.Write(rep[:])
				}
			}(c)
		}
	}()

	p := New(Options{AllowPrivate: true, Timeout: time.Second}, 4)
	res, err := p.ProbeGameServer(context.Background(), signOnLn.Addr().String(), 0, "")
	if err != nil {
		t.Fatalf("legacy fallback probe failed: %v", err)
	}
	if res.HasServerInfo || res.LobbyPort != lobbyPort || !res.LobbyStatus.Connected || res.LobbyStatus.HasPlayers {
		t.Fatalf("unexpected legacy probe result: %+v", res)
	}
}
