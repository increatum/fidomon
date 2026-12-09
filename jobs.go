package main

// Фоновые задания (fido-backup / fido-restore). Одновременно - только одно:
// два параллельных backup/restore могут испортить бэкап. Без shell; вывод - в
// $LOG_DIR/<имя>.log. setsid: задание не получает сигналы терминала панели,
// а KillMode=process в unit-файле не даёт systemd убить его при рестарте.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
)

type Jobs struct {
	LogDir string

	mu      sync.Mutex
	running bool
}

func (j *Jobs) Busy() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.running
}

// Start запускает задание; возвращает текст для экрана.
func (j *Jobs) Start(started, logName string, argv ...string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.running {
		return "busy"
	}
	os.MkdirAll(j.LogDir, 0o755)
	logPath := filepath.Join(j.LogDir, logName)
	log, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o644)
	logged := err == nil
	if !logged { // LOG_DIR недоступен - задание всё равно запускаем
		log, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(log, "fidomon: start %s: %v\n", argv[0], err)
		log.Close()
		return "start fail"
	}
	log.Close() // у дочернего процесса своя копия
	j.running = true
	go func() {
		cmd.Wait() // и заодно без зомби
		j.mu.Lock()
		j.running = false
		j.mu.Unlock()
	}()
	if !logged {
		return "no log dir!"
	}
	return started
}
