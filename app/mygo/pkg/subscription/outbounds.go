package subscription

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrNotLink is LinkOutbound's error for text that is no share link (no
// scheme://).
var ErrNotLink = errors.New("not a share link")

// LinkOutbound reads one share link, of any scheme Convert reads, as a
// sing-box outbound.
func LinkOutbound(line string) (map[string]any, error) {
	line = strings.TrimSpace(line)
	p, recognized := explodeLink(line)
	if !recognized {
		return nil, ErrNotLink
	}
	if p == nil {
		scheme, _, _ := strings.Cut(line, "://")
		return nil, fmt.Errorf("the %s link cannot be read", strings.ToLower(scheme))
	}
	o, ok := p.toSingBox()
	if !ok {
		if p.singBoxType() == "" {
			return nil, fmt.Errorf("sing-box has no %s outbound", p.Type)
		}
		return nil, errors.New("the link has no server address and port")
	}
	return o, nil
}

// Outbounds reads a subscription body (Convert's formats) as sing-box
// outbounds, the endpoints of a sing-box configuration included; skipped
// is how many entries were recognized as nodes but could not be
// converted. Its errors are Convert's.
func Outbounds(content string) (outbounds []map[string]any, skipped int, err error) {
	conv, err := Convert(content)
	if err != nil {
		return nil, 0, err
	}
	var cfg struct {
		Outbounds []json.RawMessage `json:"outbounds"`
		Endpoints []json.RawMessage `json:"endpoints"`
	}
	if err := json.Unmarshal([]byte(conv.Config), &cfg); err != nil {
		return nil, 0, err
	}
	for _, raw := range append(cfg.Outbounds, cfg.Endpoints...) {
		var o map[string]any
		if json.Unmarshal(raw, &o) == nil && o != nil {
			outbounds = append(outbounds, o)
		}
	}
	return outbounds, conv.Skipped, nil
}
