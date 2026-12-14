// Package host is an M0-only, single-window Windows amd64 WebView2 probe.
package host

import (
	"fmt"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// COM slots checked against Microsoft.Web.WebView2 1.0.2903.40 WebView2.h.
// The ICoreWebView2_18 interface inherits _17 and all earlier versions.
// Keep these registrations and callbacks alive for this probe's entire lifetime.
const (
	navigation = 7
	frame      = 17
	popup      = 44
	download   = 75
	external   = 117
)

type comObject struct{ vt *[119]uintptr }
type handler struct {
	vt   *[4]uintptr
	iid  windows.GUID
	slot int
	refs atomic.Uint32
}

var handlers []*handler
var loaded bool
var iunk = guid("{00000000-0000-0000-C000-000000000046}")
var callbacks = [4]uintptr{
	windows.NewCallback(query),
	windows.NewCallback(addRef),
	windows.NewCallback(release),
	windows.NewCallback(invoke),
}

func guid(s string) windows.GUID {
	v, e := windows.GUIDFromString(s)
	if e != nil {
		panic(e)
	}
	return v
}
func query(h *handler, id *windows.GUID, out **handler) uintptr {
	if out == nil || id == nil {
		return 0x80004003
	}
	*out = nil
	if *id != iunk && *id != h.iid {
		return 0x80004002
	}
	*out = h
	addRef(h)
	return 0
}
func addRef(h *handler) uintptr  { return uintptr(h.refs.Add(1)) }
func release(h *handler) uintptr { return uintptr(h.refs.Add(^uint32(0))) }
func check(hr uintptr) {
	if int32(hr) < 0 {
		panic(fmt.Sprintf("M0 WebView2 policy failed: %08x", uint32(hr)))
	}
}
func deny(o *comObject, slot int) {
	hr, _, _ := syscall.SyscallN(o.vt[slot], uintptr(unsafe.Pointer(o)), 1)
	check(hr)
}
func invoke(h *handler, _ *comObject, a *comObject) uintptr {
	switch h.slot {
	case navigation, frame:
		if h.slot == navigation && !loaded {
			var raw *uint16
			hr, _, _ := syscall.SyscallN(a.vt[3], uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(&raw)))
			if raw != nil {
				defer windows.CoTaskMemFree(unsafe.Pointer(raw))
				if hr == 0 && windows.UTF16PtrToString(raw) == "http://wails.localhost/" {
					loaded = true
					return 0
				}
			}
		}
		deny(a, 8)
		fmt.Println("M0 host: navigation cancelled")
	case popup:
		deny(a, 6)
		fmt.Println("M0 host: popup blocked")
	case download:
		deny(a, 5)
		deny(a, 9)
		fmt.Println("M0 host: download cancelled")
	case external:
		deny(a, 7)
		fmt.Println("M0 host: protocol cancelled")
	default:
		panic("unknown event")
	}
	return 0
}
func register(obj *comObject, slot int, id string) {
	h := &handler{vt: &callbacks, iid: guid(id), slot: slot}
	h.refs.Store(1)
	handlers = append(handlers, h)
	var token int64
	hr, _, _ := syscall.SyscallN(obj.vt[slot], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&token)))
	check(hr)
}
func Install(c *edge.Chromium, entry string) {
	if len(handlers) != 0 || entry != "http://wails.localhost/" {
		panic("invalid origin or repeated installation")
	}
	native, e := c.GetController().GetCoreWebView2()
	if e != nil {
		panic(e)
	}
	defer native.Release()
	obj := (*comObject)(unsafe.Pointer(native))
	var v18 *comObject
	id := guid("{7a626017-28be-49b2-b865-3ba2b3522d90}")
	hr, _, _ := syscall.SyscallN(obj.vt[0], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&v18)))
	check(hr)
	if v18 == nil {
		panic("missing WebView2 interfaces")
	}
	defer syscall.SyscallN(v18.vt[2], uintptr(unsafe.Pointer(v18)))
	const navID = "{9adbe429-f36d-432b-9ddc-f8881fbd76e3}"
	register(v18, navigation, navID)
	register(v18, frame, navID)
	register(v18, popup, "{d4c185fe-c81c-4989-97af-2d3fa7ab5651}")
	register(v18, download, "{efedc989-c396-41ca-83f7-07f845a55724}")
	register(v18, external, "{74f712e0-8165-43a9-a13f-0cce597e75df}")
	fmt.Println("M0 host: guards ready")
}
