package subscription

import (
	"strings"

	"github.com/getkiko/kiko/app/mygo/pkg/jsv"
)

// Traffic is what a Subscription-Userinfo header tells: bytes uploaded,
// downloaded and allowed, and the expiry in Unix seconds; 0 when unknown.
type Traffic struct {
	Upload   float64 `json:"upload"`
	Download float64 `json:"download"`
	Total    float64 `json:"total"`
	Expire   float64 `json:"expire"`
}

// ParseInfo reads a Subscription-Userinfo header, as
// "upload=1; download=2; total=3; expire=4"; nil when it is empty.
// Missing or invalid numbers are 0.
func ParseInfo(value string) *Traffic {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	fields := map[string]string{}
	for _, part := range strings.Split(value, ";") {
		key, raw, _ := strings.Cut(strings.TrimSpace(part), "=")
		// split("=", 2) keeps only the text up to a second "=".
		raw, _, _ = strings.Cut(raw, "=")
		fields[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(raw)
	}
	number := func(key string) float64 {
		raw, ok := fields[key]
		if !ok {
			return 0
		}
		n := jsv.StringToNumber(raw)
		if !jsv.IsFinite(n) || n < 0 {
			return 0
		}
		return n
	}
	return &Traffic{Upload: number("upload"), Download: number("download"), Total: number("total"), Expire: number("expire")}
}
