package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

// ---------- раскладка структур ядра ----------

func TestKernelStructSizes(t *testing.T) {
	want := map[string][2]uintptr{"386": {68, 16}, "amd64": {80, 24}}[runtime.GOARCH]
	if want[0] == 0 {
		t.Skip("no reference sizes for " + runtime.GOARCH)
	}
	if got := unsafe.Sizeof(fbFixScreenInfo{}); got != want[0] {
		t.Errorf("fb_fix_screeninfo: %d bytes, kernel has %d", got, want[0])
	}
	if got := unsafe.Sizeof(fbFixScreenInfo{}.LineLength); got != 4 {
		t.Errorf("line_length size %d", got)
	}
	if off := unsafe.Offsetof(fbFixScreenInfo{}.LineLength); off != map[string]uintptr{"386": 44, "amd64": 48}[runtime.GOARCH] {
		t.Errorf("line_length at offset %d", off)
	}
	if uintptr(inputEventSize) != want[1] {
		t.Errorf("input_event: %d bytes, kernel has %d", inputEventSize, want[1])
	}
}

// ---------- ввод ----------

func event(typ, code uint16, val int32) []byte {
	b := make([]byte, inputEventSize)
	t := inputEventSize - 8
	binary.NativeEndian.PutUint16(b[t:], typ)
	binary.NativeEndian.PutUint16(b[t+2:], code)
	binary.NativeEndian.PutUint32(b[t+4:], uint32(val))
	return b
}

func TestParseEvents(t *testing.T) {
	var buf []byte
	buf = append(buf, event(evKey, BtnCenter, 1)...) // нажатие
	buf = append(buf, event(0, 0, 0)...)             // EV_SYN
	buf = append(buf, event(evKey, BtnCenter, 0)...) // отпускание
	buf = append(buf, event(evKey, BtnA, 2)...)      // автоповтор
	buf = append(buf, event(evKey, BtnB, 1)...)
	got := parseEvents(buf)
	if len(got) != 2 || got[0] != BtnCenter || got[1] != BtnB {
		t.Fatalf("got %v", got)
	}
}

func TestParseTermKeys(t *testing.T) {
	keys, rest := parseTermKeys([]byte("\x1b[C\x1b[Dab\rq\x1b["))
	want := []uint16{BtnRight, BtnLeft, BtnA, BtnB, BtnCenter, keyQuit}
	if len(keys) != len(want) || string(rest) != "\x1b[" {
		t.Fatalf("keys %v rest %q", keys, rest)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys %v", keys)
		}
	}
	keys, _ = parseTermKeys(append(rest, 'A'))
	if len(keys) != 1 || keys[0] != BtnUp {
		t.Fatalf("split escape: %v", keys)
	}
}

// ---------- конфигурация ----------

func TestLoadConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fidomon.cfg")
	os.WriteFile(p, []byte("# c\r\nNODE_ADDR = 2:5030/165\r\nUPLINK_ADDR=2:5030/731\nBACKEND=binkd\nBINKD_CFG=/x\nLOG_DIR=/l\nFOO=1\nMONODE_CFG=/n.yaml\n"), 0o644)
	cfg := defaultConfig()
	var warn bytes.Buffer
	if err := loadConfig(p, &cfg, &warn); err != nil {
		t.Fatal(err)
	}
	if cfg.NodeAddr != "2:5030/165" || cfg.UplinkAddr != "2:5030/731" || cfg.LogDir != "/l" || cfg.NodeCfg != "/n.yaml" {
		t.Fatalf("%+v", cfg)
	}
	for _, w := range []string{"BACKEND=binkd", "BINKD_CFG ignored", "unknown key FOO"} {
		if !strings.Contains(warn.String(), w) {
			t.Errorf("no warning %q in %q", w, warn.String())
		}
	}
	if err := loadConfig(filepath.Join(t.TempDir(), "none"), &cfg, io.Discard); err == nil {
		t.Error("missing file: no error")
	}
}

const nodeYAML = `node:
  name: Test
  addresses:
    - 2:5030/165
    - 2:5020/9999
paths:
  secure_inbound: data/inbound
  outbound: /x/outbound
links:
  - address: 2:5030/1
    tosser: {}
  - address: 2:5030/731
    password: secret
    mailer: {}
mailer:
  port: 24555
  api_port: 8080
  api_token: "tok"
  api_listen: 10.0.0.5
`

func TestParseNodeYAML(t *testing.T) {
	ni, err := parseNodeYAML([]byte(nodeYAML), "/etc/monode/node.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := NodeInfo{Address: "2:5030/165", Uplink: "2:5030/731", Links: []string{"2:5030/1", "2:5030/731"},
		Inbound: "/etc/monode/data/inbound", Port: 24555, APIPort: 8080, APIHost: "10.0.0.5", APIToken: "tok"}
	if !reflect.DeepEqual(ni, want) {
		t.Fatalf("got  %+v\nwant %+v", ni, want)
	}
	// mailer перекрывает paths, api_listen 0.0.0.0 -> localhost, порт по умолчанию
	y := strings.Replace(nodeYAML, "  port: 24555\n", "  secure_inbound: /in\n", 1)
	y = strings.Replace(y, "10.0.0.5", "0.0.0.0", 1)
	ni, _ = parseNodeYAML([]byte(y), "/etc/monode/node.yaml")
	if ni.Inbound != "/in" || ni.APIHost != "127.0.0.1" || ni.Port != 24554 {
		t.Fatalf("%+v", ni)
	}
	// плоский config.yaml momail
	flat := "address: 2:5030/165\napi_port: 9090\napi_token: t2\nsecure_inbound: /flat/in\nlinks:\n  - address: 2:5030/731\n"
	ni, err = parseNodeYAML([]byte(flat), "/etc/momail/config.yaml")
	if err != nil || ni.Address != "2:5030/165" || ni.APIPort != 9090 || ni.APIToken != "t2" || ni.Inbound != "/flat/in" || ni.Uplink != "2:5030/731" {
		t.Fatalf("flat: %+v %v", ni, err)
	}
}

// ---------- API momail ----------

// fakeMomail отвечает так же, как api/server.go momail (writeOK/writeError, Bearer).
type fakeMomail struct {
	mu      sync.Mutex
	token   string
	status  string
	control []map[string]any
}

func (f *fakeMomail) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":"unauthorized"}`)
		return
	}
	switch r.URL.Path {
	case "/api/status":
		io.WriteString(w, f.status)
	case "/api/control":
		var req map[string]any
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid request body"}`)
			return
		}
		f.control = append(f.control, req)
		if req["action"] == "boom" {
			w.WriteHeader(http.StatusConflict)
			io.WriteString(w, `{"error":"nope"}`)
			return
		}
		io.WriteString(w, `{"status":"ok","message":"done"}`)
	}
}

// Ответ в формате monitor.AppStatus momail: end_time идёт после state, первая
// "Finished" может быть с ошибкой - LastOK её пропускает.
const statusJSON = `{"address":"2:5030/165","version":"0.8.4-alpha","uptime":"30:05:00",
"started_at":"2026-12-08T10:00:00Z","sessions":{"x":{"id":"x","remote":"2:5030/731","state":"Sending"}},
"recent_sessions":[
 {"id":"a","remote":"2:5030/9","direction":"OUT","state":"Error","end_time":"2026-12-09T17:30:00Z","error":"refused"},
 {"id":"b","remote":"2:5030/731","direction":"OUT","state":"Finished","end_time":"2026-12-09T17:20:00Z","error":"timeout"},
 {"id":"c","remote":"2:5030/731","direction":"IN","state":"Finished","end_time":"2026-12-09T17:06:03Z"}],
"next_scan_in":42,"muted":true,"outbound_queue":[{"address":"2:5030/731"},{"address":"2:5030/1"}],
"nodes":{},"tosser":{},"jobs":{}}`

func startFake(t *testing.T, token string) (*fakeMomail, string) {
	f := &fakeMomail{token: token, status: statusJSON}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	dir := t.TempDir()
	p := filepath.Join(dir, "node.yaml")
	writeNode(t, p, port, token)
	return f, p
}

func writeNode(t *testing.T, p, port, token string) {
	y := "node:\n  addresses: [2:5030/165]\nmailer:\n  api_port: " + port + "\n  api_token: " + token + "\n"
	if err := os.WriteFile(p, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMomailStatusAndControl(t *testing.T) {
	f, p := startFake(t, "s3cret")
	m := NewMomail(p)
	m.poll(context.Background())
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	if !st.Muted || st.NextScanIn != 42 || len(st.Sessions) != 1 || len(st.OutboundQueue) != 2 {
		t.Fatalf("%+v", st)
	}
	last, ok := st.LastOK()
	if !ok || !last.Equal(time.Date(2026, 12, 9, 17, 6, 3, 0, time.UTC)) {
		t.Fatalf("LastOK = %v %v", last, ok)
	}
	if _, err := m.Control(context.Background(), map[string]any{"action": "queue_poll", "address": "2:5030/731", "flavor": "normal"}); err != nil {
		t.Fatal(err)
	}
	if got := f.control[0]; got["action"] != "queue_poll" || got["address"] != "2:5030/731" || got["flavor"] != "normal" {
		t.Fatalf("control body %v", got)
	}
	if _, err := m.Control(context.Background(), map[string]any{"action": "boom"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("error not passed through: %v", err)
	}
}

func TestMomailTokenReload(t *testing.T) {
	f, p := startFake(t, "old")
	m := NewMomail(p)
	m.poll(context.Background())
	if st, _ := m.Status(); st == nil {
		t.Fatal("no status")
	}
	f.mu.Lock()
	f.token = "new" // токен сменился (restore, правка node.yaml)
	f.mu.Unlock()
	m.poll(context.Background())
	if _, err := m.Status(); err == nil || !strings.HasPrefix(err.Error(), "401") || shortErr(err, "") != "API token?" {
		t.Fatalf("expected 401, got %v", err)
	}
	ni, _ := m.Node()
	writeNode(t, p, strconv.Itoa(ni.APIPort), "new")
	os.Chtimes(p, time.Now().Add(time.Second), time.Now().Add(time.Second))
	m.poll(context.Background())
	if st, err := m.Status(); st == nil {
		t.Fatalf("token not reloaded: %v", err)
	}
}

func TestMomailErrors(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "node.yaml")
	os.WriteFile(p, []byte("node:\n  addresses: [1:2/3]\n"), 0o600)
	m := NewMomail(p)
	_, err := m.Control(context.Background(), map[string]any{"action": "mute"})
	if shortErr(err, "") != "no api" {
		t.Fatalf("no api_port: %v", err)
	}
	// порт, на котором никто не слушает
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	writeNode(t, p, strconv.Itoa(port), "x")
	os.Chtimes(p, time.Now().Add(time.Second), time.Now().Add(time.Second))
	_, err = m.Control(context.Background(), map[string]any{"action": "mute"})
	if shortErr(err, "") != "API down" {
		t.Fatalf("refused: %v", err)
	}
	// завис: принимает соединение и молчит - не дольше таймаута клиента
	hang, _ := net.Listen("tcp", "127.0.0.1:0")
	defer hang.Close()
	go func() {
		for {
			c, err := hang.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	writeNode(t, p, strconv.Itoa(hang.Addr().(*net.TCPAddr).Port), "x")
	os.Chtimes(p, time.Now().Add(2*time.Second), time.Now().Add(2*time.Second))
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err = m.Control(ctx, map[string]any{"action": "mute"})
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("hang: %v after %v", err, time.Since(start))
	}
}

// ---------- системные данные ----------

func TestParseConnmanSSID(t *testing.T) {
	out := "*AO Wired                ethernet_00_cable\n" +
		"*A  Old Net              wifi_0011_4f6c64_managed_psk\n" +
		"*AR My Home Net          wifi_0011_4d79_managed_psk\n" +
		"    Neighbour            wifi_0011_4e65_managed_psk\n"
	if got := parseConnmanSSID([]byte(out)); got != "My Home Net" {
		t.Fatalf("got %q", got)
	}
	if got := parseConnmanSSID([]byte("*AO Wired   ethernet_x_cable\n")); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestParseWirelessLevel(t *testing.T) {
	data := "Inter-| sta-|   Quality        |   Discarded packets               | Missed | WE\n" +
		" face | tus | link level noise |  nwid  crypt   frag  retry   misc | beacon | 22\n" +
		"wlan0: 0000   54.  -56.  -256        0      0      0      0      0        0\n"
	if got := parseWirelessLevel([]byte(data)); got != -56 {
		t.Fatalf("got %d", got)
	}
}

func TestCountRegular(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.pkt"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, ".hidden"), nil, 0o644)
	os.Mkdir(filepath.Join(dir, "unprotected"), 0o755)
	if n := countRegular(dir); n != 1 {
		t.Fatalf("got %d", n)
	}
	if n := countRegular(filepath.Join(dir, "none")); n != -1 {
		t.Fatalf("got %d", n)
	}
}

// ---------- задания ----------

func TestJobs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "log")
	j := &Jobs{LogDir: dir}
	if msg := j.Start("go", "a.log", "sh", "-c", "echo out; echo err >&2; sleep 0.3"); msg != "go" {
		t.Fatalf("start: %q", msg)
	}
	if msg := j.Start("go", "b.log", "true"); msg != "busy" {
		t.Fatalf("second job: %q", msg)
	}
	deadline := time.Now().Add(3 * time.Second)
	for j.Busy() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if j.Busy() {
		t.Fatal("job not reaped")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.log")); string(b) != "out\nerr\n" {
		t.Fatalf("log %q", b)
	}
	if msg := j.Start("go", "c.log", "no-such-binary-xyz"); msg != "start fail" {
		t.Fatalf("missing binary: %q", msg)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "c.log")); !strings.Contains(string(b), "no-such-binary-xyz") {
		t.Fatalf("reason not logged: %q", b)
	}
	// LOG_DIR недоступен: задание всё равно идёт
	nolog := &Jobs{LogDir: "/proc/fidomon-no-such-dir"}
	if msg := nolog.Start("go", "x.log", "true"); msg != "no log dir!" {
		t.Fatalf("no log dir: %q", msg)
	}
}

// ---------- UI ----------

type fakeEnv struct {
	mu      sync.Mutex
	status  *MailerStatus
	node    NodeInfo
	sys     SysSnapshot
	control []map[string]any
	ctlErr  error
	jobs    []string
	power   []string
	kicks   int
}

func (e *fakeEnv) Status() (*MailerStatus, error) { return e.status, nil }
func (e *fakeEnv) Node() (NodeInfo, error)        { return e.node, nil }
func (e *fakeEnv) Sys() SysSnapshot               { return e.sys }
func (e *fakeEnv) Proc() ProcInfo {
	return ProcInfo{Uptime: 90061, Load: "0.42", MemUsed: 300, MemTotal: 960, DiskFree: 2048}
}
func (e *fakeEnv) Control(_ context.Context, req map[string]any) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.control = append(e.control, req)
	return "ok", e.ctlErr
}
func (e *fakeEnv) StartJob(started, _ string, argv ...string) string {
	e.jobs = append(e.jobs, strings.Join(argv, " "))
	return started
}
func (e *fakeEnv) Power(a string) { e.power = append(e.power, a) }
func (e *fakeEnv) Kick()          { e.kicks++ }

// row - текстовая строка cy кадра совпадает с s (дополненной пробелами)?
func row(c *Canvas, cy int, s string, inv bool) bool {
	var want Canvas // s (inv - инверсно), остаток строки - пустой
	want.Text(0, cy, s+strings.Repeat(" ", Cols-len(s)), false)
	want.Text(0, cy, s, inv)
	for y := cy * 8; y < cy*8+8; y++ {
		for x := 0; x < Cols*6; x++ {
			if c[y][x] != want[y][x] {
				return false
			}
		}
	}
	return true
}

func newTestUI() (*UI, *fakeEnv, time.Time) {
	env := &fakeEnv{
		status: &MailerStatus{StartedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), NextScanIn: 42,
			RecentSessions: []Session{{State: "Finished", EndTime: time.Date(2026, 12, 9, 17, 6, 0, 0, time.UTC)}}},
		node: NodeInfo{Address: "2:5030/165", Uplink: "2:5030/731", Port: 24554,
			Links: []string{"2:5030/731", "2:5030/1"}},
		sys: SysSnapshot{Mailer: true, BBS: true, WlanIP: "10.0.0.50", SSID: "Home", ZT: "1.2.3.4", Signal: -56, Inbound: 3},
	}
	now := time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC)
	return NewUI(env, "", "", 0, now), env, now
}

func TestUIScreens(t *testing.T) {
	time.Local = time.UTC
	u, env, now := newTestUI()
	var c Canvas
	u.Render(&c, now)
	for i, r := range []string{"2:5030/165", "up 05:30", "BBS up", "IN 3", "MAIL up", "scan 42s"} {
		if !row(&c, i, r, false) {
			t.Errorf("node row %d != %q\n%s", i, r, c.String())
		}
	}
	env.status.Muted = true
	u.Render(&c, now)
	if !row(&c, 5, "MUTED", true) {
		t.Errorf("muted not inverted\n%s", c.String())
	}
	u.HandleKey(BtnRight, now)
	u.Render(&c, now)
	for i, r := range []string{"-- LINK --", "mom idle", "last 17:06", "", "port 24554"} {
		if r == "" {
			continue // строка 3 - бегущая "up 2:5030/731"
		}
		if !row(&c, i, r, false) {
			t.Errorf("link row %d != %q\n%s", i, r, c.String())
		}
	}
	if !u.fast {
		t.Error("uplink marquee should request fast frames")
	}
	u.HandleKey(BtnRight, now)
	u.Render(&c, now)
	for i, r := range []string{"-- SYS --", "up 1d 1h", "ld 0.42", "m 300/960", "d 2.0G"} {
		if !row(&c, i, r, false) {
			t.Errorf("sys row %d != %q\n%s", i, r, c.String())
		}
	}
	if u.fast {
		t.Error("sys screen has nothing to scroll")
	}
	u.HandleKey(BtnRight, now)
	u.Render(&c, now)
	for i, r := range []string{"-- NET --", "10.0.0.50", "Home", "zt 1.2.3.4", "sig -56dBm"} {
		if !row(&c, i, r, false) {
			t.Errorf("net row %d != %q\n%s", i, r, c.String())
		}
	}
	u.HandleKey(BtnRight, now)
	if u.screen != 0 {
		t.Errorf("wrap: screen %d", u.screen)
	}
	env.status = nil
	env.sys.Mailer = false
	u.Render(&c, now)
	if !row(&c, 5, "api --", false) || !row(&c, 4, "MAIL off", false) {
		t.Errorf("api down\n%s", c.String())
	}
}

func TestUIMenuActions(t *testing.T) {
	u, env, now := newTestUI()
	var c Canvas
	u.HandleKey(BtnCenter, now) // меню
	if !u.menu || env.kicks != 1 {
		t.Fatal("menu not opened")
	}
	u.Render(&c, now)
	if !row(&c, 0, "== MENU ==", false) || !row(&c, 1, "Poll now  ", true) || !row(&c, 2, "Mute", false) {
		t.Fatalf("menu\n%s", c.String())
	}
	u.HandleKey(BtnCenter, now) // Poll now -> подменю links
	u.Render(&c, now)
	if !row(&c, 0, "== POLL ==", false) || !row(&c, 1, "2:5030/731", true) || !row(&c, 2, "2:5030/1", false) || !row(&c, 3, "Back", false) {
		t.Fatalf("poll submenu\n%s", c.String())
	}
	u.HandleKey(BtnCenter, now) // первый link -> queue_poll через API
	if !u.waiting {
		t.Fatal("not waiting for API")
	}
	u.Result(<-u.Results())
	if got := env.control[0]; got["action"] != "queue_poll" || got["address"] != "2:5030/731" || got["flavor"] != "normal" {
		t.Fatalf("poll request %v", got)
	}
	if msg, _ := u.toastNow(now); msg != "poll queued" {
		t.Fatalf("toast %q", msg)
	}
	u.HandleKey(BtnDown, now) // закрывает тост, не двигает меню
	if u.psel != 0 || u.poll == nil {
		t.Fatal("key during toast moved selection")
	}
	u.HandleKey(BtnDown, now) // второй link
	u.HandleKey(BtnCenter, now)
	u.Result(<-u.Results())
	if got := env.control[1]; got["address"] != "2:5030/1" {
		t.Fatalf("poll 2nd link %v", got)
	}
	u.toasts = nil
	u.HandleKey(BtnDown, now) // Back -> обратно в меню
	u.HandleKey(BtnCenter, now)
	if u.poll != nil || !u.menu || u.sel != 0 {
		t.Fatal("Back must return to menu")
	}
	env.control = env.control[:1]
	env.status.Muted = true
	u.HandleKey(BtnDown, now)
	u.Render(&c, now)
	if !row(&c, 2, "Unmute    ", true) {
		t.Fatalf("unmute label\n%s", c.String())
	}
	u.HandleKey(BtnCenter, now)
	u.Result(<-u.Results())
	if env.control[1]["action"] != "unmute" {
		t.Fatalf("got %v", env.control[1])
	}
	u.toasts = nil
	// Restore: B отменяет, A запускает
	for u.sel < 5 {
		u.HandleKey(BtnDown, now)
	}
	u.HandleKey(BtnCenter, now)
	u.Render(&c, now)
	if !row(&c, 1, "Restore?", false) {
		t.Fatalf("confirm\n%s", c.String())
	}
	u.HandleKey(BtnB, now)
	if len(env.jobs) != 0 || !u.menu {
		t.Fatal("B must cancel and stay in menu")
	}
	u.HandleKey(BtnCenter, now)
	u.HandleKey(BtnA, now)
	if len(env.jobs) != 1 || env.jobs[0] != "fido-restore -R" {
		t.Fatalf("jobs %v", env.jobs)
	}
	u.toasts = nil
	// Services: два тоста
	u.HandleKey(BtnDown, now)
	u.HandleKey(BtnCenter, now)
	if len(u.toasts) != 2 || u.toasts[0] != "avocado up" || u.toasts[1] != "momail up" {
		t.Fatalf("services %v", u.toasts)
	}
	u.toasts = nil
	// прокрутка до конца: Exit, ниже некуда
	for i := 0; i < 20; i++ {
		u.HandleKey(BtnDown, now)
	}
	if menuItems[u.sel] != mExit || u.top != len(menuItems)-5 {
		t.Fatalf("sel %d top %d", u.sel, u.top)
	}
	u.HandleKey(BtnUp, now)
	u.HandleKey(BtnUp, now) // Reboot
	u.HandleKey(BtnCenter, now)
	u.HandleKey(BtnA, now)
	if len(env.power) != 1 || env.power[0] != "reboot" {
		t.Fatalf("power %v", env.power)
	}
	u.toasts = nil
	u.HandleKey(BtnB, now)
	if u.menu {
		t.Fatal("B must close menu")
	}
}

func TestUIControlError(t *testing.T) {
	u, env, now := newTestUI()
	env.ctlErr = errNoAPI
	u.HandleKey(BtnCenter, now)
	u.HandleKey(BtnDown, now)
	u.HandleKey(BtnDown, now) // Rescan
	u.HandleKey(BtnCenter, now)
	u.HandleKey(BtnCenter, now) // пока ждём ответа - нажатия игнорируются
	u.Result(<-u.Results())
	if len(env.control) != 1 || env.control[0]["action"] != "force_scan" {
		t.Fatalf("control %v", env.control)
	}
	if msg, _ := u.toastNow(now); msg != "no api" {
		t.Fatalf("toast %q", msg)
	}
}

func TestUIIdle(t *testing.T) {
	u, env, now := newTestUI()
	var c Canvas
	u.Render(&c, now.Add(idleClock+time.Second)) // часы
	if row(&c, 0, "2:5030/165", false) {
		t.Fatal("clock expected")
	}
	off := now.Add(idleOff + time.Second)
	u.Render(&c, off)
	if c != (Canvas{}) {
		t.Fatal("panel must be blank while sleeping")
	}
	u.HandleKey(BtnRight, off) // только будит
	if u.screen != 0 || env.kicks == 0 {
		t.Fatalf("wake: screen %d kicks %d", u.screen, env.kicks)
	}
	u.Render(&c, off)
	if !row(&c, 0, "2:5030/165", false) {
		t.Fatalf("after wake\n%s", c.String())
	}
	u.HandleKey(BtnRight, off)
	if u.screen != 1 {
		t.Fatal("second key must act")
	}
}

func TestFormat(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	time.Local = time.UTC
	for _, tc := range []struct{ got, want string }{
		{shortUptime(5*time.Hour + 23*time.Minute), "05:23"},
		{shortUptime(3*24*time.Hour + 4*time.Hour), "3d 04h"},
		{lastSeen(now.Add(-time.Hour), now), "11:00"},
		{lastSeen(now.Add(-50*time.Hour), now), "2d"},
		{humanDuration(5*3600 + 3*60), "5h 03m"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q want %q", tc.got, tc.want)
		}
	}
	for _, tc := range [][3]int{{0, 40, 0}, {300, 40, 20}, {600, 40, 40}, {900, 40, 20}, {1200, 40, 0}} {
		if got := triangleWave(int64(tc[0]), tc[1], 600); got != tc[2] {
			t.Errorf("triangle(%d) = %d want %d", tc[0], got, tc[2])
		}
	}
}

func TestMarquee(t *testing.T) {
	var a, b Canvas
	a.Marquee(0, 0, Cols, "short", false, 0)
	b.Text(0, 0, "short     ", false)
	if a != b {
		t.Fatal("short text must not scroll")
	}
	long := "a very long ssid name"
	a.Clear()
	b.Clear()
	a.Marquee(0, 0, Cols, long, false, 0)
	b.Marquee(0, 0, Cols, long, false, 500) // 6 px за полсекунды - ровно один символ
	var c Canvas
	c.Text(0, 0, long[1:], false)
	for y := 0; y < 8; y++ {
		for x := 0; x < 54; x++ {
			if b[y][x] != c[y][x] {
				t.Fatalf("marquee shifted wrong at %d,%d", x, y)
			}
		}
	}
}

func TestUIPollLinks(t *testing.T) {
	u, env, now := newTestUI()
	// UPLINK_ADDR первым, без повторов; B закрывает подменю
	u.uplinkAddr = "2:5030/1"
	if got := u.pollLinks(); !reflect.DeepEqual(got, []string{"2:5030/1", "2:5030/731"}) {
		t.Fatalf("links %v", got)
	}
	u.HandleKey(BtnCenter, now)
	u.HandleKey(BtnCenter, now)
	u.HandleKey(BtnB, now)
	if u.poll != nil || !u.menu {
		t.Fatal("B must close submenu")
	}
	// длинный адрес выбранного пункта бежит
	u.uplinkAddr, env.node.Links = "", []string{"2:5030/731.12345"}
	u.HandleKey(BtnCenter, now)
	var c Canvas
	u.Render(&c, now)
	if !u.fast {
		t.Error("long address should scroll")
	}
	// нет links
	u.poll, env.node.Links = nil, nil
	u.HandleKey(BtnCenter, now)
	if u.poll != nil || len(u.toasts) != 1 || u.toasts[0] != "no links" {
		t.Fatalf("no links: %v %v", u.poll, u.toasts)
	}
}
