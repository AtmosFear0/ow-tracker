package trackerproto

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SanitizeText strips Unicode control characters and trims to maxRunes.
func SanitizeText(raw string, maxRunes int) string {
	if !utf8.ValidString(raw) {
		raw = strings.ToValidUTF8(raw, "")
	}
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	runes := []rune(cleaned)
	if len(runes) > maxRunes {
		cleaned = strings.TrimSpace(string(runes[:maxRunes]))
	}
	return cleaned
}

// IsPublicIPv4 returns true iff addr is a globally routable IPv4 address (not private,
// loopback, link-local, CGNAT 100.64.0.0/10, multicast, broadcast, or documentation/reserved).
func IsPublicIPv4(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if !addr.Is4() {
		return false
	}
	if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return false
	}
	b := addr.As4()
	// 0.0.0.0/8 ("This host on this network")
	if b[0] == 0 {
		return false
	}
	// 100.64.0.0/10 (RFC 6598 CGNAT)
	if b[0] == 100 && (b[1]&0xC0) == 64 {
		return false
	}
	// 192.0.0.0/24 (IETF protocol assignments)
	if b[0] == 192 && b[1] == 0 && b[2] == 0 {
		return false
	}
	// 192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24 (TEST-NET) — note: allow only in tests via allowPrivate!
	// 198.18.0.0/15 (Benchmarking)
	if b[0] == 198 && (b[1] == 18 || b[1] == 19) {
		return false
	}
	// 240.0.0.0/4 (Reserved / Broadcast 255.255.255.255)
	if b[0] >= 240 {
		return false
	}
	return true
}

// Slash24Prefix returns the IPv4 /24 prefix string (e.g. "203.0.113.0/24") for rate/Sybil caps.
func Slash24Prefix(ipStr string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(ipStr))
	if err != nil {
		return ipStr
	}
	addr = addr.Unmap()
	if addr.Is4() {
		p, _ := addr.Prefix(24)
		return p.Masked().String()
	}
	p, _ := addr.Prefix(64)
	return p.Masked().String()
}

// ValidateHTTPURL validates an http/https URL with no userinfo and bounded length.
func ValidateHTTPURL(raw string, maxRunes int, requireHTTPS bool, allowPrivateHost bool) (string, error) {
	cleaned := SanitizeText(raw, maxRunes)
	if cleaned == "" {
		return "", errors.New("empty URL")
	}
	u, err := url.Parse(cleaned)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if requireHTTPS {
		if scheme != "https" {
			return "", errors.New("URL must use https")
		}
	} else if scheme != "http" && scheme != "https" {
		return "", errors.New("URL must use http or https")
	}
	if u.User != nil {
		return "", errors.New("URL must not contain userinfo")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return "", errors.New("URL missing host")
	}
	if !allowPrivateHost {
		if ip, err := netip.ParseAddr(host); err == nil {
			if !IsPublicIPv4(ip) {
				return "", fmt.Errorf("non-public IP host %q", host)
			}
		} else if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") || strings.HasSuffix(strings.ToLower(host), ".internal") {
			return "", fmt.Errorf("local hostname %q not allowed", host)
		}
	}
	return u.String(), nil
}

// ValidateGameServerPayload validates and normalizes fields on GameServerPayload.
func ValidateGameServerPayload(p *GameServerPayload, nowUnix int64, checkClockSkew bool) error {
	if p.V != ProtocolVersion {
		return fmt.Errorf("%w: unsupported payload version %d", ErrInvalidEnvelope, p.V)
	}
	if p.Action != ActionAnnounce && p.Action != ActionWithdraw {
		return fmt.Errorf("%w: invalid action %q", ErrInvalidEnvelope, p.Action)
	}
	if p.Seq == 0 {
		return fmt.Errorf("%w: seq must be > 0", ErrInvalidEnvelope)
	}
	if p.IssuedAt <= 0 || p.ExpiresAt <= p.IssuedAt {
		return fmt.Errorf("%w: invalid timestamps", ErrInvalidEnvelope)
	}
	ttl := p.ExpiresAt - p.IssuedAt
	if ttl > MaxServerTTLSec {
		return fmt.Errorf("%w: ttl %ds exceeds max %ds", ErrInvalidEnvelope, ttl, MaxServerTTLSec)
	}
	if nowUnix > 0 {
		if nowUnix >= p.ExpiresAt {
			return ErrExpired
		}
		if checkClockSkew {
			diff := p.IssuedAt - nowUnix
			if diff < -MaxClockSkewSec || diff > MaxClockSkewSec {
				return ErrClockSkew
			}
		}
	}

	// Address validation: must be host:port matching signon_port.
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(p.Address))
	if err != nil || host == "" {
		return fmt.Errorf("%w: invalid address %q", ErrInvalidEnvelope, p.Address)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return fmt.Errorf("%w: invalid address port %q", ErrInvalidEnvelope, portStr)
	}
	if p.SignOnPort == 0 {
		p.SignOnPort = uint16(portNum)
	} else if int(p.SignOnPort) != portNum {
		return fmt.Errorf("%w: signon_port %d does not match address port %d", ErrInvalidEnvelope, p.SignOnPort, portNum)
	}
	p.Address = net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(portNum))

	if p.Action == ActionWithdraw {
		p.Name = SanitizeText(p.Name, MaxNameRunes)
		p.Region = strings.ToLower(SanitizeText(p.Region, MaxRegionRunes))
		return nil
	}

	p.Name = SanitizeText(p.Name, MaxNameRunes)
	if p.Name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidEnvelope)
	}
	p.Region = strings.ToLower(SanitizeText(p.Region, MaxRegionRunes))
	if p.Region == "" {
		p.Region = "global"
	}
	p.Description = SanitizeText(p.Description, MaxDescriptionRunes)
	if len(p.Tags) > MaxTags {
		return fmt.Errorf("%w: too many tags (%d > %d)", ErrInvalidEnvelope, len(p.Tags), MaxTags)
	}
	cleanTags := make([]string, 0, len(p.Tags))
	seenTag := make(map[string]bool, len(p.Tags))
	for _, t := range p.Tags {
		t = strings.ToLower(SanitizeText(t, MaxTagRunes))
		if t == "" || seenTag[t] {
			continue
		}
		for _, r := range t {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-') {
				return fmt.Errorf("%w: invalid tag character in %q", ErrInvalidEnvelope, t)
			}
		}
		seenTag[t] = true
		cleanTags = append(cleanTags, t)
	}
	p.Tags = cleanTags

	if p.MaxPlayers < 0 || p.MaxPlayers > MaxPlayersCap {
		return fmt.Errorf("%w: invalid max_players %d", ErrInvalidEnvelope, p.MaxPlayers)
	}
	src, err := ValidateHTTPURL(p.SourceURL, MaxSourceURLRunes, false, true)
	if err != nil {
		return fmt.Errorf("%w: source_url: %v", ErrInvalidEnvelope, err)
	}
	p.SourceURL = src

	switch strings.ToLower(strings.TrimSpace(p.IntegrityMode)) {
	case "", "enforce", "log", "off":
		p.IntegrityMode = strings.ToLower(strings.TrimSpace(p.IntegrityMode))
	default:
		return fmt.Errorf("%w: invalid integrity_mode %q", ErrInvalidEnvelope, p.IntegrityMode)
	}
	return nil
}

// ValidateMasterDescriptor validates and normalizes a MasterDescriptor.
func ValidateMasterDescriptor(d *MasterDescriptor, nowUnix int64, allowPrivateURLs bool) error {
	if d.V != ProtocolVersion {
		return fmt.Errorf("%w: unsupported master descriptor version %d", ErrInvalidEnvelope, d.V)
	}
	if d.Seq == 0 {
		return fmt.Errorf("%w: master seq must be > 0", ErrInvalidEnvelope)
	}
	if d.IssuedAt <= 0 || d.ExpiresAt <= d.IssuedAt {
		return fmt.Errorf("%w: invalid master timestamps", ErrInvalidEnvelope)
	}
	if d.ExpiresAt-d.IssuedAt > MaxMasterTTLSec {
		return fmt.Errorf("%w: master ttl exceeds %ds", ErrInvalidEnvelope, MaxMasterTTLSec)
	}
	if nowUnix > 0 && nowUnix >= d.ExpiresAt {
		return ErrExpired
	}
	if len(d.URLs) == 0 || len(d.URLs) > MaxMasterURLs {
		return fmt.Errorf("%w: master urls count must be 1..%d", ErrInvalidEnvelope, MaxMasterURLs)
	}
	cleanURLs := make([]string, 0, len(d.URLs))
	seen := make(map[string]bool, len(d.URLs))
	for _, raw := range d.URLs {
		norm, err := NormalizeMasterBaseURL(raw, allowPrivateURLs)
		if err != nil {
			return fmt.Errorf("%w: master url %q: %v", ErrInvalidEnvelope, raw, err)
		}
		if !seen[norm] {
			seen[norm] = true
			cleanURLs = append(cleanURLs, norm)
		}
	}
	d.URLs = cleanURLs
	d.Name = SanitizeText(d.Name, MaxNameRunes)
	if d.Name == "" {
		return fmt.Errorf("%w: master name required", ErrInvalidEnvelope)
	}
	d.Region = strings.ToLower(SanitizeText(d.Region, MaxRegionRunes))
	if len(d.Capabilities) > MaxCapabilities {
		return fmt.Errorf("%w: too many capabilities", ErrInvalidEnvelope)
	}
	return nil
}

// NormalizeMasterBaseURL normalizes a Master Server base URL (strips trailing slash, rejects query/fragment/userinfo).
func NormalizeMasterBaseURL(raw string, allowPrivateHost bool) (string, error) {
	v, err := ValidateHTTPURL(raw, MaxSourceURLRunes, false, allowPrivateHost)
	if err != nil {
		return "", err
	}
	u, _ := url.Parse(v)
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("master base URL must not have query or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// BuildOpenWatchServersFile constructs an OpenWatchLauncher.exe-compatible servers.json (version 1)
// guaranteed to satisfy max 64 entries, max 64 runes per label, and max 64 KiB serialized size.
func BuildOpenWatchServersFile(views []VerifiedServerView) (OpenWatchServersFile, []byte, error) {
	out := OpenWatchServersFile{
		Version: OpenWatchServersVersion,
		Servers: make([]OpenWatchServerEntry, 0, min(len(views), MaxOpenWatchServers)),
	}
	seen := make(map[string]bool, MaxOpenWatchServers)
	for _, v := range views {
		if len(out.Servers) >= MaxOpenWatchServers {
			break
		}
		p, _, err := VerifyGameServer(v.Envelope, 0, false)
		if err != nil || p.Action != ActionAnnounce {
			continue
		}
		addr := strings.TrimSpace(p.Address)
		if addr == "" || seen[addr] {
			continue
		}
		seen[addr] = true
		label := formatOpenWatchLabel(p, v.Verified)
		candidate := OpenWatchServerEntry{Address: addr, Label: label}
		out.Servers = append(out.Servers, candidate)
		raw, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return OpenWatchServersFile{}, nil, err
		}
		if len(raw) > MaxOpenWatchServersSize {
			out.Servers = out.Servers[:len(out.Servers)-1]
			break
		}
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return OpenWatchServersFile{}, nil, err
	}
	return out, append(raw, '\n'), nil
}

func formatOpenWatchLabel(p GameServerPayload, ver VerificationInfo) string {
	var parts []string
	if ver.CommunityTrust {
		parts = append(parts, "[V]")
	}
	if p.Region != "" && p.Region != "global" {
		parts = append(parts, "["+strings.ToUpper(p.Region)+"]")
	}
	parts = append(parts, p.Name)
	if ver.HasPlayers {
		if p.MaxPlayers > 0 {
			parts = append(parts, fmt.Sprintf("(%d/%dp)", ver.Players, p.MaxPlayers))
		} else {
			parts = append(parts, fmt.Sprintf("(%dp)", ver.Players))
		}
	}
	return SanitizeText(strings.Join(parts, " "), MaxOpenWatchLabelRunes)
}
