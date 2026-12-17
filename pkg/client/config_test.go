package client

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AliyunContainerService/image-syncer/pkg/utils/types"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigGetAuthLongestPrefix(t *testing.T) {
	cfg := &Config{
		AuthList: map[string]types.Auth{
			"quay.io":              {Username: "root-user"},
			"quay.io/coreos":       {Username: "ns-user"},
			"quay.io/coreos/proxy": {Username: "repo-user"},
		},
	}

	// Run repeatedly to ensure deterministic longest-prefix matching regardless of map iteration order.
	for i := 0; i < 50; i++ {
		auth, ok := cfg.GetAuth("quay.io/coreos/proxy")
		require.True(t, ok)
		assert.Equal(t, "repo-user", auth.Username)

		auth, ok = cfg.GetAuth("quay.io/coreos/other")
		require.True(t, ok)
		assert.Equal(t, "ns-user", auth.Username)

		auth, ok = cfg.GetAuth("quay.io/other/app")
		require.True(t, ok)
		assert.Equal(t, "root-user", auth.Username)
	}
}

func TestNewSyncConfigExpandsEnvForConfigFlag(t *testing.T) {
	t.Setenv("TEST_SYNC_USER", "alice")
	t.Setenv("TEST_SYNC_PASS", "secret")

	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yaml")
	content := `auth:
  example.com:
    username: "${TEST_SYNC_USER}"
    password: "$TEST_SYNC_PASS"
platforms:
  - linux/amd64
  - linux/arm64
skip_unknown: true
images:
  example.com/a:v1: example.com/b:v1
  example.com/c:v1:
    dest: example.com/d:v1
    platforms:
      - linux/amd64
    skip_unknown: false
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(content), 0600))

	cfg, err := NewSyncConfig(cfgPath, "", "", types.ManifestFilter{}, logrus.New())
	require.NoError(t, err)

	auth, ok := cfg.GetAuth("example.com/a")
	require.True(t, ok)
	assert.Equal(t, "alice", auth.Username)
	assert.Equal(t, "secret", auth.Password)
	assert.Equal(t, []string{"linux/amd64", "linux/arm64"}, cfg.manifestFilter.Platforms)
	assert.True(t, cfg.manifestFilter.ShouldSkipUnknown())

	rules, err := types.NewImageRules(cfg.ImageList)
	require.NoError(t, err)
	effectiveA := cfg.manifestFilter.Merge(rules["example.com/a:v1"].Filter)
	assert.Equal(t, []string{"linux/amd64", "linux/arm64"}, effectiveA.Platforms)
	assert.True(t, effectiveA.ShouldSkipUnknown())

	effectiveC := cfg.manifestFilter.Merge(rules["example.com/c:v1"].Filter)
	assert.Equal(t, []string{"linux/amd64"}, effectiveC.Platforms)
	assert.False(t, effectiveC.ShouldSkipUnknown())

	// CLI flag overrides config file global settings
	skipFalse := false
	cfgWithCLI, err := NewSyncConfig(cfgPath, "", "", types.ManifestFilter{
		Platforms:   []string{"linux/arm/v7"},
		SkipUnknown: &skipFalse,
	}, logrus.New())
	require.NoError(t, err)
	assert.Equal(t, []string{"linux/arm/v7"}, cfgWithCLI.manifestFilter.Platforms)
	assert.False(t, cfgWithCLI.manifestFilter.ShouldSkipUnknown())
}
