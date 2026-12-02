package routes

import "github.com/getkiko/kiko/app/mygo/internal/deviceimg"

// The tests show the devices' pictures, as Kiko's main installs them.
func init() {
	SetDeviceImages(DeviceImages{Builtin: deviceimg.Builtin, BuiltinDark: deviceimg.BuiltinDark, Decode: deviceimg.Decode, Compress: deviceimg.Compress})
}
