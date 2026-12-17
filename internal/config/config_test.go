package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadParsesValuesAndComments(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "config.toml")
	body := strings.Join([]string{
		"# Pi Couch configuration.",
		"addr = \"127.0.0.1:9999\"  # loopback",
		"",
		"# the public origin",
		"origin = \"https://box.example.com\"",
		"memory_url = \"http://10.0.0.5:3111\"",
		"uploads_dir = \"/tmp/up\"",
		"sessions_dir = \"/data/sessions\"",
		"memory_secret = \"s3cret\"",
	}, "\n")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:9999" || cfg.Origin != "https://box.example.com" ||
		cfg.MemoryURL != "http://10.0.0.5:3111" || cfg.UploadsDir != "/tmp/up" ||
		cfg.SessionsDir != "/data/sessions" || cfg.MemorySecret != "s3cret" {
		t.Fatalf("cfg %+v", cfg)
	}
}

func TestLoadMissingFileGivesDefaults(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "absent"))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:8090" {
		t.Fatalf("addr %q", cfg.Addr)
	}
	if cfg.UploadsDir == "" || cfg.MemoryURL == "" {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
	if cfg.SpawnShell != "auto" {
		t.Fatalf("spawn_shell default = %q, want auto", cfg.SpawnShell)
	}
}

func TestLoadMalformedFailsLoud(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "config.toml"), []byte("addr = "), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	if _, err := Load(); err == nil {
		t.Fatal("want error for malformed config")
	}
}

func TestDictateEnhanceDefaults(t *testing.T) {
	cfg := Defaults()
	if cfg.Dictate.Enhance {
		t.Fatal("enhance must default off")
	}
	if cfg.Dictate.EnhanceModel != "gemini-3.5-flash-lite" {
		t.Fatalf("model %q", cfg.Dictate.EnhanceModel)
	}
}

func TestDictateEnhanceParses(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	toml := "[dictate]\naddr = \"127.0.0.1:8100\"\nenhance = true\nenhance_model = \"gemini-2.5-flash\"\nenhance_prompt = \"custom.md\"\n"
	if err := os.WriteFile(filepath.Join(sub, "config.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Dictate.Enhance {
		t.Fatal("enhance not parsed")
	}
	if cfg.Dictate.EnhanceModel != "gemini-2.5-flash" {
		t.Fatalf("model %q", cfg.Dictate.EnhanceModel)
	}
	if cfg.Dictate.EnhancePrompt != "custom.md" {
		t.Fatalf("prompt %q", cfg.Dictate.EnhancePrompt)
	}
}

func TestDictatePromptPathDefaultsToConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "pi-couch", "dictate-prompt.md")
	if cfg.Dictate.EnhancePrompt != want {
		t.Fatalf("prompt %q, want %q", cfg.Dictate.EnhancePrompt, want)
	}
}

func TestTokenDefaultsEnforced(t *testing.T) {
	cfg := Defaults()
	if !cfg.EnforceToken {
		t.Fatal("enforce_token must default true")
	}
}

func TestArtifactRetentionDefaultsAndExplicitZero(t *testing.T) {
	if Defaults().ArtifactRetentionDays != 30 {
		t.Fatal("artifact_retention_days must default 30")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "pi-couch"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "pi-couch", "config.toml")
	if err := os.WriteFile(file, []byte("artifact_retention_days = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ArtifactRetentionDays != 0 {
		t.Fatal("explicit artifact_retention_days = 0 must survive as keep-forever")
	}
}

func TestAutoUpdateDefaultsOn(t *testing.T) {
	if !Defaults().AutoUpdate {
		t.Fatal("auto_update must default true")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "pi-couch"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "pi-couch", "config.toml")
	if err := os.WriteFile(file, []byte("auto_update = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AutoUpdate {
		t.Fatal("auto_update = false must be parsed")
	}
}

func TestLoadParsesToken(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "config.toml")
	body := "access_token = \"from-file\"\nenforce_token = false\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("PICOUCH_ACCESS_TOKEN", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AccessToken != "from-file" || cfg.EnforceToken {
		t.Fatalf("cfg token=%q enforce=%v", cfg.AccessToken, cfg.EnforceToken)
	}
}

func TestDriverParsesHCAndSocket(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "config.toml")
	body := "driver = \"hc\"\nhc_socket = \"/tmp/x.sock\"\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "hc" || cfg.HCSocket != "/tmp/x.sock" {
		t.Fatalf("cfg %+v", cfg)
	}
}

func TestDriverParsesRexAndSocket(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "config.toml")
	body := "driver = \"rex\"\nrex_socket = \"/tmp/rex.sock\"\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "rex" || cfg.RexSocket != "/tmp/rex.sock" {
		t.Fatalf("cfg %+v", cfg)
	}
}

func TestIdentitySocketParses(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "config.toml")
	body := "identity_socket = \"/tmp/serve.sock\"\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IdentitySocket != "/tmp/serve.sock" {
		t.Fatalf("cfg %+v", cfg)
	}
}

func TestDriverDefaultsToHC(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "absent"))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "hc" {
		t.Fatalf("driver %q", cfg.Driver)
	}
}

func TestDriverJunkFailsLoud(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "config.toml"), []byte("driver = \"tmux\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	if _, err := Load(); err == nil {
		t.Fatal("want error for unknown driver")
	}
}

// The decode is non-strict, so a stale herdr key survives decoding and
// must be caught by validation with the migration hint, not swallowed.
func TestDriverHerdrFailsWithMigrationHint(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "config.toml"), []byte("driver = \"herdr\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	_, err := Load()
	if err == nil {
		t.Fatal("want error for driver = herdr")
	}
	if msg := err.Error(); !strings.Contains(msg, "was removed") || !strings.Contains(msg, "ADR-0011") {
		t.Fatalf("error = %q, want the migration hint", msg)
	}
}

func TestLoadEnvTokenWins(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "config.toml")
	if err := os.WriteFile(file, []byte("access_token = \"from-file\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("PICOUCH_ACCESS_TOKEN", "from-env")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AccessToken != "from-env" {
		t.Fatalf("env must win, got %q", cfg.AccessToken)
	}
}

// A partial [dictate] table must not zero the nested defaults: the
// decoder fills fields, it never starts from zero values.
func TestDictatePartialTableKeepsModelDefault(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pi-couch")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "config.toml"), []byte("[dictate]\naddr = \"127.0.0.1:8100\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Dictate.Addr != "127.0.0.1:8100" || cfg.Dictate.EnhanceModel != "gemini-3.5-flash-lite" {
		t.Fatalf("partial table lost defaults: %+v", cfg.Dictate)
	}
}

func TestLoadSpawnShellValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfgPath := filepath.Join(dir, "pi-couch", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("spawn_shell = \"none\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(); err != nil || cfg.SpawnShell != "none" {
		t.Fatalf("none: cfg=%+v err=%v", cfg, err)
	}
	if err := os.WriteFile(cfgPath, []byte("spawn_shell = \"bash\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "spawn_shell") {
		t.Fatalf("relative path: err=%v, want a spawn_shell complaint", err)
	}
}
