package schema

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
)

// Localizer says the package's texts in the language an app shows. The
// tables keep their texts (labels, placeholders, hints, presets, group
// names) in Simplified Chinese; the package's own messages (validation
// errors, list item formats, generator buttons) default to English.
type Localizer interface {
	// Locale names the language shown now. ItemSpecs and FieldActions
	// are built again when it changes.
	Locale() string
	// Text says a text of the tables, given in Simplified Chinese; it
	// returns text itself when it has no translation.
	Text(text string) string
	// Message says one of the package's messages: key names it (as
	// "schemaErrMin"), args are its named arguments ({formatNumber} of
	// "Minimum is {formatNumber}"). "" says it in English.
	Message(key string, args map[string]any) string
}

var localizer atomic.Pointer[Localizer]

// SetLocalizer has the package say its texts with l; nil restores the
// default: the tables' texts as they are and the messages in English.
// An app sets it once, before it shows a form.
func SetLocalizer(l Localizer) {
	if l == nil {
		localizer.Store(nil)
		return
	}
	localizer.Store(&l)
}

func current() Localizer {
	if l := localizer.Load(); l != nil {
		return *l
	}
	return nil
}

// text says a text of the tables.
func text(s string) string {
	if l := current(); l != nil && s != "" {
		return l.Text(s)
	}
	return s
}

// say says one of the package's messages.
func say(key string, args map[string]any) string {
	if l := current(); l != nil {
		if s := l.Message(key, args); s != "" {
			return s
		}
	}
	s := english[key]
	for name, value := range args {
		s = strings.ReplaceAll(s, "{"+name+"}", fmt.Sprint(value))
	}
	return s
}

// lazy returns a function that builds a value made of messages once, and
// again after the localizer's language changes.
func lazy[T any](build func() T) func() T {
	var (
		mu     sync.Mutex
		locale string
		built  bool
		value  T
	)
	return func() T {
		tag := ""
		if l := current(); l != nil {
			tag = l.Locale()
		}
		mu.Lock()
		defer mu.Unlock()
		if !built || tag != locale {
			value, locale, built = build(), tag, true
		}
		return value
	}
}

// english are the package's messages in English. Those with %d and %s
// verbs are formats for fmt.Sprintf.
var english = map[string]string{
	"commonAppPackageName":        "App package name",
	"commonRequired":              "Required",
	"commonRuleSet":               "Rule set",
	"schemaActionGenerate":        "Generate",
	"schemaAndroidUser":           "Android user",
	"schemaAndroidUserHint":       "User ID; the main user is 0, a work profile is usually 10",
	"schemaErrBase64Length":       "Must decode to %d bytes from Base64, currently %d bytes",
	"schemaErrBase64Password":     "Enter a valid Base64 password",
	"schemaErrDigitsOnly":         "Must be digits only",
	"schemaErrDuration":           "Enter a valid duration, e.g. 30s, 5m",
	"schemaErrEnterIpAddress":     "Enter a valid IPv4 or IPv6 address",
	"schemaErrInteger":            "Enter a whole number",
	"schemaErrInterfaceChars":     "Interface name contains invalid characters",
	"schemaErrInvalidCidr":        "Not a valid CIDR, e.g. 192.168.0.0/16",
	"schemaErrInvalidIp":          "Not a valid IP address",
	"schemaErrInvalidNumber":      "Enter a valid number",
	"schemaErrIpv4Invalid":        "Invalid IPv4 address",
	"schemaErrIpv6Bracket":        "IPv6 format should be [address]:port",
	"schemaErrIpv6Invalid":        "Invalid IPv6 address",
	"schemaErrIpv6NeedsBrackets":  "IPv6 addresses need brackets, e.g. [2001:db8::1]:9960/path",
	"schemaErrMax":                "Maximum is {formatNumber}",
	"schemaErrMin":                "Minimum is {formatNumber}",
	"schemaErrPackageFormat":      "Package names look like com.example.app",
	"schemaErrQuicNeedsTls":       "The QUIC transport needs TLS",
	"schemaErrQuicStandardTls":    "The QUIC transport takes standard TLS: turn off uTLS and REALITY",
	"schemaErrRangeFormat":        "Format should be start:end, e.g. 1000:2000",
	"schemaErrRangeOrder":         "Start cannot be greater than end",
	"schemaErrRealityNeedsUtls":   "REALITY clients must enable uTLS",
	"schemaErrSignalAddrFormat":   "Signaling address should be server:port/path",
	"schemaErrSignalDomain":       "Invalid signaling server domain",
	"schemaErrSignalPortRange":    "Signaling port must be 1-65535",
	"schemaErrSignalQuery":        "Signaling address cannot contain a query or fragment",
	"schemaErrSignalRequired":     "Enter a signaling address",
	"schemaErrSignalScheme":       "Only ws:// or wss:// is supported",
	"schemaErrSignalServerFormat": "Invalid signaling server format",
	"schemaErrSignalSpaces":       "Signaling address cannot contain spaces",
	"schemaErrTagChars":           "Only letters, digits, _ . - allowed",
	"schemaErrUsbIdRange":         "%[2]s of item %[1]d must be a decimal integer from 0 to 65535",
	"schemaErrUsbNoCondition":     "Item %d needs at least one match condition",
	"schemaErrUsbNoDevice":        "default mode needs at least one device to export",
	"schemaInterface":             "Network interface",
	"schemaInterfaceHint":         "Network interface name",
	"schemaIpAddress":             "IP address",
	"schemaIpAddressHint":         "IPv4 or IPv6 address",
	"schemaItem":                  "Item",
	"schemaPackageHint":           "Android package name",
	"schemaRandomPort":            "Random port",
	"schemaRangeHint":             "Format start:end, inclusive",
	"schemaRuleSetTagHint":        "Rule set tag, must be defined under “Route”",
	"schemaSubnet":                "Subnet",
	"schemaSubnetHint":            "CIDR format, IPv4 or IPv6",
	"schemaUidHint":               "User ID, digits only",
	"schemaUidRange":              "UID range",
	"schemaUsbipUnsupported":      "{platformLabel} does not support USB/IP {role}",
}
