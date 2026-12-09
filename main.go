// fidomon — статусное табло FidoNet-узла monode (momail + avocado) на
// SparkFun OLED Block (Intel Edison): экран 64x48 fbtft/ssd1306, джойстик gpio-keys.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

// version задаётся при сборке релиза: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func logf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

// realEnv - Env для UI поверх настоящего momail, systemd и /proc.
type realEnv struct {
	momail *Momail
	sys    *SysPoller
	jobs   *Jobs
}

func (e *realEnv) Status() (*MailerStatus, error) { return e.momail.Status() }
func (e *realEnv) Node() (NodeInfo, error)        { return e.momail.Node() }
func (e *realEnv) Sys() SysSnapshot               { return e.sys.Get() }
func (e *realEnv) Kick()                          { e.momail.Kick(); e.sys.Kick() }
func (e *realEnv) Control(ctx context.Context, req map[string]any) (string, error) {
	return e.momail.Control(ctx, req)
}
func (e *realEnv) StartJob(started, logName string, argv ...string) string {
	return e.jobs.Start(started, logName, argv...)
}
func (e *realEnv) Power(action string) {
	go func() {
		time.Sleep(toastTime) // дать показать "rebooting"
		if err := exec.Command("systemctl", action).Run(); err != nil {
			logf("systemctl %s: %v", action, err)
		}
	}()
}
func (e *realEnv) Proc() ProcInfo {
	used, total := memMB()
	return ProcInfo{Uptime: uptimeSeconds(), Load: loadAvg(), MemUsed: used, MemTotal: total, DiskFree: diskFreeMB("/")}
}

func main() { os.Exit(run()) }

func run() int {
	cfgPath := flag.String("c", "/etc/fidomon/fidomon.cfg", "config `file`")
	testMode := flag.Bool("t", false, "test mode: draw in the terminal, keys: arrows, Enter, a, b, q")
	startScreen := flag.Int("s", 0, "start `screen` 0-3")
	fbDev := flag.String("f", "/dev/fb0", "framebuffer `device`")
	inDev := flag.String("i", "/dev/input/event0", "joystick `device`")
	nodeAddr := flag.String("a", "", "node `address` (overrides config and node.yaml)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("fidomon " + version)
		return 0
	}
	if flag.NArg() > 0 {
		flag.Usage()
		return 2
	}
	cfgExplicit := false
	flag.Visit(func(f *flag.Flag) { cfgExplicit = cfgExplicit || f.Name == "c" })

	cfg := defaultConfig()
	if err := loadConfig(*cfgPath, &cfg, os.Stderr); err != nil {
		if cfgExplicit { // явно указанный -c обязан читаться
			logf("fidomon: %v", err)
			return 1
		}
		logf("warn: %v (using node.yaml and defaults)", err)
	}
	if *nodeAddr != "" {
		cfg.NodeAddr = *nodeAddr
	}

	momail := NewMomail(cfg.NodeCfg)
	if _, err := momail.Node(); err != nil {
		logf("warn: %v", err)
	}

	var disp Display
	keys := make(chan uint16, 16)
	if *testMode {
		disp = TermDisplay{os.Stdout}
		restore, _ := rawTerminal(0)
		defer restore()
		go readTerminal(os.Stdin, keys)
	} else {
		fb, err := OpenFB(*fbDev)
		if err != nil {
			logf("fidomon: %v", err)
			return 1
		}
		disp = fb
		if in, err := os.Open(*inDev); err != nil {
			logf("warn: %v", err)
		} else {
			defer in.Close()
			go readJoystick(in, keys)
		}
	}
	var canvas Canvas
	defer func() { canvas.Clear(); disp.Flush(&canvas); disp.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var awake atomic.Bool // фоновые опросы - только пока экран не спит
	awake.Store(true)
	sys := NewSysPoller(func() string { ni, _ := momail.Node(); return ni.Inbound })
	go momail.Run(ctx, 3*time.Second, awake.Load)
	go sys.Run(ctx, 2*time.Second, awake.Load)

	env := &realEnv{momail: momail, sys: sys, jobs: &Jobs{LogDir: cfg.LogDir}}
	ui := NewUI(env, cfg.NodeAddr, cfg.UplinkAddr, *startScreen, time.Now())

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	timer := time.NewTimer(0)
	for {
		now := time.Now()
		awake.Store(!ui.Idle(now))
		ui.Render(&canvas, now)
		if err := disp.Flush(&canvas); err != nil {
			logf("fidomon: %v", err)
			return 1
		}
		timer.Reset(ui.FrameInterval(now))
		select {
		case k := <-keys:
			if k == keyQuit {
				return 0
			}
			ui.HandleKey(k, time.Now())
		case msg := <-ui.Results():
			ui.Result(msg)
		case <-sigs:
			return 0
		case <-timer.C:
		}
	}
}
