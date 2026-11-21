package main

import (
	"strconv"
	"strings"
)

// linuxCapNetAdmin is CAP_NET_ADMIN's bit: creating a TUN interface and
// changing routes need it.
const linuxCapNetAdmin = 12

const linuxTUNPrivilegeMessage = "Linux TUN needs root or CAP_NET_ADMIN: install the service with sudo ./install-service.sh, or run kiko-server as root"

// statusCapHas reports whether the capability set named field (CapAmb,
// CapEff…) of a /proc/<pid>/status holds bit.
func statusCapHas(status, field string, bit uint) bool {
	for line := range strings.SplitSeq(status, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != field {
			continue
		}
		set, err := strconv.ParseUint(strings.TrimSpace(value), 16, 64)
		return err == nil && set&(1<<bit) != 0
	}
	return false
}
