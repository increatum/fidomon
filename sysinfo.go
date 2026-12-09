package main

// Системные данные: службы, сеть, /proc. Внешние команды (systemctl,
// connmanctl) - только из фонового опроса и с таймаутом.

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	unitMailer = "momail"
	unitBBS    = "avocado"
)

func runCmd(ctx context.Context, timeout time.Duration, name string, args ...string) []byte {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output() // is-active: код != 0 у неактивных
	return out
}

// servicesActive: systemctl is-active u1 u2 ... - по строке на юнит.
func servicesActive(ctx context.Context, units ...string) map[string]bool {
	res := make(map[string]bool, len(units))
	lines := strings.Split(string(runCmd(ctx, 3*time.Second, "systemctl", append([]string{"is-active"}, units...)...)), "\n")
	for i, u := range units {
		res[u] = i < len(lines) && strings.TrimSpace(lines[i]) == "active"
	}
	return res
}

// ifaceIPv4 - первый IPv4 интерфейса, кроме link-local 169.254.
func ifaceIPv4(ifc net.Interface) string {
	addrs, err := ifc.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip4 := ipn.IP.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() {
				return ip4.String()
			}
		}
	}
	return ""
}

func wlanIP() string {
	if ifc, err := net.InterfaceByName("wlan0"); err == nil {
		return ifaceIPv4(*ifc)
	}
	return ""
}

// ztIP - адрес на интерфейсе ZeroTier (zt*).
func ztIP() string {
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if strings.HasPrefix(ifc.Name, "zt") {
			if ip := ifaceIPv4(ifc); ip != "" {
				return ip
			}
		}
	}
	return ""
}

// parseConnmanSSID: строки `connmanctl services` вида
// "*AO My Net             wifi_0011_4d79_managed_psk". Берём подключённый
// (O - online, R - ready) wifi-сервис: ZT connman тоже показывает, как "Wired".
func parseConnmanSSID(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 4 || line[0] != '*' || (line[2] != 'O' && line[2] != 'R') {
			continue
		}
		rest := strings.TrimSpace(line[4:])
		i := strings.LastIndexAny(rest, " \t")
		if i < 0 || !strings.HasPrefix(rest[i+1:], "wifi_") {
			continue
		}
		return strings.TrimSpace(rest[:i])
	}
	return ""
}

// parseWirelessLevel: уровень сигнала wlan0 (dBm) из /proc/net/wireless.
func parseWirelessLevel(data []byte) int {
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 4 && f[0] == "wlan0:" {
			v, err := strconv.ParseFloat(strings.TrimSuffix(f[3], "."), 64)
			if err == nil {
				return int(v)
			}
		}
	}
	return 0
}

// countRegular - число обычных файлов в каталоге (без скрытых и подкаталогов).
func countRegular(dir string) int {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return -1
	}
	n := 0
	for _, e := range ents {
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") {
			n++
		}
	}
	return n
}

// SysSnapshot - то, что долго получать, обновляется в фоне.
type SysSnapshot struct {
	Mailer, BBS bool
	WlanIP      string
	SSID        string
	ZT          string
	Signal      int // dBm, 0 - нет данных
	Inbound     int // -1 - нет каталога
}

type SysPoller struct {
	mu      sync.Mutex
	snap    SysSnapshot
	inbound func() string
	kick    chan struct{}
}

func NewSysPoller(inbound func() string) *SysPoller {
	return &SysPoller{inbound: inbound, kick: make(chan struct{}, 1)}
}

// Kick - обновить вне очереди.
func (p *SysPoller) Kick() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

func (p *SysPoller) Get() SysSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snap
}

func (p *SysPoller) poll(ctx context.Context) {
	var s SysSnapshot
	svc := servicesActive(ctx, unitMailer, unitBBS)
	s.Mailer, s.BBS = svc[unitMailer], svc[unitBBS]
	s.WlanIP, s.ZT = wlanIP(), ztIP()
	s.SSID = parseConnmanSSID(runCmd(ctx, 3*time.Second, "connmanctl", "services"))
	if data, err := os.ReadFile("/proc/net/wireless"); err == nil {
		s.Signal = parseWirelessLevel(data)
	}
	s.Inbound = -1
	if dir := p.inbound(); dir != "" {
		s.Inbound = countRegular(dir)
	}
	p.mu.Lock()
	p.snap = s
	p.mu.Unlock()
}

func (p *SysPoller) Run(ctx context.Context, interval time.Duration, active func() bool) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if active() {
			p.poll(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.kick:
		}
	}
}

// ---------- дешёвое, читается при отрисовке ----------

func uptimeSeconds() int64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(data))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return int64(v)
}

func loadAvg() string {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "?"
	}
	if f := strings.Fields(string(data)); len(f) > 0 {
		return f[0]
	}
	return "?"
}

// memMB - занято/всего, МБ.
func memMB() (used, total int64) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var tot, avail int64
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			tot = v
		case "MemAvailable:":
			avail = v
		}
	}
	return (tot - avail) / 1024, tot / 1024
}

func diskFreeMB(path string) int64 {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return -1
	}
	return int64(s.Bavail) * int64(s.Bsize) / (1 << 20)
}

// humanDuration: "5h 03m" / "3d 04h".
func humanDuration(sec int64) string {
	if sec >= 86400 {
		return fmt.Sprintf("%dd %dh", sec/86400, sec%86400/3600)
	}
	return fmt.Sprintf("%dh %02dm", sec/3600, sec%3600/60)
}
