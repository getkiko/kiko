package main

import (
	"github.com/getkiko/kiko/app/mygo/internal/deviceimg"
	"github.com/getkiko/kiko/app/mygo/internal/workspaces/routes"
)

// The Routing workspace shows the devices' pictures of package deviceimg,
// which an app embedding the workspace (pkg/components) goes without.
func init() {
	routes.SetDeviceImages(routes.DeviceImages{Builtin: deviceimg.Builtin, BuiltinDark: deviceimg.BuiltinDark,
		Decode: deviceimg.Decode, Compress: deviceimg.Compress})
}
