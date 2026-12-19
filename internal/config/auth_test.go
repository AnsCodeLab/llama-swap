package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_AuthEffectiveChain(t *testing.T) {
	t.Run("always allows: the outer middleware enforces the fork credential model", func(t *testing.T) {
		for _, cfg := range []Config{
			{},
			{RequiredAPIKeys: []APIKeyEntry{{Key: "secret"}}},
			{Auth: AuthConfig{Username: "admin", Password: "hunter2"}},
		} {
			chain := cfg.EffectiveAuth()
			require.Len(t, chain, 1)
			assert.Equal(t, AuthHookAllow, chain[0].Use)
		}
	})
}

func TestConfig_AuthMacrosInSettings(t *testing.T) {
	t.Setenv("TEST_AUTH_KEY", "from-env")
	cfg, err := LoadConfigFromReader(strings.NewReader(`
apiKeys:
  - "${env.TEST_AUTH_KEY}"
  - "sk-macro-1"
models:
  test:
    cmd: "server"
    proxy: "http://localhost:8080"
`))
	require.NoError(t, err)
	require.Len(t, cfg.RequiredAPIKeys, 2)
	assert.Equal(t, "from-env", cfg.RequiredAPIKeys[0].Key)
	assert.Equal(t, "sk-macro-1", cfg.RequiredAPIKeys[1].Key)
}

func TestConfig_AuthLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "username without password",
			yaml: `
auth:
  username: "admin"
models:
  test:
    cmd: "server"
    proxy: "http://localhost:8080"
`,
			wantErr: "auth.username and auth.password must both be set",
		},
		{
			name: "password without username",
			yaml: `
auth:
  password: "hunter2"
models:
  test:
    cmd: "server"
    proxy: "http://localhost:8080"
`,
			wantErr: "auth.username and auth.password must both be set",
		},
		{
			name: "api key with spaces",
			yaml: `
apiKeys:
  - "has space"
models:
  test:
    cmd: "server"
    proxy: "http://localhost:8080"
`,
			wantErr: "api key cannot contain spaces",
		},
		{
			name: "empty api key",
			yaml: `
apiKeys:
  - ""
models:
  test:
    cmd: "server"
    proxy: "http://localhost:8080"
`,
			wantErr: "empty api key found in apiKeys",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadConfigFromReader(strings.NewReader(tt.yaml))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestConfig_AuthRedacted(t *testing.T) {
	cfg, err := LoadConfigFromReader(strings.NewReader(`
auth:
  username: "admin"
  password: "plain-secret-value"
apiKeys:
  - "sk-plain-secret-value-too"
models:
  test:
    cmd: "server"
    proxy: "http://localhost:8080"
`))
	require.NoError(t, err)
	out, found, err := cfg.RedactedYAML("auth")
	require.NoError(t, err)
	require.True(t, found)
	assert.NotContains(t, out, "plain-secret-value")
	assert.Contains(t, out, RedactedPlaceholder)

	outKeys, found, err := cfg.RedactedYAML("apiKeys")
	require.NoError(t, err)
	require.True(t, found)
	assert.NotContains(t, outKeys, "sk-plain-secret-value-too")
	assert.Contains(t, outKeys, RedactedPlaceholder)
}
