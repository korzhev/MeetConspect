package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeServerConfig(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(data), 0600))
	return path
}

func TestLoadServerFillsDefaults(t *testing.T) {
	settings, err := LoadServer(writeServerConfig(t, `{"db_dsn":"postgres://localhost/meetings"}`))
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:3000", settings.Address)
	require.Equal(t, "mock", settings.Speech.Provider)
	require.Equal(t, "mock", settings.LLM.Provider)
	require.Equal(t, int64(25*1024*1024), settings.MaxUploadBytes)
	require.Equal(t, 2, settings.Workers)
}

func TestLoadServerOverridesDefaults(t *testing.T) {
	settings, err := LoadServer(writeServerConfig(t, `{"server_address":"[::1]:3131","db_dsn":"postgres://localhost/meetings","workers":4,"llm":{"timeout":12}}`))
	require.NoError(t, err)
	require.Equal(t, "[::1]:3131", settings.Address)
	require.Equal(t, 4, settings.Workers)
	require.Equal(t, 12, settings.LLM.TimeoutSeconds)
	require.Equal(t, "mock", settings.LLM.Provider)
}

func TestLoadServerRejectsNonLoopback(t *testing.T) {
	_, err := LoadServer(writeServerConfig(t, `{"server_address":"0.0.0.0:3000","db_dsn":"postgres://localhost/meetings"}`))
	require.ErrorContains(t, err, "loopback")
}

func TestLoadServerRejectsUnsupportedProvider(t *testing.T) {
	_, err := LoadServer(writeServerConfig(t, `{"db_dsn":"postgres://localhost/meetings","s2t":{"provider":"unsupported"}}`))
	require.ErrorContains(t, err, "provider")
}

func TestLoadServerRejectsUnboundedWorkers(t *testing.T) {
	_, err := LoadServer(writeServerConfig(t, `{"db_dsn":"postgres://localhost/meetings","workers":0}`))
	require.ErrorContains(t, err, "workers")
}

func TestLoadServerRequiresDatabaseConfiguration(t *testing.T) {
	_, err := LoadServer(writeServerConfig(t, `{}`))
	require.ErrorContains(t, err, "db_dsn")
}

func TestCLIFallsBackToConfiguredID(t *testing.T) {
	t.Setenv("MEETCONSPECT_USER_ID", "configured")
	settings, command, err := ParseCLI([]string{"find", "decision about rollout"})
	require.NoError(t, err)
	require.Equal(t, "configured", settings.UserID)
	require.Equal(t, []string{"find", "decision about rollout"}, command)
}

func TestCLIFlagOverridesConfiguredID(t *testing.T) {
	t.Setenv("MEETCONSPECT_USER_ID", "configured")
	settings, _, err := ParseCLI([]string{"--user-id", "explicit", "list"})
	require.NoError(t, err)
	require.Equal(t, "explicit", settings.UserID)
}
