package link

import (
	"net/netip"
	"net/url"
	"strings"
)

func ValidatePublicTarget(target string) error {
	u, err := url.Parse(target)
	if err != nil || u.User != nil {
		return ErrInvalidTarget
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrUnsupportedScheme
	}

	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))

	if host == "" || host == "localhost" {
		return ErrInvalidTarget
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()

		if !ip.IsGlobalUnicast() ||
			ip.IsPrivate() ||
			ip.IsLoopback() ||
			ip.IsLinkLocalUnicast() ||
			netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			return ErrInvalidTarget
		}

		return nil
	}

	if !strings.Contains(host, ".") ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") {
		return ErrInvalidTarget
	}

	return nil
}
