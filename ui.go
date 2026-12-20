package main

// Экраны, меню, подтверждения, скринсейвер. UI однопоточный: всё, что может
// ждать (API momail, systemctl), делается в горутинах, а результат приходит
// в главный цикл через Results().

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	nScreens  = 4
	idleClock = 60 * time.Second            // минута простоя - часы-скринсейвер
	idleOff   = idleClock + 600*time.Second // ещё 10 минут - гасим панель
	toastTime = 1200 * time.Millisecond
	fastFrame = 80 * time.Millisecond // бегущая строка
	slowFrame = time.Second
)

// ProcInfo - дешёвые данные из /proc, читаются при отрисовке.
type ProcInfo struct {
	Uptime            int64
	Load              string
	MemUsed, MemTotal int64
	DiskFree          int64 // МБ, -1 - нет данных
}

// Env - всё, что UI берёт снаружи (подменяется в тестах).
type Env interface {
	Status() (*MailerStatus, error)
	Node() (NodeInfo, error)
	Sys() SysSnapshot
	Proc() ProcInfo
	Control(ctx context.Context, req map[string]any) (string, error)
	StartJob(started, logName string, argv ...string) string
	Power(action string) // "reboot" / "poweroff"
	Kick()
}

type menuItem int

const (
	mPoll menuItem = iota
	mMute
	mScan
	mReload
	mBackup
	mRestore
	mServices
	mNetwork
	mInfo
	mReboot
	mOff
	mExit
)

var menuItems = []menuItem{mPoll, mMute, mScan, mReload, mBackup, mRestore,
	mServices, mNetwork, mInfo, mReboot, mOff, mExit}

type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmRestore
	confirmReboot
	confirmOff
)

type UI struct {
	env        Env
	nodeAddr   string // NODE_ADDR / -a, иначе из node.yaml
	uplinkAddr string // UPLINK_ADDR, иначе из node.yaml

	screen    int
	menu      bool
	sel, top  int
	poll      []string // открыто подменю Poll now: адреса links, последний - Back
	psel      int
	ptop      int
	confirm   confirmKind
	waiting   bool // ждём ответа API на действие из меню
	toasts    []string
	toastEnd  time.Time
	lastInput time.Time
	fast      bool // на кадре есть бегущая строка
	results   chan string
}

func NewUI(env Env, nodeAddr, uplinkAddr string, screen int, now time.Time) *UI {
	return &UI{env: env, nodeAddr: nodeAddr, uplinkAddr: uplinkAddr,
		screen: ((screen % nScreens) + nScreens) % nScreens, lastInput: now,
		results: make(chan string, 8)}
}

// Results - сообщения от фоновых действий; главный цикл передаёт их в Toast.
func (u *UI) Results() <-chan string { return u.results }

func (u *UI) Toast(msgs ...string) {
	u.toasts = append(u.toasts, msgs...)
}

func (u *UI) Result(msg string) {
	u.waiting = false
	u.Toast(msg)
}

func (u *UI) Sleeping(now time.Time) bool { return now.Sub(u.lastInput) > idleOff }
func (u *UI) Idle(now time.Time) bool     { return now.Sub(u.lastInput) > idleClock }

// toastNow - текущий тост (и продвижение очереди по времени).
func (u *UI) toastNow(now time.Time) (string, bool) {
	for len(u.toasts) > 0 {
		if u.toastEnd.IsZero() {
			u.toastEnd = now.Add(toastTime)
		}
		if now.Before(u.toastEnd) {
			return u.toasts[0], true
		}
		u.toasts, u.toastEnd = u.toasts[1:], time.Time{}
	}
	return "", false
}

func (u *UI) node() NodeInfo { ni, _ := u.env.Node(); return ni }

func (u *UI) addr() string {
	if u.nodeAddr != "" {
		return u.nodeAddr
	}
	if a := u.node().Address; a != "" {
		return a
	}
	return "?:?/?"
}

func (u *UI) uplink() string {
	if u.uplinkAddr != "" {
		return u.uplinkAddr
	}
	return u.node().Uplink
}

// ---------- ввод ----------

func (u *UI) HandleKey(code uint16, now time.Time) {
	if u.Idle(now) { // фоновые опросы стояли - обновить данные сразу
		u.env.Kick()
	}
	if u.Sleeping(now) { // первое нажатие после сна только будит
		u.lastInput = now
		return
	}
	u.lastInput = now
	if _, ok := u.toastNow(now); ok { // нажатие закрывает тост
		u.toasts, u.toastEnd = u.toasts[1:], time.Time{}
		return
	}
	if u.waiting {
		return
	}
	switch {
	case u.confirm != confirmNone:
		if code == BtnA {
			u.doConfirmed(u.confirm)
		}
		u.confirm = confirmNone
	case u.poll != nil:
		u.pollKey(code)
	case u.menu:
		u.menuKey(code)
	default:
		switch code {
		case BtnRight:
			u.screen = (u.screen + 1) % nScreens
		case BtnLeft:
			u.screen = (u.screen + nScreens - 1) % nScreens
		case BtnCenter:
			u.menu, u.sel, u.top = true, 0, 0
			u.env.Kick() // свежий muted для пункта Mute/Unmute
		}
	}
}

const listRows = 5 // строк списка под заголовком

// scroll - вверх/вниз по списку из n пунктов, окно в listRows строк.
func scroll(code uint16, sel, top *int, n int) {
	switch code {
	case BtnUp:
		if *sel > 0 {
			*sel--
		}
	case BtnDown:
		if *sel < n-1 {
			*sel++
		}
	}
	*top = min(*top, *sel)
	*top = max(*top, *sel-(listRows-1))
}

func (u *UI) menuKey(code uint16) {
	switch code {
	case BtnUp, BtnDown:
		scroll(code, &u.sel, &u.top, len(menuItems))
	case BtnB:
		u.menu = false
	case BtnCenter:
		u.activate(menuItems[u.sel])
	}
}

// pollLinks - адреса для подменю Poll now: UPLINK_ADDR (если задан) и все
// links из node.yaml.
func (u *UI) pollLinks() []string {
	var out []string
	if u.uplinkAddr != "" {
		out = append(out, u.uplinkAddr)
	}
	for _, a := range u.node().Links {
		if a != u.uplinkAddr {
			out = append(out, a)
		}
	}
	return out
}

func (u *UI) pollKey(code uint16) {
	switch code {
	case BtnUp, BtnDown:
		scroll(code, &u.psel, &u.ptop, len(u.poll))
	case BtnB:
		u.poll = nil
	case BtnCenter:
		if u.psel == len(u.poll)-1 { // Back
			u.poll = nil
			return
		}
		// poll-файл создаёт сам momail (свой владелец outbound); подменю
		// остаётся открытым - можно опросить ещё один link
		u.control("poll queued", map[string]any{"action": "queue_poll", "address": u.poll[u.psel], "flavor": "normal"})
	}
}

// control - действие API в фоне; результат придёт через Results().
func (u *UI) control(ok string, req map[string]any) {
	u.waiting = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := u.env.Control(ctx, req)
		u.results <- shortErr(err, ok)
	}()
}

// shortErr - строка для экрана в 10 символов (подробности - в журнал).
func shortErr(err error, ok string) string {
	if err == nil {
		return ok
	}
	logf("momail API: %v", err)
	var ue *url.Error
	switch {
	case errors.Is(err, errNoAPI):
		return "no api"
	case errors.As(err, &ue):
		return "API down"
	case strings.HasPrefix(err.Error(), "401"):
		return "API token?"
	default:
		return "API error"
	}
}

func (u *UI) activate(it menuItem) {
	switch it {
	case mPoll:
		links := u.pollLinks()
		if len(links) == 0 {
			u.Toast("no links")
			return
		}
		u.poll, u.psel, u.ptop = append(links, "Back"), 0, 0
	case mMute:
		if st, _ := u.env.Status(); st != nil && st.Muted {
			u.control("unmuted", map[string]any{"action": "unmute"})
		} else {
			u.control("muted", map[string]any{"action": "mute"})
		}
	case mScan:
		u.control("rescan", map[string]any{"action": "force_scan"})
	case mReload:
		u.control("reloaded", map[string]any{"action": "reload_config"})
	case mBackup:
		u.Toast(u.env.StartJob("backup...", "backup.log", "fido-backup"))
	case mRestore:
		u.confirm = confirmRestore
	case mServices:
		s := u.env.Sys()
		u.Toast(unitBBS+" "+upDn(s.BBS), unitMailer+" "+upDn(s.Mailer))
	case mNetwork:
		u.Toast(orDash(u.env.Sys().WlanIP, "no ip"))
	case mInfo:
		u.Toast(u.addr())
	case mReboot:
		u.confirm = confirmReboot
	case mOff:
		u.confirm = confirmOff
	case mExit:
		u.menu = false
	}
}

func (u *UI) doConfirmed(k confirmKind) {
	switch k {
	case confirmRestore:
		// -R: после restore перезагрузка - Wi-Fi/connman, fstab и ZT identity
		// подхватываются только так, а с джойстика (без сети) иначе не перезагрузить
		u.Toast(u.env.StartJob("restoring", "restore.log", "fido-restore", "-R"))
	case confirmReboot:
		u.Toast("rebooting")
		u.env.Power("reboot")
	case confirmOff:
		u.Toast("halting")
		u.env.Power("poweroff")
	}
}

func (u *UI) menuLabel(it menuItem) string {
	switch it {
	case mPoll:
		return "Poll now"
	case mMute:
		if st, _ := u.env.Status(); st != nil && st.Muted {
			return "Unmute"
		}
		return "Mute"
	case mScan:
		return "Rescan"
	case mReload:
		return "Reload cfg"
	case mBackup:
		return "Backup"
	case mRestore:
		return "Restore"
	case mServices:
		return "Services"
	case mNetwork:
		return "Network"
	case mInfo:
		return "Info"
	case mReboot:
		return "Reboot"
	case mOff:
		return "Power off"
	}
	return "Exit"
}

// ---------- отрисовка ----------

// FrameInterval - когда перерисовать (после Render).
func (u *UI) FrameInterval(now time.Time) time.Duration {
	d := slowFrame
	if u.fast {
		d = fastFrame
	}
	if !u.toastEnd.IsZero() && u.toastEnd.Sub(now) < d {
		d = max(u.toastEnd.Sub(now), 10*time.Millisecond)
	}
	return d
}

func (u *UI) Render(c *Canvas, now time.Time) {
	c.Clear()
	u.fast = false
	ms := now.UnixMilli()
	marquee := func(cy int, s string) {
		if len(s) > Cols {
			u.fast = true
		}
		c.Marquee(0, cy, Cols, s, false, ms)
	}
	if u.Sleeping(now) { // панель погашена
		return
	}
	if msg, ok := u.toastNow(now); ok {
		marquee(2, msg)
		return
	}
	if u.waiting {
		c.Text(0, 2, "wait...", false)
		return
	}
	if u.confirm != confirmNone {
		what := map[confirmKind]string{confirmRestore: "Restore?", confirmReboot: "Reboot?", confirmOff: "Power off?"}[u.confirm]
		c.Text(0, 1, what, false)
		c.Text(0, 3, "A=yes", false)
		c.Text(0, 4, "B=no", false)
		return
	}
	list := func(title string, labels []string, sel, top int) {
		c.Text(0, 0, title, false)
		for i := 0; i < listRows && top+i < len(labels); i++ {
			if top+i == sel { // выбранный пункт инверсный; длинный - бежит
				if len(labels[sel]) > Cols {
					u.fast = true
				}
				c.Marquee(0, 1+i, Cols, labels[sel], true, ms)
			} else {
				c.Text(0, 1+i, labels[top+i], false)
			}
		}
	}
	if u.poll != nil {
		list("== POLL ==", u.poll, u.psel, u.ptop)
		return
	}
	if u.menu {
		labels := make([]string, len(menuItems))
		for i, it := range menuItems {
			labels[i] = u.menuLabel(it)
		}
		list("== MENU ==", labels, u.sel, u.top)
		return
	}
	if u.Idle(now) {
		renderClock(c, now)
		return
	}
	switch u.screen {
	case 0:
		u.screenNode(c, now, marquee)
	case 1:
		u.screenLink(c, now, marquee)
	case 2:
		u.screenSys(c)
	case 3:
		u.screenNet(c, marquee)
	}
}

func (u *UI) screenNode(c *Canvas, now time.Time, marquee func(int, string)) {
	s := u.env.Sys()
	st, _ := u.env.Status()
	marquee(0, u.addr())
	if st != nil && !st.StartedAt.IsZero() { // аптайм momail
		c.Text(0, 1, "up "+shortUptime(now.Sub(st.StartedAt)), false)
	}
	c.Text(0, 2, "BBS "+map[bool]string{true: "up", false: "DOWN"}[s.BBS], false)
	if s.Inbound < 0 {
		c.Text(0, 3, "IN n/a", false)
	} else {
		c.Text(0, 3, fmt.Sprintf("IN %d", s.Inbound), false)
	}
	c.Text(0, 4, "MAIL "+map[bool]string{true: "up", false: "off"}[s.Mailer], false)
	switch {
	case st == nil:
		c.Text(0, 5, "api --", false)
	case st.Muted:
		c.Text(0, 5, "MUTED", true)
	case st.NextScanIn <= 0:
		c.Text(0, 5, "scan now", false)
	default:
		c.Text(0, 5, fmt.Sprintf("scan %ds", st.NextScanIn), false)
	}
}

func (u *UI) screenLink(c *Canvas, now time.Time, marquee func(int, string)) {
	s := u.env.Sys()
	st, _ := u.env.Status()
	c.Text(0, 0, "-- LINK --", false)
	state := "idle"
	switch {
	case !s.Mailer:
		state = "off"
	case st == nil:
		state = "?"
	case len(st.Sessions) > 0:
		state = fmt.Sprintf("busy %d", len(st.Sessions))
	}
	c.Text(0, 1, "mom "+state, false)
	last := "--:--"
	if st != nil {
		if t, ok := st.LastOK(); ok {
			last = lastSeen(t, now)
		}
	}
	c.Text(0, 2, "last "+last, false)
	marquee(3, "up "+orDash(u.uplink(), "-"))
	c.Text(0, 4, fmt.Sprintf("port %d", u.node().Port), false)
	if st != nil {
		c.Text(0, 5, fmt.Sprintf("out %d", len(st.OutboundQueue)), false)
	}
}

func (u *UI) screenSys(c *Canvas) {
	p := u.env.Proc()
	c.Text(0, 0, "-- SYS --", false)
	c.Text(0, 1, "up "+humanDuration(p.Uptime), false)
	c.Text(0, 2, "ld "+p.Load, false)
	c.Text(0, 3, fmt.Sprintf("m %d/%d", p.MemUsed, p.MemTotal), false)
	switch {
	case p.DiskFree < 0:
		c.Text(0, 4, "d ?", false)
	case p.DiskFree >= 1024:
		c.Text(0, 4, fmt.Sprintf("d %.1fG", float64(p.DiskFree)/1024), false)
	default:
		c.Text(0, 4, fmt.Sprintf("d %dM", p.DiskFree), false)
	}
}

func (u *UI) screenNet(c *Canvas, marquee func(int, string)) {
	s := u.env.Sys()
	c.Text(0, 0, "-- NET --", false)
	marquee(1, orDash(s.WlanIP, "no ip"))
	marquee(2, orDash(s.SSID, "-"))
	marquee(3, "zt "+orDash(s.ZT, "-"))
	c.Text(0, 4, fmt.Sprintf("sig %ddBm", s.Signal), false)
	if s.Signal != 0 {
		pct := (s.Signal + 95) * 2
		switch {
		case s.Signal > -50:
			pct = 100
		case s.Signal < -90:
			pct = 5
		}
		c.Bar(5, pct)
	}
}

func triangleWave(t int64, maxVal, period int) int {
	if maxVal <= 0 || period <= 0 {
		return 0
	}
	m := t % int64(2*period)
	if m > int64(period) {
		m = int64(2*period) - m
	}
	return int(int64(maxVal) * m / int64(period))
}

// renderClock - часы двойного размера, медленно плавают по экрану (против
// выгорания OLED): проход от края до края - ~10 минут.
func renderClock(c *Canvas, now time.Time) {
	s := now.Format("15:04")
	tw, th := len(s)*12, 14
	sec := now.Unix()
	ox := triangleWave(sec, max(W-tw, 0), 600)
	oy := triangleWave(sec+150, max(H-th, 0), 530)
	c.BigText(ox, oy, s)
}

// ---------- форматирование ----------

func upDn(b bool) string {
	if b {
		return "up"
	}
	return "DN"
}

func orDash(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// shortUptime: "05:23" до суток, "3d 04h" дальше.
func shortUptime(d time.Duration) string {
	sec := int64(d / time.Second)
	if sec < 0 {
		sec = 0
	}
	if sec >= 86400 {
		return fmt.Sprintf("%dd %02dh", sec/86400, sec%86400/3600)
	}
	return fmt.Sprintf("%02d:%02d", sec/3600, sec%3600/60)
}

// lastSeen: "HH:MM" за последние сутки (местное время), иначе "Nd".
func lastSeen(t, now time.Time) string {
	if now.Sub(t) < 24*time.Hour {
		return t.Local().Format("15:04")
	}
	return fmt.Sprintf("%dd", int(now.Sub(t)/(24*time.Hour)))
}
