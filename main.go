package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	"github.com/goccy/go-yaml"
)

type appConfig struct {
	Username            string            `yaml:"username"`
	Password            string            `yaml:"password"`
	Database            string            `yaml:"database"`
	Port                uint32            `yaml:"port"`
	Version             string            `yaml:"version"`
	RuntimePath         string            `yaml:"runtime_path"`
	CachePath           string            `yaml:"cache_path"`
	DataPath            string            `yaml:"data_path"`
	BinariesPath        string            `yaml:"binaries_path"`
	BinaryRepositoryURL string            `yaml:"binary_repository_url"`
	Locale              string            `yaml:"locale"`
	Encoding            string            `yaml:"encoding"`
	StartTimeout        string            `yaml:"start_timeout"`
	ListenAddresses     string            `yaml:"listen_addresses"`
	RemoteAccessCIDRs   []string          `yaml:"remote_access_cidrs"`
	RemoteAccessMethod  string            `yaml:"remote_access_method"`
	StartParameters     map[string]string `yaml:"start_parameters"`
}

func defaultAppConfig() appConfig {
	return appConfig{
		Username:           "root",
		Password:           "dell123",
		Database:           "postgres",
		Port:               5432,
		Version:            "14",
		RuntimePath:        "./pg",
		StartTimeout:       "45s",
		RemoteAccessMethod: "md5",
		StartParameters: map[string]string{
			"max_connections": "200",
		},
	}
}

func main() {
	configPath := flag.String("config", "config.yaml", "Path to YAML config file")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		exitWithError(err)
	}
	cfg = resolveConfigPaths(cfg, *configPath)

	version, err := parseVersion(cfg.Version)
	if err != nil {
		exitWithError(err)
	}

	startTimeout, err := time.ParseDuration(cfg.StartTimeout)
	if err != nil {
		exitWithError(fmt.Errorf("invalid start_timeout %q: %w", cfg.StartTimeout, err))
	}
	if err := validateRuntimeUser(); err != nil {
		exitWithError(err)
	}

	logger := &bytes.Buffer{}
	postgresConfig := embeddedpostgres.DefaultConfig().
		Username(cfg.Username).
		Password(cfg.Password).
		Database(cfg.Database).
		Version(version).
		RuntimePath(cfg.RuntimePath).
		Port(cfg.Port).
		StartTimeout(startTimeout).
		StartParameters(buildStartParameters(cfg)).
		Logger(logger)

	if cfg.CachePath != "" {
		postgresConfig = postgresConfig.CachePath(cfg.CachePath)
	}
	if cfg.DataPath != "" {
		postgresConfig = postgresConfig.DataPath(cfg.DataPath)
	}
	if cfg.BinariesPath != "" {
		postgresConfig = postgresConfig.BinariesPath(cfg.BinariesPath)
	}
	if cfg.BinaryRepositoryURL != "" {
		postgresConfig = postgresConfig.BinaryRepositoryURL(cfg.BinaryRepositoryURL)
	}
	if cfg.Locale != "" {
		postgresConfig = postgresConfig.Locale(cfg.Locale)
	}
	if cfg.Encoding != "" {
		postgresConfig = postgresConfig.Encoding(cfg.Encoding)
	}

	postgres := embeddedpostgres.NewDatabase(postgresConfig)
	err = postgres.Start()
	if err != nil {
		logs := strings.TrimSpace(logger.String())
		if logs != "" {
			exitWithError(fmt.Errorf("start postgres failed: %w\npostgres logs:\n%s", err, logs))
		}
		exitWithError(fmt.Errorf("start postgres failed: %w", err))
	}
	if err := ensureRemoteAccess(cfg, logger); err != nil {
		exitWithError(err)
	}
	fmt.Printf("postgres started, config=%s\n", *configPath)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	<-ctx.Done()

	if err := postgres.Stop(); err != nil {
		exitWithError(err)
	}
}

func exitWithError(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}

func validateRuntimeUser() error {
	if runtime.GOOS == "windows" {
		return nil
	}

	currentUser, err := user.Current()
	if err != nil {
		return nil
	}
	if currentUser.Uid != "0" {
		return nil
	}

	return fmt.Errorf(
		"embedded postgres cannot initialize while the process runs as OS user root on %s; run the binary as a non-root user, then connect with the database user from config (current username=%q)",
		runtime.GOOS,
		currentUser.Username,
	)
}

func loadConfig(path string) (appConfig, error) {
	cfg := defaultAppConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		return appConfig{}, fmt.Errorf("read config file %s failed: %w", path, err)
	}

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return appConfig{}, fmt.Errorf("parse config file %s failed: %w", path, err)
	}

	if len(cfg.StartParameters) == 0 {
		cfg.StartParameters = defaultAppConfig().StartParameters
	}

	return cfg, nil
}

func resolveConfigPaths(cfg appConfig, configPath string) appConfig {
	configDir := filepath.Dir(configPath)
	if configDir == "" {
		configDir = "."
	}

	cfg.RuntimePath = resolvePath(configDir, cfg.RuntimePath)
	cfg.CachePath = resolvePath(configDir, cfg.CachePath)
	cfg.DataPath = resolvePath(configDir, cfg.DataPath)
	cfg.BinariesPath = resolvePath(configDir, cfg.BinariesPath)

	return cfg
}

func resolvePath(baseDir string, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Clean(filepath.Join(baseDir, path))
}

func buildStartParameters(cfg appConfig) map[string]string {
	parameters := make(map[string]string, len(cfg.StartParameters)+1)
	for k, v := range cfg.StartParameters {
		parameters[k] = v
	}

	if cfg.ListenAddresses != "" {
		parameters["listen_addresses"] = cfg.ListenAddresses
	} else if len(cfg.RemoteAccessCIDRs) > 0 {
		parameters["listen_addresses"] = "*"
	}

	return parameters
}

func ensureRemoteAccess(cfg appConfig, logger *bytes.Buffer) error {
	if len(cfg.RemoteAccessCIDRs) == 0 {
		return nil
	}

	dataPath := cfg.DataPath
	if dataPath == "" {
		dataPath = filepath.Join(cfg.RuntimePath, "data")
	}

	pgHBAPath := filepath.Join(dataPath, "pg_hba.conf")
	content, err := os.ReadFile(pgHBAPath)
	if err != nil {
		return fmt.Errorf("read pg_hba config %s failed: %w", pgHBAPath, err)
	}

	method := cfg.RemoteAccessMethod
	if method == "" {
		method = "md5"
	}

	current := string(content)
	var additions []string
	for _, cidr := range cfg.RemoteAccessCIDRs {
		cidr = strings.TrimSpace(cidr)
		if cidr == "" {
			continue
		}

		rule := fmt.Sprintf("host all all %s %s", cidr, method)
		if strings.Contains(current, rule) {
			continue
		}
		additions = append(additions, rule)
	}

	if len(additions) == 0 {
		return nil
	}

	var builder strings.Builder
	builder.Write(content)
	if len(content) > 0 && !strings.HasSuffix(current, "\n") {
		builder.WriteString("\n")
	}
	builder.WriteString("\n# managed by testgo/pg\n")
	for _, rule := range additions {
		builder.WriteString(rule)
		builder.WriteString("\n")
	}

	if err := os.WriteFile(pgHBAPath, []byte(builder.String()), 0600); err != nil {
		return fmt.Errorf("write pg_hba config %s failed: %w", pgHBAPath, err)
	}

	if err := reloadPostgresConfig(cfg, logger); err != nil {
		return err
	}

	return nil
}

func reloadPostgresConfig(cfg appConfig, logger *bytes.Buffer) error {
	dataPath := cfg.DataPath
	if dataPath == "" {
		dataPath = filepath.Join(cfg.RuntimePath, "data")
	}

	binariesPath := cfg.BinariesPath
	if binariesPath == "" {
		binariesPath = cfg.RuntimePath
	}

	cmd := exec.Command(filepath.Join(binariesPath, "bin", "pg_ctl"), "reload", "-D", dataPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		logs := strings.TrimSpace(logger.String())
		if logs != "" {
			return fmt.Errorf("reload postgres config failed: %w\npg_ctl output:\n%s\npostgres logs:\n%s", err, strings.TrimSpace(string(output)), logs)
		}
		return fmt.Errorf("reload postgres config failed: %w\npg_ctl output:\n%s", err, strings.TrimSpace(string(output)))
	}

	return nil
}

func parseVersion(raw string) (embeddedpostgres.PostgresVersion, error) {
	switch strings.TrimSpace(strings.ToUpper(raw)) {
	case "", "18", "V18", string(embeddedpostgres.V18):
		return embeddedpostgres.V18, nil
	case "17", "V17", string(embeddedpostgres.V17):
		return embeddedpostgres.V17, nil
	case "16", "V16", string(embeddedpostgres.V16):
		return embeddedpostgres.V16, nil
	case "15", "V15", string(embeddedpostgres.V15):
		return embeddedpostgres.V15, nil
	case "14", "V14", string(embeddedpostgres.V14):
		return embeddedpostgres.V14, nil
	case "13", "V13", string(embeddedpostgres.V13):
		return embeddedpostgres.V13, nil
	case "12", "V12", string(embeddedpostgres.V12):
		return embeddedpostgres.V12, nil
	case "11", "V11", string(embeddedpostgres.V11):
		return embeddedpostgres.V11, nil
	case "10", "V10", string(embeddedpostgres.V10):
		return embeddedpostgres.V10, nil
	case "9", "V9", string(embeddedpostgres.V9):
		return embeddedpostgres.V9, nil
	default:
		return "", fmt.Errorf("unsupported postgres version %q", raw)
	}
}
