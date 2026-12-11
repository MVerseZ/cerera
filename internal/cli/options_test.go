package cli

import (
	"path/filepath"
	"testing"

	"github.com/cerera/config"
)

func TestParseOptions_InMemWithoutDataDir(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	opts, err := ParseOptions([]string{"-mem"})
	if err != nil {
		t.Fatalf("ParseOptions: %v", err)
	}
	if !opts.Config.IN_MEM {
		t.Fatal("expected IN_MEM from -mem flag")
	}
	if opts.LogPath != "logfile" {
		t.Fatalf("LogPath = %q, want logfile", opts.LogPath)
	}
	if opts.Port != "31000" {
		t.Fatalf("Port = %q, want default 31000", opts.Port)
	}
}

func TestParseOptions_DataDir(t *testing.T) {
	dataDir := t.TempDir()

	opts, err := ParseOptions([]string{"-data-dir", dataDir, "-mem"})
	if err != nil {
		t.Fatalf("ParseOptions: %v", err)
	}
	if !opts.Config.IN_MEM {
		t.Fatal("expected IN_MEM")
	}
	wantLog := filepath.Join(dataDir, "logfile")
	if opts.LogPath != wantLog {
		t.Fatalf("LogPath = %q, want %q", opts.LogPath, wantLog)
	}
	if opts.Config.DataDir != dataDir {
		t.Fatalf("DataDir = %q, want %q", opts.Config.DataDir, dataDir)
	}
}

func TestParseOptions_UnknownFlag(t *testing.T) {
	_, err := ParseOptions([]string{"-not-a-real-flag"})
	if err == nil {
		t.Fatal("expected error for unknown flag")
	}
}

func TestParseOptions_TLSFlagOverridesConfigOnlyWhenExplicit(t *testing.T) {
	dataDir := t.TempDir()
	t.Chdir(dataDir)

	// First run generates the default config (TLS disabled).
	if _, err := ParseOptions([]string{"-data-dir", dataDir}); err != nil {
		t.Fatalf("ParseOptions: %v", err)
	}

	cfgPath := filepath.Join(dataDir, "config.json")
	cfg, err := config.ReadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = dataDir
	cfg.SEC.HTTP.TLS = true
	if err := cfg.WriteConfigToFile(); err != nil {
		t.Fatal(err)
	}

	// Without the -s flag the config file value must survive.
	opts, err := ParseOptions([]string{"-data-dir", dataDir})
	if err != nil {
		t.Fatalf("ParseOptions: %v", err)
	}
	if !opts.Config.SEC.HTTP.TLS {
		t.Fatal("SEC.HTTP.TLS=true from config.json was reset without -s flag")
	}

	// An explicit -s flag still forces TLS on.
	opts, err = ParseOptions([]string{"-data-dir", dataDir, "-s"})
	if err != nil {
		t.Fatalf("ParseOptions: %v", err)
	}
	if !opts.Config.SEC.HTTP.TLS {
		t.Fatal("explicit -s flag must enable TLS")
	}
}

func TestParseOptions_LogFlags(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	opts, err := ParseOptions(nil)
	if err != nil {
		t.Fatalf("ParseOptions defaults: %v", err)
	}
	if opts.LogLevel != "info" || opts.LogMaxSizeMB != 100 || opts.LogMaxBackups != 3 {
		t.Fatalf("unexpected log defaults: level=%q size=%d backups=%d", opts.LogLevel, opts.LogMaxSizeMB, opts.LogMaxBackups)
	}

	t.Setenv("CERERA_LOG_LEVEL", "warn")
	opts, err = ParseOptions(nil)
	if err != nil {
		t.Fatalf("ParseOptions env level: %v", err)
	}
	if opts.LogLevel != "warn" {
		t.Fatalf("expected CERERA_LOG_LEVEL=warn, got %q", opts.LogLevel)
	}

	customLog := filepath.Join(dir, "node.log")
	opts, err = ParseOptions([]string{"--log-level=debug", "--log-max-size=50", "--log-max-backups=5", "--log-file=" + customLog})
	if err != nil {
		t.Fatalf("ParseOptions custom log flags: %v", err)
	}
	if opts.LogLevel != "debug" || opts.LogMaxSizeMB != 50 || opts.LogMaxBackups != 5 || opts.LogPath != customLog {
		t.Fatalf("custom log options not applied: %+v", opts)
	}

	if _, err := ParseOptions([]string{"--log-level=bogus"}); err == nil {
		t.Fatal("expected error for invalid log level")
	}
	if _, err := ParseOptions([]string{"--log-max-size=0"}); err == nil {
		t.Fatal("expected error for non-positive log max size")
	}
}
