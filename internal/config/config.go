// Package config loads Pi Couch's machine config from
// ~/.config/pi-couch/config.toml. Every key is optional; missing file
// means defaults, malformed file means a loud failure.
package config

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config carries every machine-specific value. Zero-value fields are
// filled from Defaults by Load, so callers never see "" for a key with
// a default.
type Config struct {
	// Listen address. Loopback by default; a tunnel fronts TLS.
	Addr string `toml:"addr"`
	// Public https origin the phone uses. The cross-site POST guard
	// accepts exactly this host. Empty keeps the server loopback-only.
	Origin string `toml:"origin"`
	// pi sessions root. Defaults to ~/.pi/agent/sessions.
	SessionsDir string `toml:"sessions_dir"`
	// Where uploaded attachments land. Must be readable by the pi
	// agents (they receive the path inside the prompt).
	UploadsDir string `toml:"uploads_dir"`
	// Where the artifact extension stores declared artifact bytes, one
	// folder per session uuid. Must match the extension's root.
	ArtifactsDir string `toml:"artifacts_dir"`
	// Delete artifacts older than this many days, at boot and daily.
	// Age is the file's last modification; declarations are write-once.
	// 0 keeps everything forever.
	ArtifactRetentionDays int `toml:"artifact_retention_days"`
	// agentmemory health probe behind the composer's memory chip.
	// Defaults to localhost:3111; the AGENTMEMORY_URL env var wins.
	MemoryURL string `toml:"memory_url"`
	// Bearer secret for the memory probe. Prefer the
	// AGENTMEMORY_SECRET env var so the secret stays out of this file.
	MemorySecret string `toml:"memory_secret"`
	// Shared access token gating /api and /stream. The
	// PICOUCH_ACCESS_TOKEN env var wins over this key.
	AccessToken string `toml:"access_token"`
	// Refuse to start when AccessToken is empty. True by default so a
	// tokenless deployment is always a deliberate choice.
	EnforceToken bool `toml:"enforce_token"`
	// Check GitHub for a newer release once a day and self-update the
	// running binary. True by default; set false to pin a version.
	AutoUpdate bool `toml:"auto_update"`
	// Multiplexer driver: "hc" (default) or "rex" (ADR-0014).
	// "herdr" still refuses to start with a migration hint (ADR-0011).
	Driver string `toml:"driver"`
	// Override the hc socket path. Empty uses HC_SOCKET, else
	// $XDG_RUNTIME_DIR/herdr-core/<HC_SESSION|default>.sock, like hc itself.
	HCSocket string `toml:"hc_socket"`
	// Override the rex socket path. Empty uses REX_SOCKET, else
	// $XDG_RUNTIME_DIR/rex/server.sock.
	RexSocket string `toml:"rex_socket"`
	// Unix socket for the tailscale-serve door (ADR-0016): a 0600 socket
	// serving the same routes, where the serve-injected
	// Tailscale-App-Capabilities header admits tailnet-identity clients.
	// Empty keeps the loopback TCP listener as the only door.
	IdentitySocket string `toml:"identity_socket"`
	// Shell that wraps the spawn line for phone-created sessions:
	// "auto" (default) launches pi through the user's login shell
	// ($SHELL, fallback /bin/bash) so rc files load and bashrc/zshrc
	// environment variables reach sessions with no user setup;
	// "none" sends the bare pi line; any other value is a shell path.
	SpawnShell string `toml:"spawn_shell"`

	// Dictate points at the server-side speech-to-text sidecar (Parakeet
	// via sherpa-onnx, loopback only). Empty disables dictation: the
	// endpoint 404s and the composer hides the mic.
	Dictate DictateConfig `toml:"dictate"`
}

// DictateConfig is the [dictate] table.
type DictateConfig struct {
	// HTTP address of the sidecar, e.g. 127.0.0.1:8100. Empty = disabled.
	Addr string `toml:"addr"`
	// Polish Parakeet transcripts through a Gemini text-cleanup call
	// (ADR-0019): only transcript text is sent, never audio. Requires
	// GEMINI_API_KEY in the environment; off otherwise.
	Enhance bool `toml:"enhance"`
	// Gemini model for the cleanup call. Defaults to the cheapest
	// flash-lite tier.
	EnhanceModel string `toml:"enhance_model"`
	// Markdown prompt sent as the systemInstruction. Empty = the
	// dictate-prompt.md file sitting next to config.toml.
	EnhancePrompt string `toml:"enhance_prompt"`
}

// Defaults returns the config used when the file is absent or a key is
// unset.
func Defaults() Config {
	return Config{
		Addr:         "127.0.0.1:8090",
		UploadsDir:   "/tmp/pi-couch-uploads",
		MemoryURL:    "http://localhost:3111",
		EnforceToken: true,
		AutoUpdate:   true,
		Driver:       "hc",
		SpawnShell:   "auto",

		ArtifactRetentionDays: 30,
		Dictate:               DictateConfig{EnhanceModel: "gemini-3.5-flash-lite"},
	}
}

// Path is the config file location: $XDG_CONFIG_HOME or ~/.config,
// then pi-couch/config.toml.
func Path() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "pi-couch", "config.toml"), nil
}

// Load reads the config file, filling every unset key from Defaults.
// A missing file is fine; a malformed one is an error.
func Load() (Config, error) {
	cfg := Defaults()
	path, err := Path()
	if err != nil {
		return cfg, err
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if cfg.SessionsDir == "" {
			cfg.SessionsDir = defaultSessions()
		}
		cfg.Dictate.EnhancePrompt = dictatePromptDefault(path, cfg.Dictate.EnhancePrompt)
		cfg.ArtifactsDir = cmp.Or(os.Getenv("PICOUCH_ARTIFACTS_DIR"), cfg.ArtifactsDir, defaultArtifacts())
		cfg.AccessToken = cmp.Or(os.Getenv("PICOUCH_ACCESS_TOKEN"), cfg.AccessToken)
		if err := validateDriver(path, cfg.Driver); err != nil {
			return Defaults(), err
		}
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if _, err := toml.NewDecoder(bytes.NewReader(raw)).Decode(&cfg); err != nil {
		return Defaults(), fmt.Errorf("%s: %w", path, err)
	}
	if cfg.SessionsDir == "" {
		cfg.SessionsDir = defaultSessions()
	}
	cfg.Dictate.EnhancePrompt = dictatePromptDefault(path, cfg.Dictate.EnhancePrompt)
	cfg.ArtifactsDir = cmp.Or(os.Getenv("PICOUCH_ARTIFACTS_DIR"), cfg.ArtifactsDir, defaultArtifacts())
	cfg.AccessToken = cmp.Or(os.Getenv("PICOUCH_ACCESS_TOKEN"), cfg.AccessToken)
	if err := validateDriver(path, cfg.Driver); err != nil {
		return Defaults(), err
	}
	if err := validateSpawnShell(path, cfg.SpawnShell); err != nil {
		return Defaults(), err
	}
	return cfg, nil
}

// validateDriver rejects junk values and the removed herdr engine with
// a migration hint instead of silently running hc.
func validateDriver(path, driver string) error {
	switch driver {
	case "", "hc", "rex":
		return nil
	case "herdr":
		return fmt.Errorf("%s: driver = %q was removed (ADR-0011); delete the key to use hc", path, driver)
	default:
		return fmt.Errorf("%s: unknown driver %q", path, driver)
	}
}

// validateSpawnShell rejects relative shell paths loudly: they would
// resolve against the daemon's cwd at spawn time, not the user's intent.
func validateSpawnShell(path, shell string) error {
	if shell == "" || shell == "auto" || shell == "none" || filepath.IsAbs(shell) {
		return nil
	}
	return fmt.Errorf("%s: spawn_shell = %q must be \"auto\", \"none\", or an absolute shell path", path, shell)
}

func defaultSessions() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent", "sessions")
}

func defaultArtifacts() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", "pi-couch", "artifacts")
}

// dictatePromptDefault resolves the prompt file next to config.toml so a
// custom config dir carries its own prompt copy.
func dictatePromptDefault(configPath, explicit string) string {
	if explicit != "" {
		return explicit
	}
	return filepath.Join(filepath.Dir(configPath), "dictate-prompt.md")
}
