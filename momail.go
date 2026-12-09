package main

// Клиент HTTP API momail: /api/status (фоновый опрос) и /api/control.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// Поля из monitor.AppStatus / monitor.SessionInfo momail.
type Session struct {
	Remote    string    `json:"remote"`
	Direction string    `json:"direction"`
	State     string    `json:"state"` // Handshake, Receiving, Sending, Finished, Error, Busy
	EndTime   time.Time `json:"end_time"`
	Error     string    `json:"error"`
}

type MailerStatus struct {
	Address        string             `json:"address"`
	Version        string             `json:"version"`
	StartedAt      time.Time          `json:"started_at"`
	Sessions       map[string]Session `json:"sessions"`        // идущие сейчас
	RecentSessions []Session          `json:"recent_sessions"` // новые первыми
	NextScanIn     int                `json:"next_scan_in"`
	Muted          bool               `json:"muted"`
	OutboundQueue  []json.RawMessage  `json:"outbound_queue"`
}

// LastOK - конец последней успешной сессии (Finished без ошибки).
func (s *MailerStatus) LastOK() (time.Time, bool) {
	for _, r := range s.RecentSessions {
		if r.State == "Finished" && r.Error == "" && !r.EndTime.IsZero() {
			return r.EndTime, true
		}
	}
	return time.Time{}, false
}

// Momail - клиент API. Параметры (порт, токен) берутся из node.yaml и
// перечитываются, когда файл меняется (Reload cfg, restore, смена токена).
type Momail struct {
	nodeCfg string
	client  *http.Client

	mu      sync.Mutex
	node    NodeInfo
	nodeErr error
	mtime   time.Time
	status  *MailerStatus // nil - нет ответа
	err     error
	kick    chan struct{}
}

func NewMomail(nodeCfg string) *Momail {
	m := &Momail{
		nodeCfg: nodeCfg,
		client:  &http.Client{Timeout: 2 * time.Second},
		kick:    make(chan struct{}, 1),
	}
	m.refreshNode()
	return m
}

// refreshNode перечитывает node.yaml, если он изменился.
func (m *Momail) refreshNode() NodeInfo {
	st, err := os.Stat(m.nodeCfg)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.nodeErr = err
		return m.node
	}
	if !st.ModTime().Equal(m.mtime) {
		ni, err := loadNodeYAML(m.nodeCfg)
		m.nodeErr = err
		if err == nil {
			m.node, m.mtime = ni, st.ModTime()
		}
	}
	return m.node
}

func (m *Momail) Node() (NodeInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.node, m.nodeErr
}

var errNoAPI = errors.New("no api_port in node.yaml")

func (m *Momail) do(ctx context.Context, method, path string, body any, out any) error {
	ni := m.refreshNode()
	if ni.APIPort == 0 {
		return errNoAPI
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	url := "http://" + net.JoinHostPort(ni.APIHost, strconv.Itoa(ni.APIPort)) + path
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ni.APIToken != "" {
		req.Header.Set("Authorization", "Bearer "+ni.APIToken)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return fmt.Errorf("%s: %s", resp.Status, e.Error)
		}
		return errors.New(resp.Status)
	}
	return json.Unmarshal(data, out)
}

// Status - последний полученный статус (nil, если API не отвечает).
func (m *Momail) Status() (*MailerStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status, m.err
}

func (m *Momail) poll(ctx context.Context) {
	var st MailerStatus
	err := m.do(ctx, http.MethodGet, "/api/status", nil, &st)
	m.mu.Lock()
	if err != nil {
		m.status, m.err = nil, err
	} else {
		m.status, m.err = &st, nil
	}
	m.mu.Unlock()
}

// Run опрашивает /api/status раз в interval (и сразу после Kick), пока
// active() истинно. Отдельная горутина: зависший momail не тормозит экран.
func (m *Momail) Run(ctx context.Context, interval time.Duration, active func() bool) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if active() {
			m.poll(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.kick:
		}
	}
}

// Kick - обновить статус вне очереди.
func (m *Momail) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Control - действие /api/control (mute, unmute, force_scan, reload_config,
// queue_poll). Возвращает message из ответа momail.
func (m *Momail) Control(ctx context.Context, req map[string]any) (string, error) {
	var resp struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := m.do(ctx, http.MethodPost, "/api/control", req, &resp); err != nil {
		return "", err
	}
	if resp.Status != "ok" {
		return "", fmt.Errorf("status %q", resp.Status)
	}
	m.Kick()
	return resp.Message, nil
}
