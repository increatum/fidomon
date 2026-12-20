package main

// Конфигурация: /etc/fidomon/fidomon.cfg (KEY=VALUE) поверх того, что
// известно из node.yaml узла monode (адрес, аплинк, inbound, API momail).

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	NodeCfg    string // node.yaml (MONODE_CFG)
	NodeAddr   string // NODE_ADDR, иначе node.addresses[0]
	UplinkAddr string // UPLINK_ADDR, иначе первый link с блоком mailer
	LogDir     string // LOG_DIR: логи backup/restore
}

func defaultConfig() Config {
	return Config{NodeCfg: "/etc/monode/node.yaml", LogDir: "/srv/log"}
}

// loadConfig читает fidomon.cfg; предупреждения - в warn.
func loadConfig(path string, cfg *Config, warn io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text()) // и \r у CRLF-конфигов
		if line == "" || line[0] == '#' {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			fmt.Fprintf(warn, "warn: %s:%d: no '=' in %q\n", path, n, line)
			continue
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		switch key {
		case "MONODE_CFG":
			cfg.NodeCfg = val
		case "NODE_ADDR":
			cfg.NodeAddr = val
		case "UPLINK_ADDR":
			cfg.UplinkAddr = val
		case "LOG_DIR":
			cfg.LogDir = val
		case "BACKEND":
			if val != "monode" {
				fmt.Fprintf(warn, "warn: %s:%d: BACKEND=%s: only monode is supported, ignored\n", path, n, val)
			}
		case "BINKD_CFG", "LINK_LOG": // от версии на C с бэкендом binkd
			fmt.Fprintf(warn, "warn: %s:%d: %s ignored (binkd support removed)\n", path, n, key)
		default:
			fmt.Fprintf(warn, "warn: %s:%d: unknown key %s\n", path, n, key)
		}
	}
	return sc.Err()
}

// NodeInfo - то, что fidomon берёт из node.yaml.
type NodeInfo struct {
	Address  string   // первый адрес узла
	Uplink   string   // первый link, известный мейлеру
	Links    []string // все links[].address по порядку (без повторов)
	Inbound  string   // secure_inbound (абсолютный путь)
	Port     int      // BinkP-порт momail
	APIPort  int      // 0 - API выключен
	APIHost  string
	APIToken string
}

// node.yaml: секции node/paths/links/mailer (общий конфиг monode). Старый
// плоский config.yaml momail (ключи на верхнем уровне) тоже понимаем.
type nodeFile struct {
	Node *struct {
		Addresses []string `yaml:"addresses"`
	} `yaml:"node"`
	Paths struct {
		SecureInbound string `yaml:"secure_inbound"`
	} `yaml:"paths"`
	Links []struct {
		Address string     `yaml:"address"`
		Mailer  *yaml.Node `yaml:"mailer"`
	} `yaml:"links"`
	Mailer        mailerSection    `yaml:"mailer"`
	mailerSection `yaml:",inline"` // плоский config.yaml momail
	Address       string           `yaml:"address"`
}

type mailerSection struct {
	SecureInbound string `yaml:"secure_inbound"`
	Port          int    `yaml:"port"`
	APIPort       int    `yaml:"api_port"`
	APIListen     string `yaml:"api_listen"`
	APIToken      string `yaml:"api_token"`
}

func parseNodeYAML(data []byte, path string) (NodeInfo, error) {
	var nf nodeFile
	if err := yaml.Unmarshal(data, &nf); err != nil {
		return NodeInfo{}, fmt.Errorf("%s: %w", path, err)
	}
	m := nf.Mailer
	var ni NodeInfo
	if nf.Node != nil { // node.yaml: mailer перекрывает paths (как в momail)
		if len(nf.Node.Addresses) > 0 {
			ni.Address = nf.Node.Addresses[0]
		}
		ni.Inbound = nf.Paths.SecureInbound
		for _, l := range nf.Links {
			if l.Mailer != nil && l.Address != "" {
				ni.Uplink = l.Address
				break
			}
		}
	} else { // плоский config.yaml
		m = nf.mailerSection
		ni.Address = nf.Address
		if len(nf.Links) > 0 {
			ni.Uplink = nf.Links[0].Address
		}
	}
	if m.SecureInbound != "" {
		ni.Inbound = m.SecureInbound
	}
	if ni.Inbound != "" && !filepath.IsAbs(ni.Inbound) { // относительно файла, как в momail
		if abs, err := filepath.Abs(path); err == nil {
			ni.Inbound = filepath.Join(filepath.Dir(abs), ni.Inbound)
		}
	}
	seen := map[string]bool{}
	for _, l := range nf.Links {
		if l.Address != "" && !seen[l.Address] {
			seen[l.Address] = true
			ni.Links = append(ni.Links, l.Address)
		}
	}
	ni.Port = m.Port
	if ni.Port == 0 {
		ni.Port = 24554
	}
	ni.APIPort, ni.APIToken = m.APIPort, m.APIToken
	ni.APIHost = "127.0.0.1" // по умолчанию API слушает все интерфейсы или localhost
	switch m.APIListen {
	case "", "0.0.0.0", "::", "[::]", "localhost":
	default:
		ni.APIHost = m.APIListen
	}
	return ni, nil
}

func loadNodeYAML(path string) (NodeInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return NodeInfo{}, err
	}
	return parseNodeYAML(data, path)
}
