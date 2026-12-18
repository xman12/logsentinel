package config

import (
	"os"
	"path/filepath"
	"strconv"
)

type Config struct {
	Addr          string
	DataDir       string
	DBPath        string
	ReposDir      string
	EncryptionKey string
	LogLevel      string
	CodexBin      string
	CodexHome     string
	CursorBin     string
	CursorHome    string
}

func Load() Config {
	dataDir := getEnv("LOGSENTINEL_DATA_DIR", "./data")
	absDataDir, err := filepath.Abs(dataDir)
	if err == nil {
		dataDir = absDataDir
	}

	return Config{
		Addr:          getEnv("LOGSENTINEL_ADDR", ":8080"),
		DataDir:       dataDir,
		DBPath:        getEnv("LOGSENTINEL_DB_PATH", filepath.Join(dataDir, "logsentinel.db")),
		ReposDir:      getEnv("LOGSENTINEL_REPOS_DIR", filepath.Join(dataDir, "repos")),
		EncryptionKey: getEnv("LOGSENTINEL_ENCRYPTION_KEY", ""),
		LogLevel:      getEnv("LOGSENTINEL_LOG_LEVEL", "info"),
		CodexBin:      getEnv("LOGSENTINEL_CODEX_BIN", "codex"),
		CodexHome:     getEnv("LOGSENTINEL_CODEX_HOME", filepath.Join(dataDir, "codex")),
		CursorBin:     getEnv("LOGSENTINEL_CURSOR_BIN", "agent"),
		CursorHome:    getEnv("LOGSENTINEL_CURSOR_HOME", filepath.Join(dataDir, "cursor")),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
