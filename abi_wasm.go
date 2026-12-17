//go:build wasm

package main

import (
	"sync"
	"unsafe"
)

//go:wasmimport deploystackr_v1 host_call
func hostCallRaw(reqPtr, reqLen uint32) uint32

//go:wasmimport deploystackr_v1 host_read_response
func hostReadResponseRaw(dstPtr, dstLen uint32) uint32

var (
	allocMu   sync.Mutex
	allocPins = make(map[uint32][]byte)
)

func init() {
	hostCallImpl = func(req []byte) []byte {
		var reqPtr uint32
		if len(req) > 0 {
			reqPtr = uint32(uintptr(unsafe.Pointer(&req[0])))
		}
		respLen := hostCallRaw(reqPtr, uint32(len(req)))
		if respLen == 0 {
			return nil
		}
		buf := make([]byte, respLen)
		dstPtr := uint32(uintptr(unsafe.Pointer(&buf[0])))
		written := hostReadResponseRaw(dstPtr, respLen)
		return buf[:written]
	}
}

//go:wasmexport ds_alloc
func ds_alloc(size uint32) uint32 {
	if size == 0 {
		size = 1
	}
	buf := make([]byte, size)
	ptr := uint32(uintptr(unsafe.Pointer(&buf[0])))
	allocMu.Lock()
	allocPins[ptr] = buf
	allocMu.Unlock()
	return ptr
}

//go:wasmexport ds_dealloc
func ds_dealloc(ptr, _ uint32) {
	allocMu.Lock()
	delete(allocPins, ptr)
	allocMu.Unlock()
}

//go:wasmexport ds_call
func ds_call(reqPtr, reqLen uint32) uint64 {
	var req []byte
	if reqLen > 0 && reqPtr != 0 {
		req = unsafe.Slice((*byte)(unsafe.Pointer(uintptr(reqPtr))), reqLen)
	}
	resp := handleGuestCall(req)
	outPtr := ds_alloc(uint32(len(resp)))
	if len(resp) > 0 {
		copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(outPtr))), len(resp)), resp)
	}
	return (uint64(outPtr) << 32) | uint64(len(resp))
}
