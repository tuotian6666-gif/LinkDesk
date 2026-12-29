package updater

import (
	"context"
	"time"
)

// All state and callbacks run on the native UI thread. Reserve excludes new
// sessions from the moment the dialog appears until installation completes.
type Controller struct {
	Dispatch                        func(func())
	Active                          func() bool
	Reserve                         func() bool
	Release                         func()
	Refresh                         func()
	Confirm                         func(string) bool
	Notice                          func(string)
	Quit                            func()
	checking, installing, prompting bool
	offer                           *candidate
	next                            time.Time
}

func (u *Controller) Busy() bool       { return u.checking || u.installing || u.prompting }
func (u *Controller) Installing() bool { return u.installing }
func (u *Controller) Available() bool  { return u.offer != nil }
func (u *Controller) Caption() string {
	switch {
	case u.installing:
		return "正在更新…"
	case u.checking:
		return "检查中…"
	case u.offer != nil:
		return "发现新版"
	default:
		return "检查更新"
	}
}

// Tick is called at startup and by an existing UI timer.
func (u *Controller) Tick(ctx context.Context) {
	if !time.Now().Before(u.next) {
		u.Check(ctx, false)
	}
}
func (u *Controller) Check(ctx context.Context, manual bool) {
	if u.Busy() || ctx.Err() != nil {
		return
	}
	if manual && u.offer != nil {
		u.prompt(ctx)
		return
	}
	u.next = time.Now().Add(24 * time.Hour)
	u.checking = true
	u.Refresh()
	go func() {
		c, err := latest(ctx)
		u.Dispatch(func() {
			u.checking = false
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				u.offer = c
			}
			u.Refresh()
			if err != nil {
				u.next = time.Now().Add(time.Hour)
				if manual && u.Active() {
					u.Notice(err.Error())
				}
			} else if c == nil {
				if manual && u.Active() {
					u.Notice("当前版本 " + Version + "，没有可用的更高正式版。")
				}
			} else if u.Active() {
				u.prompt(ctx)
			}
		})
	}()
}

func (u *Controller) prompt(ctx context.Context) {
	if u.offer == nil || u.Busy() || !u.Reserve() {
		return
	}
	u.prompting = true
	c := u.offer
	ok := u.Confirm(c.question())
	u.prompting = false
	if !ok || ctx.Err() != nil {
		u.Release()
		return
	}
	u.installing = true
	u.Refresh()
	go func() {
		data, err := c.download(ctx, client)
		if err == nil {
			err = install(ctx, c, data)
		}
		u.Dispatch(func() {
			u.installing = false
			if err == nil {
				u.Quit()
				return
			}
			u.offer = nil
			u.Release()
			u.Refresh()
			if ctx.Err() == nil {
				u.Notice(err.Error())
			}
		})
	}()
}
