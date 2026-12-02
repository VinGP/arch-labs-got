package config

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
)

type Facade struct {
	HTTPAddr     string        `env:"HTTP_ADDR" env-default:"127.0.0.1:8888"`
	MetricsAddr  string        `env:"METRICS_ADDR" env-default:"127.0.0.1:9401"`
	AdminAddr    string        `env:"ADMIN_ADDR" env-default:"127.0.0.1:9402"`
	Shards       string        `env:"SHARDS" env-default:"one=127.0.0.1:9091,two=127.0.0.1:9092,three=127.0.0.1:9093"`
	ActiveShards string        `env:"ACTIVE_SHARDS" env-default:"one,two"`
	TopologyPath string        `env:"TOPOLOGY_PATH" env-default:"data/topology.json"`
	PollTimeout  time.Duration `env:"POLL_TIMEOUT" env-default:"25s"`
	SecureCookie bool          `env:"FACADE_SECURE_COOKIE" env-default:"false"`
}
type Controller struct {
	RPCAddr        string        `env:"RPC_ADDR" env-default:"127.0.0.1:9091"`
	MetricsAddr    string        `env:"METRICS_ADDR" env-default:"127.0.0.1:9400"`
	DB             string        `env:"CHAT_DB" env-default:"data/chat.db"`
	Storage        string        `env:"CHAT_STORAGE" env-default:"sqlite"`
	Workers        int           `env:"CONTROLLER_THREADS" env-default:"32"`
	SessionTimeout time.Duration `env:"SESSION_TIMEOUT" env-default:"120s"`
}

func LoadFacade() (Facade, error) {
	var cfg Facade
	if err := cleanenv.ReadEnv(&cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}
func LoadController() (Controller, error) {
	var cfg Controller
	if err := cleanenv.ReadEnv(&cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}
func (c Facade) Validate() error {
	if strings.TrimSpace(c.HTTPAddr) == "" {
		return errors.New("нужен HTTP_ADDR")
	}
	if c.PollTimeout <= 0 || c.PollTimeout > 30*time.Second {
		return errors.New("POLL_TIMEOUT должен быть от 0 до 30 секунд")
	}
	if c.TopologyPath == "" || c.ActiveShards == "" {
		return errors.New("нужны TOPOLOGY_PATH и ACTIVE_SHARDS")
	}
	if _, err := c.Nodes(); err != nil {
		return err
	}
	return addresses(c.HTTPAddr, c.MetricsAddr, c.AdminAddr)
}
func (c Controller) Validate() error {
	if strings.TrimSpace(c.RPCAddr) == "" {
		return errors.New("нужен RPC_ADDR")
	}
	if c.Workers < 1 || c.SessionTimeout < time.Millisecond {
		return errors.New("нужны CONTROLLER_THREADS > 0 и SESSION_TIMEOUT >= 1ms")
	}
	if c.Storage != "memory" && c.Storage != "sqlite" {
		return errors.New("CHAT_STORAGE должен быть memory или sqlite")
	}
	if c.Storage == "sqlite" && strings.TrimSpace(c.DB) == "" {
		return errors.New("нужен CHAT_DB")
	}
	return addresses(c.RPCAddr, c.MetricsAddr)
}
func (c Facade) Nodes() (map[string]string, error) {
	nodes := map[string]string{}
	for _, entry := range strings.Split(c.Shards, ",") {
		id, address, ok := strings.Cut(entry, "=")
		if !ok || id == "" || address == "" || nodes[id] != "" {
			return nil, fmt.Errorf("неверная запись SHARDS: %q", entry)
		}
		if err := addresses(address); err != nil {
			return nil, err
		}
		nodes[id] = address
	}
	for _, id := range strings.Split(c.ActiveShards, ",") {
		if nodes[id] == "" {
			return nil, fmt.Errorf("неизвестный активный шард %q", id)
		}
	}
	return nodes, nil
}
func addresses(values ...string) error {
	for _, address := range values {
		if address == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(address); err != nil {
			return fmt.Errorf("неверный адрес %q: %w", address, err)
		}
	}
	return nil
}
