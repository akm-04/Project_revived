// Package clientengine stages the Lua sources the OTA client battle engine
// runs in the phone sandbox. The server embeds the same module, so its tests
// prove the client engine and the server generator against one vector set.
package clientengine

import _ "embed"

// StreamLua is the MRG32K3A_CLIENT_V1 generator and math.random adapter.
//
//go:embed stream_mrg32k3a.lua
var StreamLua string
