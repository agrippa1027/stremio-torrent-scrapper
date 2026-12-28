package filter

import (
	"encoding/base32"
	"encoding/hex"
	"net/url"
	"strings"
)

func infoHash(s string) string {
	s = strings.TrimSpace(s)
	switch len(s) {
	case 40:
		if _, err := hex.DecodeString(s); err == nil {
			return strings.ToLower(s)
		}
	case 32:
		if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(s)); err == nil {
			return hex.EncodeToString(raw)
		}
	}
	return ""
}

// Only pass magnets to TorBox. Jackett download links can include a local API key.
func normalizeMagnet(rawHash, magnet string) (string, string) {
	hash := infoHash(rawHash)
	if matched := magnetHash(magnet, hash); matched != "" {
		return matched, magnet
	}
	if hash == "" {
		return "", ""
	}
	return hash, "magnet:?xt=urn:btih:" + hash
}

func magnetHash(magnet, expected string) string {
	u, err := url.Parse(magnet)
	if err != nil || u.Scheme != "magnet" {
		return ""
	}
	for _, xt := range u.Query()["xt"] {
		value, ok := strings.CutPrefix(strings.ToLower(xt), "urn:btih:")
		if !ok {
			continue
		}
		hash := infoHash(value)
		if hash != "" && (expected == "" || hash == expected) {
			return hash
		}
	}
	return ""
}
