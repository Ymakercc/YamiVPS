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

var hardened string

func main() {
	if len(os.Args) == 3 && (os.Args[1] == "--native-hello" || os.Args[1] == "--synthetic-cancel") {
		// Wails initializes its main thread as STA. Keep the WinRT worker on a separate MTA thread.
		finished := make(chan int, 1)
		go func() { finished <- runWorker(os.Args[2]) }()
		os.Exit(<-finished)
	}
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
	checkCancel := len(os.Args) == 2 && os.Args[1] == "--check-cancel"
	session := len(os.Args) == 2 && os.Args[1] == "--check-session"
	isolation := len(os.Args) == 2 && os.Args[1] == "--check-isolation" && hardened == "1"
	var isolationOK atomic.Bool
	smoke = smoke || navigation || checkCancel || session || isolation
	var watched atomic.Uintptr
	var sessionTested atomic.Bool
	var loaded, rendered, navReached, originalActive atomic.Bool
	var fixtureURL string
	if navigation {
		fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			navReached.Store(true)
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "Local navigation test")
		}))
		defer fixture.Close()
		fixtureURL = fixture.URL + "/fixture"
	}
	p := &Probe{ctx: context.Background(), record: func(string) {}}
	if !smoke {
		record, closeLog := statusRecorder()
		p.record = record
		defer closeLog()
		p.record("ready-locked")
	}
	ctx0, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	p.ctx = ctx0
	p.ask = p.native
	p.cancelOnly = checkCancel
	var cancelObserved atomic.Bool
	e = wails.Run(&options.App{Title: "YamiVPS · M0 本机验证", Width: 640, Height: 420, DisableResize: true,
		BackgroundColour: options.NewRGB(24, 27, 34), StartHidden: smoke,
		Windows:     &win.Options{WindowClassName: windowClass, OnSuspend: p.reset, OnResume: p.reset, WebviewUserDataPath: profile},
		AssetServer: &assetserver.Options{Assets: ui}, DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true},
		Bind: []interface{}{p},
		OnBeforeClose: func(ctx context.Context) bool {
			if !smoke && p.busy.Load() {
				p.record("close-while-verifying-ignored")
				return true
			}
			unwatchSession(watched.Swap(0))
			shutdown()
			p.record("window-close")
			return false
		},
		OnStartup: func(ctx context.Context) {
			if !smoke {
				return
			}
			go func() {
				wait := 14 * time.Second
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
			if err := watchSession(h); err != nil {
				panic(err)
			}
			watched.Store(h)
			if checkCancel {
				rt.EventsOn(ctx, "cancel-check", func(d ...interface{}) {
					p.mu.Lock()
					ok := p.step == 1 && len(d) == 1 && d[0] == true && !p.busy.Load()
					p.mu.Unlock()
					if ok {
						cancelObserved.Store(true)
						fmt.Println("M0: two simulated cancels; locked UI and retry button remain active")
					}
					go rt.Quit(ctx)
				})
			}
			rt.EventsOn(ctx, "probe", func(d ...interface{}) {
				if len(d) != 1 || d[0] != "rendered" {
					fmt.Println("render failed")
					if smoke {
						go rt.Quit(ctx)
					}
					return
				}
				if len(d) == 1 && d[0] == "rendered" {
					rendered.Store(h != 0 && e == nil)
					fmt.Println("xterm UTF8 OK")
				}
				if isolation {
					rt.EventsOn(ctx, "isolation-result", func(values ...interface{}) {
						if len(values) == 1 && values[0] == true {
							isolationOK.Store(true)
							fmt.Println("M0: frame, script, connect blocked; original UI available")
						}
						go rt.Quit(ctx)
					})
					rt.WindowExecJS(ctx, isolationScript)
				} else if session {
					p.checkSession(h)
					sessionTested.Store(true)
					go rt.Quit(ctx)
				} else if checkCancel {
					rt.WindowExecJS(ctx, `(async()=>{const b=document.getElementById('verify'),s=document.getElementById('state');let ok=true;for(let n=0;n<2;n++){await b.onclick();ok=ok&&s.textContent.startsWith('取消后保持锁定')&&!b.disabled&&!b.hidden}window.runtime.EventsEmit('cancel-check',ok)})()`)
				} else if navigation {
					rt.EventsOn(ctx, "still-here", func(data ...interface{}) {
						if len(data) == 1 && data[0] == true {
							originalActive.Store(true)
						}
					})
					rt.WindowExecJS(ctx, fmt.Sprintf(`window.m0Root=document.documentElement;location.assign(%q)`, fixtureURL))
					go func() {
						time.Sleep(650 * time.Millisecond)
						rt.WindowExecJS(ctx, `if(window.m0Root===document.documentElement && document.getElementById('verify') && window.runtime)window.runtime.EventsEmit('still-here',true)`)
					}()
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
	if isolation && !isolationOK.Load() {
		panic("isolation regression")
	}
	if session && !sessionTested.Load() {
		panic("no session test")
	}
	if checkCancel && !cancelObserved.Load() {
		panic("cancel regression")
	}
	if smoke && !rendered.Load() {
		panic("M0 render failed")
	}
	if navigation {
		if navReached.Load() {
			fmt.Println("BLOCK M1: cross-origin loopback document requested")
		} else {
			if originalActive.Load() {
				fmt.Println("M0: original window active; no loopback request")
			} else {
				fmt.Println("M0: navigation result inconclusive")
			}
		}
	}
}
