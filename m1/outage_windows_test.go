package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// Each fixture endpoint only relays bytes to the single in-memory lab on loopback.
// Pause downstream bytes, including the server banner of new connections.
type labStream struct {
	current  atomic.Pointer[net.TCPConn]
	delay    atomic.Int64
	until    atomic.Int64
	accepted atomic.Int32
	port     int
}

func relayLab(t *testing.T, labPort int) *labStream {
	t.Helper()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	check(t, e)
	gate := &labStream{port: l.Addr().(*net.TCPAddr).Port}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); l.Close() })
	go func() {
		for {
			local, e := l.Accept()
			if e != nil {
				return
			}
			gate.current.Store(local.(*net.TCPConn))
			gate.accepted.Add(1)
			go func(local net.Conn) {
				defer local.Close()
				upstream, e := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp4", fmt.Sprintf("127.0.0.1:%d", labPort))
				if e != nil {
					return
				}
				defer upstream.Close()
				stop := context.AfterFunc(ctx, func() { local.Close(); upstream.Close() })
				defer stop()
				done := make(chan struct{})
				go func() {
					_, _ = io.Copy(paced{upstream, gate}, local)
					close(done)
					upstream.Close()
				}()
				buf := make([]byte, 32768)
				for {
					n, err := upstream.Read(buf)
					if n > 0 {
						if d := time.Until(time.UnixMilli(gate.until.Load())); d > 0 {
							select {
							case <-ctx.Done():
								return
							case <-done:
								return
							case <-time.After(d):
							}
						}
						if _, e := (paced{local, gate}).Write(buf[:n]); e != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}(local)
		}
	}()
	return gate
}

func testOutages(t *testing.T, b *Backend, p Profile, host string) {
	const cancelIndex = 3
	const controlIndex = 4
	seconds := []int{5, 30, 90, 90, 0}
	var gates []*labStream
	var ids []string
	for i := range seconds {
		gate := relayLab(t, p.Port)
		profile := p
		profile.Port = gate.port
		profile.Name = fmt.Sprintf("loopback-%d", i)
		id, e := b.Save(profile)
		check(t, e)
		check(t, b.Trust(id, fingerprint(host)))
		check(t, b.Connect(id))
		gates = append(gates, gate)
		ids = append(ids, id)
	}
	var before State
	for begin := time.Now(); ; {
		before = b.State()
		ready := true
		for _, id := range ids {
			a := before.Tabs[id]
			if a.Status == "已停止" || time.Since(begin) > 12*time.Second {
				t.Fatal("initial connection failed", a.Message)
			}
			if len(a.Samples) < 2 {
				ready = false
			}
		}
		if ready {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	start := time.Now()
	for i, g := range gates {
		if g.accepted.Load() != 2 {
			t.Fatal("expected a single pin check and SSH stream")
		}
		g.until.Store(start.Add(time.Duration(seconds[i]) * time.Second).UnixMilli())
	}
	var recovered [5]bool
	var cancelled bool
	for {
		now := time.Now()
		state := b.State()
		if now.Sub(start) > 128*time.Second || state.Locked {
			t.Fatalf("recovery deadline exceeded: %v", recovered)
		}
		for i, id := range ids {
			g := gates[i]
			cur, ok := state.Tabs[id]
			if i == cancelIndex && cancelled {
				if ok || g.accepted.Load() != 2 {
					t.Fatal("cancelled stream retried")
				}
				continue
			}
			if !ok || cur.Status == "已停止" {
				t.Fatalf("stream %d stopped: %s", i, cur.Message)
			}
			if i == cancelIndex && cur.Status == "等待重连" {
				check(t, b.Disconnect(id))
				cancelled = true
				t.Logf("cancelled at %.1fs", now.Sub(start).Seconds())
				continue
			}
			if (i == 0 || i == controlIndex) && (cur.Status != "在线" || cur.Token != before.Tabs[id].Token || g.accepted.Load() != 2) {
				t.Fatalf("unnecessary reconnect %d", i)
			}
			if g.accepted.Load() > 7 {
				t.Fatal("retry limit exceeded")
			}
			last := cur.Samples[len(cur.Samples)-1].At
			if i == controlIndex && now.UnixMilli()-last > 8000 {
				t.Fatal("control stream stalled")
			}
			if i >= cancelIndex || cur.Status != "在线" || last <= g.until.Load() || recovered[i] {
				continue
			}
			if i > 0 && (cur.Token == before.Tabs[id].Token || g.accepted.Load() < 3) {
				t.Fatal("stale connection reused")
			}
			t.Logf("%ds pause, next sample %.1fs after release, %d extra SSH attempts", seconds[i], float64(last-g.until.Load())/1000, g.accepted.Load()-2)
			recovered[i] = true
		}
		if recovered[0] && recovered[1] && recovered[2] && cancelled {
			t.Logf("control stream: %d samples, no extra connection", len(state.Tabs[ids[controlIndex]].Samples))
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
