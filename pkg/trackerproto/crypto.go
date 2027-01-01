package trackerproto

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidEnvelope  = errors.New("trackerproto: invalid envelope")
	ErrInvalidSignature = errors.New("trackerproto: invalid signature")
	ErrPayloadTooLarge  = errors.New("trackerproto: payload too large")
	ErrExpired          = errors.New("trackerproto: record expired")
	ErrClockSkew        = errors.New("trackerproto: issued_at outside clock skew window")
)

// Identity holds an Ed25519 keypair for a Game Server or Master Server.
type Identity struct {
	Public  ed25519.PublicKey
	Private ed25519.PrivateKey
}

type storedKeyFile struct {
	Version    int    `json:"version"`
	Algorithm  string `json:"algorithm"`
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
}

// GenerateIdentity creates a fresh Ed25519 identity.
func GenerateIdentity() (Identity, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Identity{}, err
	}
	return Identity{Public: pub, Private: priv}, nil
}

// LoadOrCreateIdentity reads an identity JSON file or generates and saves one (mode 0600).
func LoadOrCreateIdentity(path string) (Identity, bool, error) {
	if raw, err := os.ReadFile(path); err == nil {
		var doc storedKeyFile
		if err := json.Unmarshal(raw, &doc); err != nil {
			return Identity{}, false, fmt.Errorf("parse identity %s: %w", path, err)
		}
		privBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(doc.PrivateKey))
		if err != nil || len(privBytes) != ed25519.PrivateKeySize {
			return Identity{}, false, fmt.Errorf("invalid private key in %s", path)
		}
		priv := ed25519.PrivateKey(privBytes)
		pub := priv.Public().(ed25519.PublicKey)
		return Identity{Public: pub, Private: priv}, false, nil
	} else if !os.IsNotExist(err) {
		return Identity{}, false, err
	}

	id, err := GenerateIdentity()
	if err != nil {
		return Identity{}, false, err
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Identity{}, false, err
		}
	}
	doc := storedKeyFile{
		Version:    1,
		Algorithm:  "ed25519",
		PublicKey:  id.PubKeyString(),
		PrivateKey: base64.RawURLEncoding.EncodeToString(id.Private),
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Identity{}, false, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0600); err != nil {
		return Identity{}, false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return Identity{}, false, err
	}
	return id, true, nil
}

// PubKeyString returns the unpadded Base64URL encoding of the 32-byte Ed25519 public key.
func (id Identity) PubKeyString() string {
	return base64.RawURLEncoding.EncodeToString(id.Public)
}

// ShortID returns the 16-hex-char SHA-256 prefix of the public key.
func (id Identity) ShortID() string {
	return ShortIDFromPubKeyBytes(id.Public)
}

// ShortIDFromPubKey decodes a base64url public key string and returns its 16-hex-char short ID.
func ShortIDFromPubKey(pubKeyB64 string) (string, error) {
	pub, err := DecodePubKey(pubKeyB64)
	if err != nil {
		return "", err
	}
	return ShortIDFromPubKeyBytes(pub), nil
}

// ShortIDFromPubKeyBytes returns the first 8 bytes of SHA-256(pub) as lowercase hex.
func ShortIDFromPubKeyBytes(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// DecodePubKey decodes an unpadded Base64URL 32-byte Ed25519 public key.
func DecodePubKey(pubKeyB64 string) (ed25519.PublicKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(pubKeyB64))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid pub_key", ErrInvalidEnvelope)
	}
	return ed25519.PublicKey(raw), nil
}

func signEnvelope(id Identity, domain string, payload any, maxBytes int) (SignedEnvelope, error) {
	if len(id.Private) != ed25519.PrivateKeySize || len(id.Public) != ed25519.PublicKeySize {
		return SignedEnvelope{}, errors.New("trackerproto: invalid signing identity")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return SignedEnvelope{}, err
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return SignedEnvelope{}, ErrPayloadTooLarge
	}
	msg := make([]byte, len(domain)+len(raw))
	copy(msg, domain)
	copy(msg[len(domain):], raw)
	sig := ed25519.Sign(id.Private, msg)
	return SignedEnvelope{
		V:          ProtocolVersion,
		PubKey:     base64.RawURLEncoding.EncodeToString(id.Public),
		PayloadB64: base64.RawURLEncoding.EncodeToString(raw),
		Sig:        base64.RawURLEncoding.EncodeToString(sig),
	}, nil
}

func verifyEnvelopeRaw(env SignedEnvelope, domain string, maxBytes int) (ed25519.PublicKey, []byte, error) {
	if env.V != ProtocolVersion {
		return nil, nil, fmt.Errorf("%w: unsupported envelope version %d", ErrInvalidEnvelope, env.V)
	}
	pub, err := DecodePubKey(env.PubKey)
	if err != nil {
		return nil, nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(env.Sig)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, nil, fmt.Errorf("%w: bad signature encoding", ErrInvalidSignature)
	}
	// Quick upper-bound check before allocating decoded buffer.
	if len(env.PayloadB64) == 0 || base64.RawURLEncoding.DecodedLen(len(env.PayloadB64)) > maxBytes+4 {
		return nil, nil, ErrPayloadTooLarge
	}
	raw, err := base64.RawURLEncoding.DecodeString(env.PayloadB64)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: bad payload_b64", ErrInvalidEnvelope)
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return nil, nil, ErrPayloadTooLarge
	}
	msg := make([]byte, len(domain)+len(raw))
	copy(msg, domain)
	copy(msg[len(domain):], raw)
	if !ed25519.Verify(pub, msg, sig) {
		return nil, nil, ErrInvalidSignature
	}
	return pub, raw, nil
}

// SignGameServer creates a SignedEnvelope for a GameServerPayload.
func SignGameServer(id Identity, payload GameServerPayload) (SignedEnvelope, error) {
	if payload.V == 0 {
		payload.V = ProtocolVersion
	}
	return signEnvelope(id, DomainServer, payload, MaxServerPayloadBytes)
}

// VerifyGameServer verifies the Ed25519 signature and validates GameServerPayload fields.
// If checkClockSkew is true, issued_at must be within ±MaxClockSkewSec of nowUnix.
func VerifyGameServer(env SignedEnvelope, nowUnix int64, checkClockSkew bool) (GameServerPayload, string, error) {
	pub, raw, err := verifyEnvelopeRaw(env, DomainServer, MaxServerPayloadBytes)
	if err != nil {
		return GameServerPayload{}, "", err
	}
	var p GameServerPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return GameServerPayload{}, "", fmt.Errorf("%w: bad server payload json: %v", ErrInvalidEnvelope, err)
	}
	if err := ValidateGameServerPayload(&p, nowUnix, checkClockSkew); err != nil {
		return GameServerPayload{}, "", err
	}
	return p, ShortIDFromPubKeyBytes(pub), nil
}

// SignMasterDescriptor creates a SignedEnvelope for a MasterDescriptor.
func SignMasterDescriptor(id Identity, desc MasterDescriptor) (SignedEnvelope, error) {
	if desc.V == 0 {
		desc.V = ProtocolVersion
	}
	return signEnvelope(id, DomainMaster, desc, MaxMasterPayloadBytes)
}

// VerifyMasterDescriptor verifies the Ed25519 signature and validates MasterDescriptor fields.
func VerifyMasterDescriptor(env SignedEnvelope, nowUnix int64, allowPrivateURLs bool) (MasterDescriptor, string, error) {
	pub, raw, err := verifyEnvelopeRaw(env, DomainMaster, MaxMasterPayloadBytes)
	if err != nil {
		return MasterDescriptor{}, "", err
	}
	var d MasterDescriptor
	if err := json.Unmarshal(raw, &d); err != nil {
		return MasterDescriptor{}, "", fmt.Errorf("%w: bad master payload json: %v", ErrInvalidEnvelope, err)
	}
	if err := ValidateMasterDescriptor(&d, nowUnix, allowPrivateURLs); err != nil {
		return MasterDescriptor{}, "", err
	}
	return d, ShortIDFromPubKeyBytes(pub), nil
}
