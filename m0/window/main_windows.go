package main

import (
	"context"
	"embed"
	"encoding/base64"
	"fmt"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	win "github.com/wailsapp/wails/v2/pkg/options/windows"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed index.html probe.js node_modules/@xterm/xterm/lib/xterm.js node_modules/@xterm/xterm/css/xterm.css
var ui embed.FS

const windowClass = "YamiVPSM0Probe"

type Probe struct {
	busy atomic.Bool
	step atomic.Uint32
}

func (p *Probe) Verify() string {
	if !p.busy.CompareAndSwap(false, true) {
		return "请等待当前验证结束"
	}
	defer p.busy.Store(false)
	n := p.step.Load()
	if n >= 2 {
		return "已完成"
	}
	h, e := mainWindow()
	if e != nil {
		fmt.Println(e)
		return "窗口不匹配，保持锁定"
	}
	v, e := hello(h)
	if e != nil {
		fmt.Println("hello error", e)
		return "未通过，保持锁定"
	}
	fmt.Printf("hello step=%d result=%d\n", n, v)
	if n == 0 && v == 6 {
		p.step.Store(1)
		return "取消后保持锁定。请再次点击并完成验证"
	}
	if n == 1 && v == 0 {
		p.step.Store(2)
		return "两项验证通过，测试结束。可关闭窗口"
	}
	if n == 0 {
		return "请再次点击，在系统窗口选择取消"
	}
	return "保持锁定。请点击重试并完成验证"
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--terminal-child" {
		emit()
		return
	}
	b, e := terminal()
	if e != nil {
		fmt.Println(e)
		os.Exit(1)
	}
	fmt.Println("ConPTY UTF8 and resize OK")
	if len(os.Args) == 2 && os.Args[1] == "--console-only" {
		return
	}
	profile, e := os.MkdirTemp("", "YamiVPS-M0-")
	if e != nil {
		panic(e)
	}
	defer func() {
		for i := 0; i < 20; i++ {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		fmt.Println("profile cleanup pending")
	}()
	smoke := len(os.Args) == 2 && os.Args[1] == "--smoke"
	navigation := len(os.Args) == 2 && os.Args[1] == "--check-navigation"
	smoke = smoke || navigation
	var loaded, rendered, navReached atomic.Bool
	var fixtureURL string
	if navigation {
		fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/fixture" {
				navReached.Store(true)
			}
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "Local navigation test")
		}))
		defer fixture.Close()
		fixtureURL = fixture.URL + "/fixture"
	}
	p := new(Probe)
	e = wails.Run(&options.App{Title: "YamiVPS · M0 本机验证", Width: 640, Height: 420, DisableResize: true,
		BackgroundColour: options.NewRGB(24, 27, 34), StartHidden: smoke,
		Windows:     &win.Options{WindowClassName: windowClass, WebviewUserDataPath: profile},
		AssetServer: &assetserver.Options{Assets: ui}, DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true},
		Bind: []interface{}{p},
		OnStartup: func(ctx context.Context) {
			go func() {
				wait := 4 * time.Minute
				if smoke {
					wait = 14 * time.Second
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
					rt.Quit(ctx)
				}
			}()
		},
		OnDomReady: func(ctx context.Context) {
			if !loaded.CompareAndSwap(false, true) {
				return
			}
			h, e := mainWindow()
			fmt.Println("window-owner", h != 0, e)
			rt.EventsOn(ctx, "probe", func(d ...interface{}) {
				if len(d) != 1 || d[0] != "rendered" {
					fmt.Println("render failed")
					go rt.Quit(ctx)
					return
				}
				if len(d) == 1 && d[0] == "rendered" {
					rendered.Store(h != 0 && e == nil)
					fmt.Println("xterm UTF8 OK")
				}
				if navigation {
					rt.WindowExecJS(ctx, fmt.Sprintf("location.assign(%q)", fixtureURL))
					go func() { time.Sleep(1500 * time.Millisecond); rt.Quit(ctx) }()
				} else if smoke {
					go rt.Quit(ctx)
				}
			})
			code := strings.ReplaceAll("setTimeout(()=>{try{window.testTerminal('DATA')}catch(e){window.runtime.EventsEmit('probe',String(e).slice(0,80))}},250)", "DATA", base64.StdEncoding.EncodeToString(b))
			rt.WindowExecJS(ctx, code)
		},
	})
	if e != nil {
		panic(e)
	}
	if smoke && !rendered.Load() {
		panic("M0 render failed")
	}
	if navigation {
		if navReached.Load() {
			fmt.Println("BLOCK M1: cross-origin loopback document requested")
		} else {
			fmt.Println("No loopback request observed; inspect navigation event")
		}
	}
}
