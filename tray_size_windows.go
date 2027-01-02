//go:build windows

package main

import "unsafe"

func notifyIconDataSize() uintptr {
	var nid notifyIconData
	return unsafe.Sizeof(nid)
}
