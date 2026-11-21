package profiles

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/getkiko/kiko/app/mygo/locales"
)

// MaxConfigImportBytes bounds a configuration downloaded for import.
const MaxConfigImportBytes = 5 * 1024 * 1024

var headerName = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")

// blockedHeaders are managed by the network layer and cannot be set.
var blockedHeaders = map[string]bool{
	"connection": true, "content-length": true, "expect": true, "host": true, "keep-alive": true,
	"proxy-authorization": true, "proxy-connection": true, "te": true, "trailer": true,
	"transfer-encoding": true, "upgrade": true,
}

// NormalizeConfigURL checks an import URL: HTTP or HTTPS, without
// credentials, which belong in the custom headers.
func NormalizeConfigURL(value string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Scheme == "" || (u.Host == "" && u.Opaque == "") {
		return "", errors.New(locales.ProfilesErrEnterFullUrl())
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New(locales.ProfilesErrUrlHttpOnly())
	}
	// An opaque URL ("https:example.com") has no host to request.
	if u.Host == "" {
		return "", errors.New(locales.ProfilesErrEnterFullUrl())
	}
	if u.User != nil {
		return "", errors.New(locales.ProfilesErrAuthInHeader())
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// ParseCustomHeaders reads "Name: value" lines, skipping blank ones.
func ParseCustomHeaders(value string) (map[string]string, error) {
	headers := map[string]string{}
	total := 0
	lines := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	for index, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		separator := strings.Index(line, ":")
		if separator < 1 {
			return nil, fmt.Errorf(locales.ProfilesErrHeaderFormat(), index+1)
		}
		name := strings.TrimSpace(line[:separator])
		headerValue := strings.TrimSpace(line[separator+1:])
		lower := strings.ToLower(name)
		if !headerName.MatchString(name) {
			return nil, fmt.Errorf(locales.ProfilesErrHeaderName(), index+1)
		}
		if blockedHeaders[lower] {
			return nil, fmt.Errorf(locales.ProfilesErrHeaderManaged(), index+1)
		}
		if strings.ContainsAny(headerValue, "\r\n\x00") {
			return nil, fmt.Errorf(locales.ProfilesErrHeaderValue(), index+1)
		}
		for existing := range headers {
			if strings.ToLower(existing) == lower {
				return nil, fmt.Errorf(locales.ProfilesErrHeaderDuplicate(), name)
			}
		}
		total += len(name) + len(headerValue)
		if len(headers) >= 50 || total > 32*1024 {
			return nil, errors.New(locales.ProfilesErrHeadersTooLarge())
		}
		headers[name] = headerValue
	}
	return headers, nil
}

// URLResponse is a downloaded configuration's status and body.
type URLResponse struct {
	Status int
	Body   string
}

// URLRequester downloads a URL with headers; the console asks
// kiko-server (POST /fetch).
type URLRequester func(ctx context.Context, url string, headers map[string]string) (URLResponse, error)

// FetchConfigText downloads a configuration for import: a successful,
// non-empty response within MaxConfigImportBytes.
func FetchConfigText(ctx context.Context, rawURL string, headers map[string]string, requester URLRequester) (string, error) {
	normalized, err := NormalizeConfigURL(rawURL)
	if err != nil {
		return "", err
	}
	result, err := requester(ctx, normalized, headers)
	if err != nil {
		return "", err
	}
	if result.Status < 200 || result.Status >= 300 {
		detail := strings.TrimSpace(result.Body)
		if r := []rune(detail); len(r) > 300 {
			detail = string(r[:300])
		}
		if detail == "" {
			detail = fmt.Sprintf(locales.ProfilesErrDownloadHttp(), result.Status)
		}
		return "", errors.New(detail)
	}
	if len(result.Body) == 0 {
		return "", errors.New(locales.ProfilesErrDownloadEmpty())
	}
	if len(result.Body) > MaxConfigImportBytes {
		return "", errors.New(locales.ProfilesErrConfigTooLarge())
	}
	return result.Body, nil
}
