package store

import (
	"testing"
	"time"

	"ow-tracker/pkg/trackerproto"
)

func makeServerAnnounce(t *testing.T, id trackerproto.Identity, action string, seq uint64, addr string, now int64) (trackerproto.SignedEnvelope, trackerproto.GameServerPayload) {
	t.Helper()
	p := trackerproto.GameServerPayload{
		V:          1,
		Action:     action,
		Seq:        seq,
		IssuedAt:   now,
		ExpiresAt:  now + 300,
		Address:    addr,
		SignOnPort: 13726,
		Name:       "Server " + id.ShortID(),
		Region:     "ap-east",
		SourceURL:  "https://example.org/openwatch",
	}
	env, err := trackerproto.SignGameServer(id, p)
	if err != nil {
		t.Fatal(err)
	}
	return env, p
}

func TestStoreTOFULockWithdrawAndCryptoOverride(t *testing.T) {
	st := New(DefaultConfig(), "self-master-pub")
	now := time.Now().Unix()

	id1, _ := trackerproto.GenerateIdentity()
	id2, _ := trackerproto.GenerateIdentity()

	env1, p1 := makeServerAnnounce(t, id1, trackerproto.ActionAnnounce, 1, "203.0.113.10:13726", now)
	ver1 := trackerproto.VerificationInfo{
		VerifiedAt:     now,
		ProbeOK:        true,
		OwnershipBound: trackerproto.OwnershipTOFU,
		ResolvedIP:     "203.0.113.10",
		Players:        5,
		HasPlayers:     true,
	}
	if err := st.UpsertServer(env1, p1, id1.ShortID(), ver1, true, now); err != nil {
		t.Fatalf("first upsert failed: %v", err)
	}

	// Hijack attempt on same ip:port by id2 with TOFU must be rejected.
	env2, p2 := makeServerAnnounce(t, id2, trackerproto.ActionAnnounce, 1, "203.0.113.10:13726", now)
	if err := st.UpsertServer(env2, p2, id2.ShortID(), ver1, true, now); err != ErrEndpointLocked {
		t.Fatalf("expected ErrEndpointLocked, got %v", err)
	}

	// Stale seq for id1 must be rejected.
	env1Old, p1Old := makeServerAnnounce(t, id1, trackerproto.ActionAnnounce, 1, "203.0.113.10:13726", now+1)
	if err := st.UpsertServer(env1Old, p1Old, id1.ShortID(), ver1, true, now+1); err != ErrSeqStale {
		t.Fatalf("expected ErrSeqStale on equivocation, got %v", err)
	}

	// Withdraw by id1 releases endpoint lock and hides server from listing.
	env1W, p1W := makeServerAnnounce(t, id1, trackerproto.ActionWithdraw, 2, "203.0.113.10:13726", now+2)
	if err := st.UpsertServer(env1W, p1W, id1.ShortID(), trackerproto.VerificationInfo{}, true, now+2); err != nil {
		t.Fatalf("withdraw failed: %v", err)
	}
	if got := st.ListVerifiedServers(ServerFilter{}, now+3); len(got) != 0 {
		t.Fatalf("withdrawn server still visible: %d", len(got))
	}

	// Now id2 can claim the freed endpoint.
	if err := st.UpsertServer(env2, p2, id2.ShortID(), ver1, true, now+3); err != nil {
		t.Fatalf("upsert after withdraw failed: %v", err)
	}

	// Trusted badge elevates server.
	st.SetTrustedKey(id2.PubKeyString(), "Official-Community")
	list := st.ListVerifiedServers(ServerFilter{VerifiedOnly: true}, now+4)
	if len(list) != 1 || !list[0].Verified.CommunityTrust || list[0].Verified.CommunityLabel != "Official-Community" {
		t.Fatalf("trusted badge missing: %+v", list)
	}
}

func TestStorePerIPQuota(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxServersPerIP = 2
	cfg.MaxServersPer24 = 5
	st := New(cfg, "self")
	now := time.Now().Unix()

	for i := 0; i < 3; i++ {
		id, _ := trackerproto.GenerateIdentity()
		port := uint16(13726 + i)
		p := trackerproto.GameServerPayload{
			V:          1,
			Action:     trackerproto.ActionAnnounce,
			Seq:        1,
			IssuedAt:   now,
			ExpiresAt:  now + 300,
			Address:    "203.0.113.20:13726",
			SignOnPort: 13726,
			Name:       "QuotaTest",
			Region:     "global",
			SourceURL:  "https://example.org",
		}
		p.SignOnPort = port
		env, _ := trackerproto.SignGameServer(id, p)
		ver := trackerproto.VerificationInfo{VerifiedAt: now, ProbeOK: true, ResolvedIP: "203.0.113.20", OwnershipBound: trackerproto.OwnershipTOFU}
		err := st.UpsertServer(env, p, id.ShortID(), ver, true, now)
		if i < 2 && err != nil {
			t.Fatalf("server %d unexpected err: %v", i, err)
		}
		if i == 2 && err != ErrQuotaExceeded {
			t.Fatalf("server 2 expected ErrQuotaExceeded, got %v", err)
		}
	}
}
