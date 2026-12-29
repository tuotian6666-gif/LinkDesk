package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego/objc"
	"linkdesk/link"
)

func init() { runtime.LockOSThread() }

type id = objc.ID

func cls(s string) id                    { return id(objc.GetClass(s)) }
func msg(o id, s string, args ...any) id { return o.Send(objc.RegisterName(s), args...) }
func str(s string) id                    { return msg(cls("NSString"), "stringWithUTF8String:", s) }
func text(o id, s string)                { msg(o, "setStringValue:", str(s)) }
func label(x, y, w, h, size float64, bold bool, s string) id {
	l := msg(cls("NSTextField"), "labelWithString:", str(s))
	msg(l, "setFrame:", rect{x, y, w, h})
	name := "systemFontOfSize:"
	if bold {
		name = "boldSystemFontOfSize:"
	}
	msg(l, "setFont:", msg(cls("NSFont"), name, size))
	msg(l, "setAlignment:", int64(1))
	msg(l, "setLineBreakMode:", int64(4))
	msg(view, "addSubview:", l)
	return l
}
func button(x, y, w float64, title, action string) id {
	b := msg(cls("NSButton"), "buttonWithTitle:target:action:", str(title), delegate, objc.RegisterName(action))
	msg(b, "setFrame:", rect{x, y, w, 36})
	msg(view, "addSubview:", b)
	return b
}

var (
	app, window, view, delegate, addresses, status, detail, number, approve, cancelButton, access, privacy id
	changes                                                                                                = make(chan func(), 32)
	allowed, busy                                                                                          atomic.Bool
	root, shutdown                                                                                         = context.WithCancel(context.Background())
	disconnected                                                                                           = make(chan struct{})
	closeConn                                                                                              context.CancelFunc
	answer                                                                                                 chan bool
	lastCheck                                                                                              time.Time
	netError                                                                                               string
	peer                                                                                                   string
)

func initUI() {
	app = msg(cls("NSApplication"), "sharedApplication")
	msg(app, "setActivationPolicy:", int64(0))
	class, err := objc.RegisterClass("LinkDeskController", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		{Cmd: objc.RegisterName("tick:"), Fn: func(id, objc.SEL, id) { tick() }},
		{Cmd: objc.RegisterName("grant:"), Fn: func(id, objc.SEL, id) {
			if !trusted() && requestAccess != nil {
				requestAccess()
			}
			url := msg(cls("NSURL"), "URLWithString:", str("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"))
			msg(msg(cls("NSWorkspace"), "sharedWorkspace"), "openURL:", url)
		}},
		{Cmd: objc.RegisterName("confirm:"), Fn: func(id, objc.SEL, id) {
			if answer != nil && trusted() {
				answer <- true
				answer = nil
				msg(approve, "setEnabled:", false)
				text(detail, "请在 Windows 端确认相同的数字")
			}
		}},
		{Cmd: objc.RegisterName("toggleClipboard:"), Fn: func(id, objc.SEL, id) {
			if sharedBoard != nil {
				sharedBoard.Toggle()
				pollBoard()
			}
		}},
		{Cmd: objc.RegisterName("endSession:"), Fn: func(id, objc.SEL, id) { disconnect() }},
		{Cmd: objc.RegisterName("windowWillClose:"), Fn: func(id, objc.SEL, id) { msg(app, "terminate:", id(0)) }},
		{Cmd: objc.RegisterName("applicationWillTerminate:"), Fn: func(id, objc.SEL, id) {
			shutdown()
			disconnect()
			select {
			case <-disconnected:
			case <-time.After(time.Second):
			}
		}},
	})
	if err != nil {
		panic(err)
	}
	delegate = msg(id(class), "new")
	msg(app, "setDelegate:", delegate)
	menu := msg(cls("NSMenu"), "new")
	item := msg(cls("NSMenuItem"), "new")
	msg(menu, "addItem:", item)
	sub := msg(cls("NSMenu"), "new")
	msg(sub, "addItemWithTitle:action:keyEquivalent:", str("退出邻键"), objc.RegisterName("terminate:"), str("q"))
	msg(item, "setSubmenu:", sub)
	msg(app, "setMainMenu:", menu)
	window = msg(msg(cls("NSWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:", rect{0, 0, 494, 408}, uint64(7), uint64(2), false)
	msg(window, "setTitle:", str("邻键  ·  LinkDesk 2.1"))
	msg(window, "setReleasedWhenClosed:", false)
	msg(window, "setDelegate:", delegate)
	msg(window, "center")
	view = msg(window, "contentView")
	icon := msg(msg(cls("NSImageView"), "alloc"), "initWithFrame:", rect{213, 326, 68, 68})
	msg(icon, "setImage:", msg(app, "applicationIconImage"))
	msg(icon, "setImageScaling:", int64(3))
	msg(view, "addSubview:", icon)
	status = label(14, 289, 466, 33, 23, true, "正在准备")
	detail = label(16, 257, 462, 24, 14, false, "")
	number = label(14, 186, 466, 60, 38, true, "")
	msg(number, "setFont:", msg(cls("NSFont"), "monospacedDigitSystemFontOfSize:weight:", float64(38), float64(0.35)))
	msg(number, "setTextColor:", msg(cls("NSColor"), "controlAccentColor"))
	addresses = label(10, 141, 474, 27, 15, true, "")
	approve = button(242, 87, 192, "数字一致，允许控制", "confirm:")
	cancelButton = button(60, 87, 168, "拒绝", "endSession:")
	access = button(124, 87, 246, "打开辅助功能设置", "grant:")
	clipButton = button(242, 87, 204, "开启剪贴板同步", "toggleClipboard:")
	msg(clipButton, "setHidden:", true)
	privacy = label(12, 40, 470, 24, 13, false, "")
	msg(privacy, "setTextColor:", msg(cls("NSColor"), "secondaryLabelColor"))
	msg(label(14, 17, 466, 21, 12, false, "局域网 / Tailscale   ·   TLS 1.3   ·   关闭窗口即停止接收"), "setTextColor:", msg(cls("NSColor"), "secondaryLabelColor"))
	msg(msg(cls("NSDistributedNotificationCenter"), "defaultCenter"), "addObserver:selector:name:object:", delegate, objc.RegisterName("endSession:"), str("com.apple.screenIsLocked"), id(0))
	center := msg(msg(cls("NSWorkspace"), "sharedWorkspace"), "notificationCenter")
	for _, name := range []string{"NSWorkspaceWillSleepNotification", "NSWorkspaceSessionDidResignActiveNotification"} {
		msg(center, "addObserver:selector:name:object:", delegate, objc.RegisterName("endSession:"), str(name), id(0))
	}
	msg(cls("NSTimer"), "scheduledTimerWithTimeInterval:target:selector:userInfo:repeats:", float64(0.033), delegate, objc.RegisterName("tick:"), id(0), true)
	tick()
	msg(window, "makeKeyAndOrderFront:", id(0))
	msg(app, "activateIgnoringOtherApps:", true)
}
func disconnect() {
	sharedBoard = nil
	msg(clipButton, "setHidden:", true)
	if closeConn != nil {
		closeConn()
	}
	answer = nil
	msg(approve, "setEnabled:", false)
}
func idle() {
	msg(clipButton, "setHidden:", true)
	msg(approve, "setHidden:", true)
	msg(cancelButton, "setHidden:", true)
	msg(access, "setHidden:", allowed.Load())
	text(number, "")
	text(privacy, "仅同意你本人发起的配对请求")
	switch {
	case netError != "":
		text(status, "无法开启接收")
		text(detail, netError)
	case !allowed.Load():
		text(status, "允许邻键控制这台 Mac")
		text(detail, "在“辅助功能”里打开 LinkDesk 开关，必要时手动添加此应用")
		text(number, "⌘")
	case len(link.Addresses()) == 0 && len(link.TailAddresses()) == 0:
		text(status, "请连接局域网或 Tailscale")
		text(detail, "在两台电脑上开启 Tailscale，或使用同一局域网")
	default:
		text(status, "等待 Windows 连接")
		text(detail, "Windows 可选设备，也可手动填写下方地址")
		text(number, "↔")
		text(privacy, "局域网设备名    "+deviceName)
	}
}
func tick() {
	for len(changes) > 0 {
		(<-changes)()
	}
	pollBoard()
	if time.Since(lastCheck) < time.Second {
		return
	}
	lastCheck = time.Now()
	allowed.Store(trusted())
	if !allowed.Load() {
		disconnect()
	}
	ips := link.Addresses()
	if tails := link.TailAddresses(); len(tails) > 0 {
		ips = append([]string{"Tailscale  " + tails[0].String()}, ips...)
	}
	if len(ips) > 0 {
		text(addresses, strings.Join(ips, "   /   "))
	} else {
		text(addresses, "暂无可用 IPv4 地址")
	}
	if closeConn == nil {
		idle()
	}
}
func ask(ctx context.Context, code string, stop context.CancelFunc, ip string) bool {
	a := make(chan bool, 1)
	changes <- func() {
		if ctx.Err() != nil {
			return
		}
		closeConn = stop
		peer = ip
		answer = a
		text(status, "核对两边的数字")
		text(detail, ip+"  请求使用键盘和鼠标控制这台 Mac")
		text(number, code)
		text(privacy, "数字完全一致时，才在两台电脑上确认")
		msg(approve, "setHidden:", false)
		msg(approve, "setEnabled:", true)
		msg(cancelButton, "setTitle:", str("拒绝"))
		msg(cancelButton, "setHidden:", false)
		msg(access, "setHidden:", true)
		msg(window, "deminiaturize:", id(0))
		msg(window, "makeKeyAndOrderFront:", id(0))
		msg(app, "requestUserAttention:", int64(10))
	}
	select {
	case ok := <-a:
		return ok
	case <-ctx.Done():
		return false
	}
}
func connected(active bool) {
	answer = nil
	text(status, "已连接  ·  "+peer)
	text(privacy, "按 Windows 键盘上的 F12 切换控制")
	msg(approve, "setHidden:", true)
	msg(cancelButton, "setTitle:", str("断开连接"))
	if sharedBoard != nil {
		msg(cancelButton, "setFrame:", rect{48, 87, 182, 36})
		msg(clipButton, "setHidden:", false)
		text(privacy, "双端开启后同步新复制的纯文本，复制敏感信息前请关闭")
	} else {
		msg(cancelButton, "setFrame:", rect{159, 87, 176, 36})
	}
	if active {
		text(detail, "正在接收来自 Windows 的键盘和鼠标输入")
		text(number, "Mac")
	} else {
		text(detail, "键鼠当前在 Windows，随时可以切换")
		text(number, "Windows")
	}
}
func serve(raw net.Conn, cfg *tls.Config) {
	ctx, stop := context.WithCancel(root)
	defer stop()
	defer raw.Close()
	unblock := context.AfterFunc(ctx, func() { raw.Close() })
	defer unblock()
	defer func() {
		changes <- func() {
			sharedBoard = nil
			boardTitle = ""
			if sessionActivity != 0 {
				msg(msg(cls("NSProcessInfo"), "processInfo"), "endActivity:", sessionActivity)
				msg(sessionActivity, "release")
				sessionActivity = 0
			}
			closeConn = nil
			answer = nil
			msg(cancelButton, "setFrame:", rect{60, 87, 168, 36})
			idle()
		}
	}()
	ip := raw.RemoteAddr().(*net.TCPAddr).IP.String()
	c := tls.Server(raw, cfg)
	err := link.Pair(ctx, c, true, func(task context.Context, code string) bool { return ask(task, code, stop, ip) })
	if err != nil || !allowed.Load() || ctx.Err() != nil {
		return
	}
	var board *link.Clipboard
	if c.ConnectionState().NegotiatedProtocol == link.Protocol {
		board = link.NewClipboard(ctx, true)
		go board.Run(c, stop)
	}
	changes <- func() {
		if ctx.Err() != nil {
			return
		}
		sharedBoard = board
		// NSActivityUserInitiatedAllowingIdleSystemSleep. End it on disconnect.
		pi := msg(cls("NSProcessInfo"), "processInfo")
		sessionActivity = msg(msg(pi, "beginActivityWithOptions:reason:", uint64(0x00efffff), str("邻键已配对，保持键鼠响应")), "retain")
		connected(false)
	}
	q := &quartz{src: sourceCreate(-1), notify: func(active bool) { changes <- func() { connected(active) } }}
	if q.src != 0 {
		defer release(q.src)
	}
	// Initialize the display and Quartz event machinery once at pairing.
	// No event is posted until the sender explicitly transfers control.
	q.Size()
	if trial := mouseEvent(q.src, 5, point{}, 0); trial != 0 {
		release(trial)
	}
	link.ReceiveSession(c, q, board)
}
func listen() {
	defer close(disconnected)
	cfg, err := link.ServerTLS()
	if err != nil {
		changes <- func() { netError = "无法初始化加密连接，请重新打开应用" }
		return
	}
	l, err := net.Listen("tcp4", fmt.Sprintf(":%d", link.Port))
	if err != nil {
		changes <- func() { netError = "端口 48571 已占用，请检查邻键是否已经打开" }
		return
	}
	defer l.Close()
	go link.Advertise(root, deviceName, func() byte {
		if !allowed.Load() {
			return link.NeedsAccess
		}
		if busy.Load() {
			return link.Occupied
		}
		return link.Available
	})
	stop := context.AfterFunc(root, func() { l.Close() })
	defer stop()
	var handlers sync.WaitGroup
	defer handlers.Wait()
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		local := conn.LocalAddr().(*net.TCPAddr).IP
		var tunnels []net.IP
		if link.TailIP(local) {
			tunnels = link.TailAddresses()
		}
		if !link.AcceptPeer(local, conn.RemoteAddr().(*net.TCPAddr).IP, tunnels) || !allowed.Load() || !busy.CompareAndSwap(false, true) {
			conn.Close()
			continue
		}
		handlers.Go(func() {
			serve(conn, cfg)
			busy.Store(false)
		})
	}
}

var deviceName string
var sessionActivity id

func main() {
	host, _ := os.Hostname()
	deviceName = link.DisplayName(host)
	bind()
	pool := msg(cls("NSAutoreleasePool"), "new")
	defer msg(pool, "drain")
	initUI()
	go listen()
	msg(app, "run")
}
