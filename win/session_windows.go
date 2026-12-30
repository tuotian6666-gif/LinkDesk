package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"linkdesk/link"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"
)

const (
	idle = iota
	finding
	dialing
	checking
	waiting
	online
	stopping
)

const initialHint = "选择局域网或 Tailscale 设备，也可手动输入 Mac 的 IPv4 地址。"

var (
	legacySession bool
	tailSession   bool
	rttMS         int64
	stage         int
	remote        bool
	activeHot     switchKey
	hint          = initialHint
	code          string
	cancel        context.CancelFunc
	answer        chan bool

	pending = make(chan func(), 64)
)

func queue(f func()) {
	pending <- f
	ui("PostMessageW", mainWindow, 0x8001, 0, 0)
}
func end() {
	if cancel == nil || stage == stopping {
		return
	}
	stopBoard()
	cancel()
	stage = stopping
	hint = "正在断开…"
	update()
}
func winTrustStore() *link.TrustStore {
	dir := os.Getenv("APPDATA")
	if dir == "" {
		return nil
	}
	return link.LoadTrustStore(filepath.Join(dir, "LinkDesk", "trusted.json"))
}

func action() {
	if updating {
		return
	}
	switch stage {
	case idle:
		ip := net.ParseIP(strings.TrimSpace(address()))
		if !link.Local(ip) && !link.TailIP(ip) {
			hint = "请输入 Mac 的局域网 IPv4 地址或 Tailscale 的 100.x 地址。"
			update()
			ui("SetFocus", edit)
			return
		}
		stage = dialing
		page = devicesPage
		hint = "正在建立加密连接…"
		ctx, stop := context.WithCancel(context.Background())
		cancel = stop
		update()
		go func(s settings) {
			msg := session(ctx, ip.String(), s)
			if ctx.Err() != nil {
				msg = "连接已取消，键鼠由 Windows 控制。"
			}
			stop()
			queue(func() {
				stage = idle
				bindPreferences(nil)
				cancelRecording()
				bindFiles(nil)
				stopBoard()
				legacySession = false
				tailSession = false
				rttMS = 0
				cancel = nil
				answer = nil
				remote = false
				code = ""
				hint = msg
				ui("ShowWindow", overlay, 0)
				update()
			})
		}(options)
	case checking:
		if answer == nil {
			return
		}
		answer <- true
		answer = nil
		stage = waiting
		hint = "请在 Mac 上点击「数字一致，允许控制」。"
		update()
	case online, dialing, waiting:
		end()
	}
}
func session(ctx context.Context, ip string, s settings) string {
	d := net.Dialer{Timeout: 5 * time.Second, KeepAlive: 5 * time.Second}
	tail := link.TailIP(net.ParseIP(ip))
	if tail {
		own := link.TailAddresses()
		if len(own) == 0 {
			return "请先在 Windows 打开 Tailscale，并确认已分配 IPv4 地址。"
		}
		if own[0].Equal(net.ParseIP(ip)) {
			return "请填写 Mac 的 Tailscale 地址，不能填写本机地址。"
		}
		d.LocalAddr = &net.TCPAddr{IP: own[0]}
		d.Timeout = 9 * time.Second
	}
	raw, err := d.DialContext(ctx, "tcp4", fmt.Sprintf("%s:%d", ip, link.Port))
	if err != nil {
		if tail {
			return "请检查 Mac 端邻键版本、Tailscale 入站权限和 TCP 48571。"
		}
		return "连接失败。检查 Mac 地址、局域网和防火墙，然后重试。"
	}
	defer raw.Close()
	if tcp, ok := raw.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetKeepAlivePeriod(5 * time.Second)
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	unblock := context.AfterFunc(ctx, func() { raw.Close() })
	defer unblock()
	c := tls.Client(raw, link.ClientTLS())
	c.SetDeadline(time.Now().Add(6 * time.Second))
	if c.HandshakeContext(ctx) != nil {
		if tail {
			return "握手失败。请在 Mac 上更新邻键、授予辅助功能并断开旧连接。"
		}
		return "无法握手。请确认 Mac 已授权辅助功能且未被其他设备占用。"
	}
	legacy := c.ConnectionState().NegotiatedProtocol == link.Legacy
	if legacy && !s.Legacy() {
		return "旧版 Mac 仅支持左右居中排列。请更新 Mac 端，或改用左右居中。"
	}
	_, err = link.PairTrusted(ctx, c, false, winTrustStore(), func(task context.Context, digits string) bool {
		a := make(chan bool, 1)
		queue(func() {
			if task.Err() != nil {
				return
			}
			stage = checking
			answer = a
			code = digits
			hint = "两边的 8 位数字完全一致时，才在两台电脑上确认。"
			update()
		})
		select {
		case ok := <-a:
			return ok
		case <-task.Done():
			return false
		}
	})
	if err != nil {
		return "未完成配对。请确认 Mac 已授权辅助功能、没有其他连接，再重试。"
	}
	protocol := c.ConnectionState().NegotiatedProtocol
	var files *link.Files
	if link.SupportsFiles(protocol) {
		files = link.NewFiles(ctx, false, downloadFolder())
		files.Desktop = desktopFolder()
		go files.Run(c, stop)
	}
	var board *link.Clipboard
	if link.SupportsClipboard(protocol) {
		board = link.NewClipboard(ctx, false)
		go board.Run(c, stop)
	}
	prefs := link.NewPreferenceSync(ctx, protocol, false)
	if prefs != nil {
		go prefs.Run(c, stop)
	}
	// Enough headroom for a burst from high polling rate mice. The sender
	// merges queued moves before the next discrete input.
	out := make(chan link.Frame, 2048)
	back := make(chan int32, 1)
	var hookThread atomic.Uint32
	heartbeat := new(peerHeartbeat)
	wake := func() {
		if thread := hookThread.Load(); thread != 0 {
			ui("PostThreadMessageW", uintptr(thread), 0, 0, 0)
		}
	}
	defer context.AfterFunc(ctx, wake)()
	defer hookThread.Store(0)
	go func() {
		defer stop()
		var lastSample time.Time
		link.SendDesktop(ctx, c, out, func(y int32) {
			select {
			case back <- y:
				wake()
			default:
			}
		}, func(rtt time.Duration) {
			heartbeat.mark()
			if time.Since(lastSample) < time.Second {
				return
			}
			lastSample = time.Now()
			queue(func() {
				if ctx.Err() != nil || stage != online {
					return
				}
				rttMS = max(int64(1), rtt.Round(time.Millisecond).Milliseconds())
				if page == devicesPage && ui("IsIconic", mainWindow) == 0 {
					region := area(196, 68, 284, 32)
					ui("InvalidateRect", mainWindow, uintptr(unsafe.Pointer(&region)), 0)
				}
			})
		}, board, files, prefs)
	}()
	notify := func(mac bool, p point) {
		hot := current.Hot
		show := func() {
			if stage != online || ctx.Err() != nil {
				return
			}
			remote = mac
			activeHot = hot
			if mac {
				hint = returnHint()
				w := overlayWidth()
				ui("SetWindowPos", overlay, ^uintptr(0), uintptr(int(p.X)-px(w/2)), uintptr(int(p.Y)-px(21)), uintptr(px(w)), uintptr(px(42)), 0x50)
				ui("InvalidateRect", overlay, 0, 0)
			} else {
				hint = connectedHint()
				ui("ShowWindow", overlay, 0)
			}
			update()
		}
		// A stalled UI must never block the low-level input callbacks.
		select {
		case pending <- show:
			ui("PostMessageW", mainWindow, 0x8001, 0, 0)
		default:
			stop()
		}
	}
	err = runHooks(ctx, s, out, back, stop, notify, files, func() {
		current.prefs = prefs
		current.heartbeat = heartbeat
		hookThread.Store(uint32(call(kernel, "GetCurrentThreadId")))
		queue(func() {
			if ctx.Err() != nil {
				return
			}
			legacySession = legacy
			tailSession = tail
			sharedBoard = board
			if board != nil {
				ui("SetTimer", mainWindow, 45, 50, 0)
			}
			stage = online
			bindPreferences(prefs)
			bindFiles(files)
			code = ""
			hint = connectedHint()
			update()
		})
	})
	if err != nil {
		return err.Error()
	}
	return "连接已断开，键鼠已返回 Windows。请重新连接。"
}
func connectedHint() string {
	if !options.Hot.Enabled {
		if !options.Edge {
			return switchHint()
		}
		return "移到屏幕" + options.Name() + "侧的相邻区域切换，从 Mac 相邻边缘返回。"
	}
	if !options.Edge {
		return "按 " + options.Hot.name() + " 在两台电脑间切换。最小化窗口后仍可使用。"
	}
	if legacySession {
		return "已连接旧版 Mac，可使用左右居中布局和按键映射。"
	}
	return "移到屏幕" + options.Name() + "侧的相邻区域并稍停，或按 " + options.Hot.name() + " 切换到 Mac。"
}
