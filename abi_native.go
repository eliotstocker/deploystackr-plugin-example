//go:build !wasm && !tinygo

package main

func init() {
	hostCallImpl = func(_ []byte) []byte {
		return []byte(`{"ok":false,"error":{"code":"ERR_NO_HOST","message":"native build has no wasm host"}}`)
	}
}
