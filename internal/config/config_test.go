package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("writing config: %v", err)
	}
	return path
}

func TestLoadAppliesDefaults(t *testing.T) {
	path := writeConfig(t, `{"host":"vs.example.com","channel_id":"1","discord_token":"t"}`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Port != 42420 {
		t.Errorf("Port = %d, want the Vintage Story default 42420", cfg.Port)
	}
	if cfg.PollIntervalSeconds != 60 {
		t.Errorf("PollIntervalSeconds = %d, want 60", cfg.PollIntervalSeconds)
	}
	// The default servers file is anchored next to the config file, not left
	// relative to whatever the working directory happens to be.
	if want := filepath.Join(filepath.Dir(path), "servers.json"); cfg.ServersFile != want {
		t.Errorf("ServersFile = %q, want %q", cfg.ServersFile, want)
	}
	if !cfg.AlertOnChange {
		t.Error("AlertOnChange = false, want true by default")
	}
}

func TestLoadKeepsExplicitValues(t *testing.T) {
	path := writeConfig(t, `{
		"host":"vs.example.com","port":27504,"channel_id":"1","discord_token":"t",
		"poll_interval_seconds":15,"alert_on_change":false
	}`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Port != 27504 {
		t.Errorf("Port = %d, want 27504", cfg.Port)
	}
	if cfg.PollIntervalSeconds != 15 {
		t.Errorf("PollIntervalSeconds = %d, want 15", cfg.PollIntervalSeconds)
	}
	// An explicit false must survive, not be treated as "unset" and defaulted.
	if cfg.AlertOnChange {
		t.Error("AlertOnChange = true, want the configured false")
	}
}

func TestEnvOverridesToken(t *testing.T) {
	path := writeConfig(t, `{"host":"vs.example.com","channel_id":"1","discord_token":"from-file"}`)
	t.Setenv(EnvToken, "from-env")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.DiscordToken != "from-env" {
		t.Errorf("DiscordToken = %q, want the environment value", cfg.DiscordToken)
	}
}

func TestAnchorsRelativePathsToTheConfigFile(t *testing.T) {
	// A Windows service runs with its working directory set to System32, so a
	// relative path in the config must resolve next to the config file rather
	// than wherever the process happens to start.
	absolute := filepath.Join(t.TempDir(), "elsewhere.log")
	path := writeConfig(t, `{
		"host":"vs.example.com","channel_id":"1","discord_token":"t",
		"servers_file":"data/servers.json","log_file":`+quote(absolute)+`
	}`)
	dir := filepath.Dir(path)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if want := filepath.Join(dir, "data", "servers.json"); cfg.ServersFile != want {
		t.Errorf("ServersFile = %q, want %q", cfg.ServersFile, want)
	}
	// An absolute path is already unambiguous and must be left alone.
	if cfg.LogFile != absolute {
		t.Errorf("LogFile = %q, want the absolute path %q unchanged", cfg.LogFile, absolute)
	}
}

func TestDefaultLogFile(t *testing.T) {
	path := writeConfig(t, `{"host":"h","channel_id":"1","discord_token":"t"}`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if want := filepath.Join(filepath.Dir(path), "vsmonitor.log"); cfg.DefaultLogFile(path) != want {
		t.Errorf("DefaultLogFile() = %q, want %q", cfg.DefaultLogFile(path), want)
	}

	// An explicit log_file wins.
	cfg.LogFile = "C:\\logs\\custom.log"
	if got := cfg.DefaultLogFile(path); got != "C:\\logs\\custom.log" {
		t.Errorf("DefaultLogFile() = %q, want the configured path", got)
	}
}

func quote(s string) string {
	encoded, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{"port range", Config{Host: "h", Port: 70000}, "port must be"},
		{"valid", Config{Host: "h", Port: 42420}, ""},
		// Servers are normally added with chat commands, so a config naming no
		// server at all is legitimate.
		{"no server configured", Config{Port: 42420}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateForBotRequiresAToken(t *testing.T) {
	// -check runs without Discord, so the token is only required for the bot.
	cfg := Config{Host: "h", Port: 42420}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want nil for a check-only config", err)
	}

	err := cfg.ValidateForBot()
	if err == nil || !strings.Contains(err.Error(), "discord_token") {
		t.Errorf("ValidateForBot() error = %v, want it to mention discord_token", err)
	}

	// A channel is no longer required up front: /vs add supplies it.
	cfg.DiscordToken = "t"
	if err := cfg.ValidateForBot(); err != nil {
		t.Errorf("ValidateForBot() error = %v, want nil once a token is set", err)
	}
}

func TestValidateForCheckRequiresAHost(t *testing.T) {
	cfg := Config{Port: 42420}

	if err := cfg.ValidateForCheck(); err == nil || !strings.Contains(err.Error(), "host is required") {
		t.Errorf("ValidateForCheck() error = %v, want it to require a host", err)
	}

	cfg.Host = "vs.example.com"
	if err := cfg.ValidateForCheck(); err != nil {
		t.Errorf("ValidateForCheck() error = %v, want nil", err)
	}
}

func TestSeedServer(t *testing.T) {
	// A config naming a host and channel seeds the first monitored server, so
	// an existing install keeps working without running a chat command.
	cfg := Config{Host: "vs.example.com", Port: 27504, ChannelID: "c1"}
	host, port, channel, ok := cfg.SeedServer()
	if !ok || host != "vs.example.com" || port != 27504 || channel != "c1" {
		t.Errorf("SeedServer() = %q, %d, %q, %t", host, port, channel, ok)
	}

	// Without a channel there is nowhere to post, so there is nothing to seed.
	if _, _, _, ok := (Config{Host: "vs.example.com", Port: 27504}).SeedServer(); ok {
		t.Error("SeedServer() with no channel_id = ok, want false")
	}
	if _, _, _, ok := (Config{ChannelID: "c1"}).SeedServer(); ok {
		t.Error("SeedServer() with no host = ok, want false")
	}
}
