package trackerproto

import (
	"encoding/hex"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

func TestDHTRendezvousInfoHash(t *testing.T) {
	ih := DHTRendezvousInfoHash()
	got := hex.EncodeToString(ih[:])
	want := "c668eafba6898d105a29557385554548a24532e9"
	if got != want {
		t.Fatalf("info_hash mismatch: got %s want %s", got, want)
	}
}

func TestSignVerifyGameServerAndTamperDetection(t *testing.T) {
	id, err := GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	payload := GameServerPayload{
		V:          1,
		Action:     ActionAnnounce,
		Seq:        7,
		IssuedAt:   now,
		ExpiresAt:  now + 300,
		Address:    "203.0.113.10:13726",
		SignOnPort: 13726,
		LobbyPort:  13724,
		GamePort:   13730,
		Name:       "Test\x00 Community Server",
		Region:     "AP-East",
		Tags:       []string{"6v6", "casual"},
		SourceURL:  "https://example.org/openwatch",
	}
	env, err := SignGameServer(id, payload)
	if err != nil {
		t.Fatalf("SignGameServer failed: %v", err)
	}
	got, serverID, err := VerifyGameServer(env, now+10, true)
	if err != nil {
		t.Fatalf("VerifyGameServer failed: %v", err)
	}
	if serverID != id.ShortID() {
		t.Fatalf("short ID mismatch: got %s want %s", serverID, id.ShortID())
	}
	if got.Name != "Test Community Server" {
		t.Fatalf("name not sanitized: %q", got.Name)
	}
	if got.Region != "ap-east" {
		t.Fatalf("region not lowercased: %q", got.Region)
	}

	// Tamper signature -> must fail (guarantee first char actually changes).
	tampered := env
	if env.Sig[0] == 'A' {
		tampered.Sig = "B" + env.Sig[1:]
	} else {
		tampered.Sig = "A" + env.Sig[1:]
	}
	if _, _, err := VerifyGameServer(tampered, now+10, true); err == nil {
		t.Fatal("tampered signature was accepted")
	}

	// Cross-domain replay (server envelope passed as master descriptor) -> must fail.
	if _, _, err := VerifyMasterDescriptor(env, now+10, true); err == nil {
		t.Fatal("cross-domain server envelope accepted as master descriptor")
	}

	// Expired record -> must fail.
	if _, _, err := VerifyGameServer(env, now+301, false); err == nil {
		t.Fatal("expired record was accepted")
	}
}

func TestIdentityPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "id.key")
	id1, created, err := LoadOrCreateIdentity(path)
	if err != nil || !created {
		t.Fatalf("first LoadOrCreateIdentity: created=%v err=%v", created, err)
	}
	id2, created, err := LoadOrCreateIdentity(path)
	if err != nil || created {
		t.Fatalf("second LoadOrCreateIdentity: created=%v err=%v", created, err)
	}
	if id1.PubKeyString() != id2.PubKeyString() {
		t.Fatalf("reloaded identity mismatch: %s vs %s", id1.PubKeyString(), id2.PubKeyString())
	}
}

func TestIsPublicIPv4(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", false},
		{"10.0.0.1", false},
		{"172.16.5.1", false},
		{"192.168.1.1", false},
		{"100.64.0.1", false},
		{"169.254.1.1", false},
		{"224.0.0.1", false},
		{"255.255.255.255", false},
		{"0.0.0.0", false},
		{"1.1.1.1", true},
		{"8.8.8.8", true},
		{"203.0.113.10", true},
		{"::1", false},
	}
	for _, tc := range cases {
		addr := netip.MustParseAddr(tc.ip)
		if got := IsPublicIPv4(addr); got != tc.want {
			t.Errorf("IsPublicIPv4(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestBuildOpenWatchServersFile(t *testing.T) {
	id, _ := GenerateIdentity()
	now := time.Now().Unix()
	env, err := SignGameServer(id, GameServerPayload{
		V:          1,
		Action:     ActionAnnounce,
		Seq:        1,
		IssuedAt:   now,
		ExpiresAt:  now + 300,
		Address:    "203.0.113.5:13726",
		SignOnPort: 13726,
		Name:       "Alpha Server",
		Region:     "ap-east",
		MaxPlayers: 24,
		SourceURL:  "https://example.org/src",
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, raw, err := BuildOpenWatchServersFile([]VerifiedServerView{{
		ServerID: id.ShortID(),
		Envelope: env,
		Verified: VerificationInfo{
			ProbeOK:        true,
			Players:        6,
			HasPlayers:     true,
			CommunityTrust: true,
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Version != 1 || len(doc.Servers) != 1 {
		t.Fatalf("unexpected doc: %+v", doc)
	}
	if doc.Servers[0].Label != "[V] [AP-EAST] Alpha Server (6/24p)" {
		t.Fatalf("unexpected label: %q", doc.Servers[0].Label)
	}
	if len(raw) > MaxOpenWatchServersSize {
		t.Fatalf("raw size %d exceeds 64KiB", len(raw))
	}
}
