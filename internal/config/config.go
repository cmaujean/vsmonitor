// Package config loads vsmonitor's settings from a JSON file.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnvToken overrides the token in the config file, for deployments that would
// rather not keep a secret on disk next to the binary.
const EnvToken = "VSMONITOR_DISCORD_TOKEN"

// Config is the full configuration for one monitored server.
type Config struct {
	// DiscordToken is the bot token. May be left empty and supplied via the
	// VSMONITOR_DISCORD_TOKEN environment variable instead.
	DiscordToken string `json:"discord_token"`

	// ChannelID is the Discord channel the status message lives in.
	ChannelID string `json:"channel_id"`

	// Host and Port address the Vintage Story server. Port is the game port
	// from serverconfig.json, which is also the port advertised to the master
	// server. There is no separate query port.
	Host string `json:"host"`
	Port int    `json:"port"`

	// MasterServerURL points at a self-hosted master server. Empty means the
	// public one. The base url from serverconfig.json works as-is.
	MasterServerURL string `json:"master_server_url"`

	// DisplayName overrides the server name shown in the embed. Useful because
	// the real name is only known while the server is advertised.
	DisplayName string `json:"display_name"`

	PollIntervalSeconds  int `json:"poll_interval_seconds"`
	ProbeTimeoutSeconds  int `json:"probe_timeout_seconds"`
	MasterTimeoutSeconds int `json:"master_timeout_seconds"`

	// AlertOnChange posts a separate message whenever the state changes.
	AlertOnChange bool `json:"alert_on_change"`

	// AlertMention is prepended to alerts, e.g. "<@&ROLE_ID>" or "@here".
	AlertMention string `json:"alert_mention"`

	// ServersFile holds the monitored servers, which chat commands add to and
	// remove from, along with each one's status message and last state.
	ServersFile string `json:"servers_file"`

	// LogFile receives log output. Empty means stdout, except under the
	// Windows service manager where there is no console to write to.
	LogFile string `json:"log_file"`
}

// Defaults returns a Config with every optional field populated.
func Defaults() Config {
	return Config{
		Port:                 42420,
		PollIntervalSeconds:  60,
		ProbeTimeoutSeconds:  5,
		MasterTimeoutSeconds: 20,
		AlertOnChange:        true,
		ServersFile:          "servers.json",
	}
}

// Load reads path, applying defaults for anything omitted.
func Load(path string) (Config, error) {
	cfg := Defaults()

	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}

	// Decode over the defaults so absent keys keep their default value.
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("parsing %s: %w", path, err)
	}

	if token := strings.TrimSpace(os.Getenv(EnvToken)); token != "" {
		cfg.DiscordToken = token
	}

	cfg.normalize()
	cfg.anchorPaths(path)

	return cfg, cfg.Validate()
}

// anchorPaths resolves relative file paths against the directory holding the
// config file.
//
// A Windows service starts with its working directory set to the system
// directory, so a bare "state.json" would otherwise be written to
// C:\Windows\System32. Anchoring to the config file keeps a service and a
// console run pointed at the same files.
func (c *Config) anchorPaths(configPath string) {
	base := filepath.Dir(configPath)
	if base == "" {
		return
	}

	for _, p := range []*string{&c.ServersFile, &c.LogFile} {
		if *p == "" || filepath.IsAbs(*p) {
			continue
		}
		*p = filepath.Join(base, *p)
	}
}

// DefaultLogFile is where a service logs when log_file is not configured.
func (c Config) DefaultLogFile(configPath string) string {
	if strings.TrimSpace(c.LogFile) != "" {
		return c.LogFile
	}
	return filepath.Join(filepath.Dir(configPath), "vsmonitor.log")
}

func (c *Config) normalize() {
	c.DiscordToken = strings.TrimSpace(c.DiscordToken)
	c.ChannelID = strings.TrimSpace(c.ChannelID)
	c.Host = strings.TrimSpace(c.Host)
	c.MasterServerURL = strings.TrimSpace(c.MasterServerURL)

	if c.Port == 0 {
		c.Port = Defaults().Port
	}
	if c.PollIntervalSeconds <= 0 {
		c.PollIntervalSeconds = Defaults().PollIntervalSeconds
	}
	if c.ProbeTimeoutSeconds <= 0 {
		c.ProbeTimeoutSeconds = Defaults().ProbeTimeoutSeconds
	}
	if c.MasterTimeoutSeconds <= 0 {
		c.MasterTimeoutSeconds = Defaults().MasterTimeoutSeconds
	}
	if strings.TrimSpace(c.ServersFile) == "" {
		c.ServersFile = Defaults().ServersFile
	}
}

// Validate reports settings that are present but invalid.
//
// Neither host nor channel_id is required: servers are normally added with
// chat commands, and the config only seeds the first one.
func (c Config) Validate() error {
	var problems []string

	if c.Port < 1 || c.Port > 65535 {
		problems = append(problems, "port must be between 1 and 65535")
	}

	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// ValidateForCheck requires the settings needed for a one-shot -check.
func (c Config) ValidateForCheck() error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.Host == "" {
		return errors.New("host is required (pass -host, or set it in the config file)")
	}
	return nil
}

// ValidateForBot requires the settings needed to talk to Discord.
func (c Config) ValidateForBot() error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.DiscordToken == "" {
		return errors.New("discord_token is required (or set " + EnvToken + ")")
	}
	return nil
}

// SeedServer reports the server configured in the config file, if any, so a
// fresh install can start monitoring without a chat command. Returns false
// when the config does not describe a complete server.
func (c Config) SeedServer() (host string, port int, channelID string, ok bool) {
	if c.Host == "" || c.ChannelID == "" {
		return "", 0, "", false
	}
	return c.Host, c.Port, c.ChannelID, true
}

// PollInterval is the gap between checks.
func (c Config) PollInterval() time.Duration {
	return time.Duration(c.PollIntervalSeconds) * time.Second
}

// ProbeTimeout bounds the TCP connection attempt.
func (c Config) ProbeTimeout() time.Duration {
	return time.Duration(c.ProbeTimeoutSeconds) * time.Second
}

// MasterTimeout bounds the master server request.
func (c Config) MasterTimeout() time.Duration {
	return time.Duration(c.MasterTimeoutSeconds) * time.Second
}
