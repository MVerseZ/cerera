package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cerera/config"
)

// Options holds configuration and runtime flags for a Cerera node process.
type Options struct {
	Config        config.Config
	Mode          string
	Port          string
	HTTPPort      int
	Mine          bool
	LogPath       string
	LogLevel      string
	LogMaxSizeMB  int
	LogMaxBackups int
}

// ParseOptions loads config and parses node flags from args (typically os.Args[1:]).
func ParseOptions(args []string) (Options, error) {
	var opts Options

	fs := flag.NewFlagSet("cerera", flag.ContinueOnError)
	port := fs.String("port", "31000", "p2p port for connection")
	keyPath := fs.String("key", "", "path to pem key")
	mode := fs.String("mode", "server", "Режим работы: server, client, or p2p")
	httpPort := fs.Int("http", 8080, "Порт для http сервера")
	mine := fs.Bool("miner", true, "Флаг для добычи новых блоков")
	inMem := fs.Bool("mem", false, "Хранение данных в памяти (true) или на диске (false)")
	dataDir := fs.String("data-dir", "", "Каталог данных: chain.dat, vault/, config.json")
	tls := fs.Bool("s", false, "Включить HTTPS (TLS)")
	logLevel := fs.String("log-level", os.Getenv("CERERA_LOG_LEVEL"), "log level: debug, info, warn, error (default info)")
	logFile := fs.String("log-file", "", "path to log file (default <data-dir>/logfile)")
	logMaxSize := fs.Int("log-max-size", 100, "max size of a log file in MiB before rotation")
	logMaxBackups := fs.Int("log-max-backups", 3, "max number of rotated log files to keep")

	if err := fs.Parse(args); err != nil {
		return opts, fmt.Errorf("parse flags: %w", err)
	}

	level := strings.ToLower(strings.TrimSpace(*logLevel))
	if level == "" {
		level = "info"
	}
	switch level {
	case "debug", "info", "warn", "error", "dpanic", "panic", "fatal":
	default:
		return opts, fmt.Errorf("invalid --log-level %q (want debug, info, warn, error)", *logLevel)
	}
	if *logMaxSize <= 0 {
		return opts, fmt.Errorf("--log-max-size must be positive")
	}
	maxBackups := *logMaxBackups
	if maxBackups <= 0 {
		maxBackups = 3
	}

	if *dataDir == "" {
		if envDir := os.Getenv("CERERA_DATA_DIR"); envDir != "" {
			*dataDir = envDir
		}
	}

	var cfg *config.Config
	var err error
	logPath := "logfile"

	if *dataDir != "" {
		if err := os.MkdirAll(*dataDir, 0o700); err != nil {
			return opts, fmt.Errorf("create data dir: %w", err)
		}
		cfgPath := filepath.Join(*dataDir, config.ConfigFileName)
		cfg, err = config.OpenConfig(cfgPath)
		if err != nil {
			return opts, fmt.Errorf("open config: %w", err)
		}
		if err := cfg.ApplyDataDir(*dataDir); err != nil {
			return opts, fmt.Errorf("apply data dir: %w", err)
		}
		if *inMem {
			cfg.SetInMem(true)
		} else {
			cfg.IN_MEM = false
			if err := cfg.WriteConfigToFile(); err != nil {
				return opts, fmt.Errorf("write config: %w", err)
			}
		}
		logPath = filepath.Join(*dataDir, "logfile")
	} else {
		cfg, err = config.GenerageConfig()
		if err != nil {
			return opts, fmt.Errorf("generate config: %w", err)
		}
		cfg.SetInMem(*inMem)
	}

	if err := cfg.SetNodeKey(*keyPath); err != nil {
		return opts, fmt.Errorf("load node key: %w", err)
	}
	cfg.SetAutoGen(true)
	// The -s flag overrides SEC.HTTP.TLS only when passed explicitly, so a
	// TLS setting persisted in config.json is not silently reset to false.
	tlsFlagSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "s" {
			tlsFlagSet = true
		}
	})
	if tlsFlagSet {
		cfg.SEC.HTTP.TLS = *tls
	}

	if *logFile != "" {
		logPath = *logFile
	}
	opts.Config = *cfg
	opts.Mode = *mode
	opts.Port = *port
	opts.HTTPPort = *httpPort
	opts.Mine = *mine
	opts.LogPath = logPath
	opts.LogLevel = level
	opts.LogMaxSizeMB = *logMaxSize
	opts.LogMaxBackups = maxBackups
	return opts, nil
}
