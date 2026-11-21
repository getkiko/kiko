package timefmt

import (
	_ "embed"
	"fmt"
	"github.com/getkiko/kiko/app/mygo/locales"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	// The zones load everywhere, Windows included, from the embedded
	// database.
	_ "time/tzdata"
)

// zone is the display time zone, nil for the system's (time.Local).
var zone atomic.Pointer[time.Location]

// zoneName is the name SetZone last took.
var zoneName atomic.Value

// PrefZone is the app preference (Env.AppPrefs) holding the display time
// zone's IANA name, empty for the system's.
const PrefZone = "displayTimeZone"

// ZoneName is the display time zone's IANA name as set, "" while it
// follows the system.
func ZoneName() string {
	name, _ := zoneName.Load().(string)
	return name
}

// SetZone sets the display time zone by its IANA name; "" or a name the
// database lacks follows the system.
func SetZone(name string) {
	if old, _ := zoneName.Load().(string); old == name {
		return
	}
	zoneName.Store(name)
	if name == "" {
		zone.Store(nil)
		return
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		zone.Store(nil)
		return
	}
	zone.Store(loc)
}

// Location is the display time zone: the setting's, or time.Local while
// it follows the system.
func Location() *time.Location {
	if loc := zone.Load(); loc != nil {
		return loc
	}
	return time.Local
}

// In is t in the display time zone.
func In(t time.Time) time.Time { return t.In(Location()) }

// Now is the current time in the display time zone.
func Now() time.Time { return In(time.Now()) }

// Milli is a Unix time in milliseconds in the display time zone.
func Milli(ms int64) time.Time { return In(time.UnixMilli(ms)) }

// Format formats t in the display time zone.
func Format(t time.Time, layout string) string { return In(t).Format(layout) }

// FormatMilli formats a Unix time in milliseconds in the display time
// zone.
func FormatMilli(ms int64, layout string) string { return Milli(ms).Format(layout) }

// Zone is a choice of the display time zone.
type Zone struct {
	// Name is the IANA name, as "Asia/Shanghai".
	Name string
	// City is the readable name, as "Shanghai" in Chinese or "New York".
	City string
	// Offset is the current offset from UTC, as "UTC+08:00".
	Offset  string
	seconds int
}

//go:embed zones.txt
var zoneList string

var (
	zonesMu       sync.Mutex
	zonesHour     int64
	zonesList     []Zone
	zonesBuilding bool
	zoneLocations []*time.Location
)

// Zones are the IANA time zones by their current UTC offset; within an
// offset the cities with Chinese names first, then by IANA name. It never
// blocks: the list is built, and rebuilt each hour for the offsets, on a
// goroutine, and nil until first built.
func Zones() []Zone {
	zonesMu.Lock()
	defer zonesMu.Unlock()
	if hour := time.Now().Unix() / 3600; (zonesList == nil || hour != zonesHour) && !zonesBuilding {
		zonesBuilding = true
		go buildZones()
	}
	return zonesList
}

func buildZones() {
	zonesMu.Lock()
	locations := zoneLocations
	zonesMu.Unlock()
	if locations == nil {
		for name := range strings.Lines(zoneList) {
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			if loc, err := time.LoadLocation(name); err == nil {
				locations = append(locations, loc)
			}
		}
		locations = append(locations, time.UTC)
	}
	now := time.Now()
	zones := make([]Zone, 0, len(locations))
	for _, loc := range locations {
		_, seconds := now.In(loc).Zone()
		name := loc.String()
		zones = append(zones, Zone{Name: name, City: City(name), Offset: Offset(seconds), seconds: seconds})
	}
	slices.SortStableFunc(zones, func(a, b Zone) int {
		if a.seconds != b.seconds {
			return a.seconds - b.seconds
		}
		_, ca := cityNames()[a.Name]
		_, cb := cityNames()[b.Name]
		if ca != cb {
			if ca {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	zonesMu.Lock()
	zoneLocations, zonesList, zonesHour, zonesBuilding = locations, zones, now.Unix()/3600, false
	zonesMu.Unlock()
}

// SystemOffset is the system time zone's current offset, as Offset.
func SystemOffset() string {
	_, seconds := time.Now().Zone()
	return Offset(seconds)
}

// Offset formats an offset from UTC in seconds: "UTC+08:00", "UTC−05:00".
func Offset(seconds int) string {
	sign := "+"
	if seconds < 0 {
		sign, seconds = "−", -seconds
	}
	return fmt.Sprintf("UTC%s%02d:%02d", sign, seconds/3600, seconds%3600/60)
}

// City is a zone's readable name: the Chinese name of a common city, or
// the IANA name's city, as "New York" or "Center (North Dakota)".
func City(name string) string {
	if city, ok := cityNames()[name]; ok {
		return city
	}
	parts := strings.Split(strings.ReplaceAll(name, "_", " "), "/")
	city := parts[len(parts)-1]
	if len(parts) > 2 {
		city += " (" + parts[len(parts)-2] + ")"
	}
	return city
}

// cityNames are the Chinese names of common cities.
var cityNames = locales.Lazy(func() map[string]string {
	return map[string]string{
		"Asia/Shanghai":                  locales.ZoneShanghai(),
		"Asia/Hong_Kong":                 locales.CountryHongKong(),
		"Asia/Macau":                     locales.CountryMacao(),
		"Asia/Taipei":                    locales.ZoneTaipei(),
		"Asia/Urumqi":                    locales.ZoneUrumqi(),
		"Asia/Tokyo":                     locales.ZoneTokyo(),
		"Asia/Seoul":                     locales.ZoneSeoul(),
		"Asia/Pyongyang":                 locales.ZonePyongyang(),
		"Asia/Singapore":                 locales.CountrySingapore(),
		"Asia/Kuala_Lumpur":              locales.ZoneKualaLumpur(),
		"Asia/Bangkok":                   locales.ZoneBangkok(),
		"Asia/Ho_Chi_Minh":               locales.ZoneHoChiMinh(),
		"Asia/Jakarta":                   locales.ZoneJakarta(),
		"Asia/Manila":                    locales.ZoneManila(),
		"Asia/Kolkata":                   locales.ZoneKolkata(),
		"Asia/Dubai":                     locales.ZoneDubai(),
		"Asia/Tehran":                    locales.ZoneTehran(),
		"Asia/Jerusalem":                 locales.ZoneJerusalem(),
		"Asia/Riyadh":                    locales.ZoneRiyadh(),
		"Asia/Karachi":                   locales.ZoneKarachi(),
		"Asia/Dhaka":                     locales.ZoneDhaka(),
		"Asia/Ulaanbaatar":               locales.ZoneUlaanbaatar(),
		"Asia/Vladivostok":               locales.ZoneVladivostok(),
		"Europe/London":                  locales.ZoneLondon(),
		"Europe/Paris":                   locales.ZoneParis(),
		"Europe/Berlin":                  locales.ZoneBerlin(),
		"Europe/Madrid":                  locales.ZoneMadrid(),
		"Europe/Rome":                    locales.ZoneRome(),
		"Europe/Amsterdam":               locales.ZoneAmsterdam(),
		"Europe/Zurich":                  locales.ZoneZurich(),
		"Europe/Stockholm":               locales.ZoneStockholm(),
		"Europe/Moscow":                  locales.ZoneMoscow(),
		"Europe/Istanbul":                locales.ZoneIstanbul(),
		"Europe/Kyiv":                    locales.ZoneKyiv(),
		"Africa/Cairo":                   locales.ZoneCairo(),
		"Africa/Johannesburg":            locales.ZoneJohannesburg(),
		"Africa/Lagos":                   locales.ZoneLagos(),
		"America/New_York":               locales.ZoneNewYork(),
		"America/Chicago":                locales.ZoneChicago(),
		"America/Denver":                 locales.ZoneDenver(),
		"America/Los_Angeles":            locales.ZoneLosAngeles(),
		"America/Phoenix":                locales.ZonePhoenix(),
		"America/Anchorage":              locales.ZoneAnchorage(),
		"America/Toronto":                locales.ZoneToronto(),
		"America/Vancouver":              locales.ZoneVancouver(),
		"America/Mexico_City":            locales.ZoneMexicoCity(),
		"America/Sao_Paulo":              locales.ZoneSaoPaulo(),
		"America/Argentina/Buenos_Aires": locales.ZoneBuenosAires(),
		"Pacific/Honolulu":               locales.ZoneHonolulu(),
		"Pacific/Auckland":               locales.ZoneAuckland(),
		"Australia/Sydney":               locales.ZoneSydney(),
		"Australia/Melbourne":            locales.ZoneMelbourne(),
		"Australia/Perth":                locales.ZonePerth(),
	}
})
