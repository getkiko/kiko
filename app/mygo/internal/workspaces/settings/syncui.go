package settings

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/getkiko/kiko/app/mygo/locales"

	"github.com/getkiko/kiko/app/mygo/internal/api"
)

// This file holds the backup sheet's validation and wording.

// secretMask is the server's placeholder for a saved secret; sending it
// back keeps the saved value.
const secretMask = "********"

// backendTypes are the backup locations in the picker's order.
var backendTypes = []string{api.SyncWebDAV, api.SyncS3, api.SyncKV}

// backendLabel names a backup location.
var backendLabel = locales.Lazy(func() map[string]string {
	return map[string]string{
		api.SyncWebDAV: "WebDAV", api.SyncS3: locales.SettingsS3Compatible(), api.SyncKV: "Cloudflare KV",
	}
})

// emptyBackend is a new location of a type, with its defaults.
func emptyBackend(typ string) api.SyncBackendConfig {
	switch typ {
	case api.SyncS3:
		return api.SyncBackendConfig{Type: typ, S3: &api.SyncS3Config{Region: "auto", Prefix: "kiko", PathStyle: true}}
	case api.SyncKV:
		return api.SyncBackendConfig{Type: typ, KV: &api.SyncKVConfig{}}
	}
	return api.SyncBackendConfig{Type: api.SyncWebDAV, WebDAV: &api.SyncWebDAVConfig{Path: "kiko"}}
}

const webdavVaultFile = "kiko-vault.json"

// legacyWebDAVVaultFile is the vault file's name before the rename to
// Kiko; the server moves it to webdavVaultFile in the same directory.
const legacyWebDAVVaultFile = "sbcfg-vault.json"

// webdavDirToPath turns the form's directory into the vault file path.
func webdavDirToPath(dir string) string {
	cleaned := strings.Trim(strings.TrimSpace(dir), "/")
	if cleaned == "" {
		return webdavVaultFile
	}
	return cleaned + "/" + webdavVaultFile
}

// webdavPathToDir turns the vault file path into the form's directory.
func webdavPathToDir(path string) string {
	for _, file := range []string{webdavVaultFile, legacyWebDAVVaultFile} {
		if path == file {
			return ""
		}
		if strings.HasSuffix(path, "/"+file) {
			return strings.TrimSuffix(path, "/"+file)
		}
	}
	return path
}

// withDefaults completes a saved location for the form of typ; another
// type starts empty. The WebDAV file path shows as its directory.
func withDefaults(config *api.SyncBackendConfig, typ string) api.SyncBackendConfig {
	base := emptyBackend(typ)
	if config == nil || config.Type != typ {
		return base
	}
	switch typ {
	case api.SyncWebDAV:
		if config.WebDAV != nil {
			c := *config.WebDAV
			c.Path = webdavPathToDir(c.Path)
			base.WebDAV = &c
		}
	case api.SyncS3:
		if config.S3 != nil {
			c := *config.S3
			if c.Region == "" {
				c.Region = base.S3.Region
			}
			base.S3 = &c
		}
	case api.SyncKV:
		if config.KV != nil {
			c := *config.KV
			base.KV = &c
		}
	}
	return base
}

// toWireBackend is the location as the server takes it: the WebDAV
// directory becomes the vault file path.
func toWireBackend(config api.SyncBackendConfig) api.SyncBackendConfig {
	if config.Type != api.SyncWebDAV || config.WebDAV == nil {
		return config
	}
	c := *config.WebDAV
	c.Path = webdavDirToPath(c.Path)
	config.WebDAV = &c
	return config
}

// parseHTTPURL parses an http or https URL, nil otherwise.
func parseHTTPURL(text string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(text))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil
	}
	return u
}

// backendValidation is a location's problems: errors by field ("webdav.url")
// block saving, warnings only show.
type backendValidation struct {
	Errors   map[string]string
	Warnings []string
}

var (
	dotDotRE  = regexp.MustCompile(`(^|/)\.\.(/|$)`)
	bucketRE  = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	weakStart = regexp.MustCompile(`(?i)^(password|12345678|qwertyui|11111111|abcdefgh)`)
)

func checkURL(v *backendValidation, key, value string, allowInsecure bool, label string) {
	if strings.TrimSpace(value) == "" {
		v.Errors[key] = locales.SettingsFillIn(label)
		return
	}
	u := parseHTTPURL(value)
	if u == nil {
		v.Errors[key] = locales.SettingsNeedsHTTPSURL(label)
		return
	}
	if u.Scheme == "http" {
		if !allowInsecure {
			v.Errors[key] = locales.SettingsHTTPSOnlyHint()
		} else {
			v.Warnings = append(v.Warnings, locales.SettingsHTTPWarning(label))
		}
	}
}

// validateBackend checks a location before testing or saving it.
func validateBackend(config api.SyncBackendConfig) backendValidation {
	v := backendValidation{Errors: map[string]string{}}
	filled := func(s string) bool { return strings.TrimSpace(s) != "" }
	switch config.Type {
	case api.SyncWebDAV:
		c := config.WebDAV
		if c == nil {
			c = emptyBackend(api.SyncWebDAV).WebDAV
		}
		checkURL(&v, "webdav.url", c.URL, c.AllowInsecure, locales.SettingsBackupWebdavUrl())
		if filled(c.Username) && !filled(c.Password) {
			v.Errors["webdav.password"] = locales.SettingsPasswordRequired()
		}
		if dotDotRE.MatchString(c.Path) {
			v.Errors["webdav.path"] = locales.SettingsErrPathDotDot()
		}
	case api.SyncS3:
		c := config.S3
		if c == nil {
			c = emptyBackend(api.SyncS3).S3
		}
		checkURL(&v, "s3.endpoint", c.Endpoint, c.AllowInsecure, locales.SettingsBackupEndpoint())
		if !filled(c.Region) {
			v.Errors["s3.region"] = locales.SettingsErrRegion()
		}
		if !filled(c.Bucket) {
			v.Errors["s3.bucket"] = locales.SettingsErrBucketName()
		} else if !bucketRE.MatchString(strings.TrimSpace(c.Bucket)) {
			v.Errors["s3.bucket"] = locales.SettingsErrBucketChars()
		}
		if !filled(c.AccessKey) {
			v.Errors["s3.accessKey"] = locales.SettingsErrAccessKey()
		}
		if !filled(c.SecretKey) {
			v.Errors["s3.secretKey"] = locales.SettingsErrSecretKey()
		}
		if dotDotRE.MatchString(c.Prefix) {
			v.Errors["s3.prefix"] = locales.SettingsErrPrefixDotDot()
		}
	default:
		c := config.KV
		if c == nil {
			c = emptyBackend(api.SyncKV).KV
		}
		checkURL(&v, "kv.url", c.URL, c.AllowInsecure, locales.SettingsWorkerURL())
		if !filled(c.Token) {
			v.Errors["kv.token"] = locales.SettingsErrWorkerToken()
		}
	}
	return v
}

// passwordTone colors the strength bar.
type passwordTone int

const (
	toneWeak passwordTone = iota
	toneFair
	toneGood
	toneStrong
)

// minPasswordLength is the shortest backup password.
const minPasswordLength = 8

// passwordStrength rates a password from 0 to 4 for the strength bar: by
// length and character classes, less for weak patterns. A hint only.
func passwordStrength(password string) (score int, label string, tone passwordTone) {
	if password == "" {
		return 0, "", toneWeak
	}
	runes := []rune(password)
	classes := 0
	for _, re := range []string{`[a-z]`, `[A-Z]`, `\d`, `[^a-zA-Z0-9]`} {
		if regexp.MustCompile(re).MatchString(password) {
			classes++
		}
	}
	points := 0
	if len(runes) >= minPasswordLength {
		points++
	}
	if len(runes) >= 12 {
		points++
	}
	if len(runes) >= 16 {
		points++
	}
	if classes >= 3 {
		points++
	}
	distinct := map[rune]bool{}
	for _, r := range runes {
		distinct[r] = true
	}
	if float64(len(distinct)) <= max(3, float64(len(runes))/4) {
		points -= 2
	}
	if weakStart.MatchString(password) {
		points = 0
	}
	if len(runes) < minPasswordLength {
		points = min(points, 0)
	}
	score = max(0, min(4, points))
	labels := []string{locales.SettingsPwTooWeak(), locales.SettingsPwWeak(), locales.SettingsPwFair(), locales.SettingsPwStrong(), locales.SettingsPwVeryStrong()}
	tones := []passwordTone{toneWeak, toneWeak, toneFair, toneGood, toneStrong}
	return score, labels[score], tones[score]
}

// validateNewPassword checks a new password and its confirmation; "" when
// they pass.
func validateNewPassword(password, confirm string) string {
	if utf8.RuneCountInString(password) < minPasswordLength {
		return fmt.Sprintf(locales.SettingsPwMinLength(), minPasswordLength)
	}
	if password != confirm {
		return locales.SettingsPwMismatch()
	}
	return ""
}

// formatAgo is a past time in milliseconds relative to now, as "5 minutes
// ago".
func formatAgo(timestamp int64, now time.Time) string {
	if timestamp == 0 {
		return ""
	}
	seconds := max(0, roundDiv(now.UnixMilli()-timestamp, 1000))
	if seconds < 45 {
		return locales.CommonJustNow()
	}
	minutes := roundDiv(seconds, 60)
	if minutes < 60 {
		return fmt.Sprintf(locales.CommonMinutesAgo(), minutes)
	}
	hours := roundDiv(minutes, 60)
	if hours < 24 {
		return fmt.Sprintf(locales.SettingsHoursAgoFmt(), hours)
	}
	return fmt.Sprintf(locales.SettingsDaysAgo(), roundDiv(hours, 24))
}

// roundDiv divides rounding half up, as Math.round.
func roundDiv(a, b int64) int64 {
	q := a / b
	if r := a % b; r*2 >= b {
		q++
	}
	return q
}

// formatSyncResult summarizes what a sync moved.
func formatSyncResult(result *api.SyncResult) string {
	if result == nil {
		return locales.ModulesUpToDate()
	}
	var parts []string
	if result.Pulled > 0 {
		parts = append(parts, fmt.Sprintf(locales.SettingsSyncPulled(), result.Pulled))
	}
	if result.Pushed > 0 {
		parts = append(parts, fmt.Sprintf(locales.SettingsSyncPushed(), result.Pushed))
	}
	if result.Deleted > 0 {
		parts = append(parts, fmt.Sprintf(locales.SettingsSyncDeleted(), result.Deleted))
	}
	if result.Conflicts > 0 {
		parts = append(parts, fmt.Sprintf(locales.SettingsSyncConflicts(), result.Conflicts))
	}
	if len(parts) == 0 {
		return locales.ModulesUpToDate()
	}
	return strings.Join(parts, locales.CommonListSep())
}

// syncTone colors the summary.
type syncTone int

const (
	syncIdle syncTone = iota
	syncOK
	syncWarn
	syncError
)

// syncSummary is the subtitle of the settings row of backups.
func syncSummary(status *api.SyncStatus, now time.Time) (string, syncTone) {
	if status == nil {
		return locales.SettingsSyncIdle(), syncIdle
	}
	switch status.State {
	case api.SyncLocked:
		return locales.SettingsSyncLocked(), syncWarn
	case api.SyncNeedsSetup:
		return locales.SettingsSyncNoBackup(), syncWarn
	case api.SyncUnlocked:
		switch {
		case status.Syncing:
			return locales.CommonSyncing(), syncIdle
		case status.LastError != "":
			return locales.SettingsSyncError(status.LastError), syncError
		case status.LastSyncedAt != 0:
			text := locales.SettingsLastSynced(formatAgo(status.LastSyncedAt, now))
			if status.AutoSync {
				text += locales.SettingsAutoSyncOn()
			}
			return text, syncOK
		}
		return locales.SettingsSyncUnlocked(), syncIdle
	}
	return locales.SettingsSyncNotConfigured(), syncIdle
}

var syncErrorCodes = locales.Lazy(func() map[string]string {
	return map[string]string{
		"wrong-password": locales.SettingsWrongPassword(),
		"vault-missing":  locales.SettingsVaultMissing(),
	}
})

// syncErrorMessage is the message to show for a sync request's failure:
// a known code's wording, else the server's text.
func syncErrorMessage(err error) string {
	fallback := locales.SettingsTryLater()
	if err == nil {
		return fallback
	}
	if message, ok := syncErrorCodes()[api.SyncErrorCode(err)]; ok {
		return message
	}
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Message != "" {
		return apiErr.Message
	}
	if message := strings.TrimSpace(err.Error()); message != "" {
		return message
	}
	return fallback
}

// backendHost is the host of a location's address, "" when unknown.
func backendHost(backend *api.SyncBackendConfig) string {
	if backend == nil {
		return ""
	}
	var address string
	switch backend.Type {
	case api.SyncWebDAV:
		if backend.WebDAV != nil {
			address = backend.WebDAV.URL
		}
	case api.SyncS3:
		if backend.S3 != nil {
			address = backend.S3.Endpoint
		}
	default:
		if backend.KV != nil {
			address = backend.KV.URL
		}
	}
	if u := parseHTTPURL(address); u != nil {
		return u.Host
	}
	return ""
}

// backendName names a location, "Cloud" when there is none.
func backendName(backend *api.SyncBackendConfig) string {
	if backend == nil {
		return locales.SettingsCloud()
	}
	return backendLabel()[backend.Type]
}
