package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

func boolPtr(v bool) *bool { return &v }

func TestNewImageRulesYAMLAndJSON(t *testing.T) {
	t.Setenv("DEST_REPO", "registry.example.com/team")

	yamlContent := `
src.io/a:v1: "${DEST_REPO}/a:v1"
src.io/b:v1:
  - "${DEST_REPO}/b1:v1"
  - "${DEST_REPO}/b2:v1"
src.io/c:v1:
  dest:
    - "${DEST_REPO}/c:v1"
  platforms:
    - linux/amd64
    - linux/arm/v7
  skip_unknown: true
src.io/d:v1:
  destination: "${DEST_REPO}/d:v1"
  os: linux
  arch:
    - amd64
  skip_unknown: false
`
	var yamlOrigin map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(yamlContent), &yamlOrigin))

	yamlRules, err := NewImageRules(yamlOrigin)
	require.NoError(t, err)
	assert.Equal(t, []string{"registry.example.com/team/a:v1"}, yamlRules["src.io/a:v1"].Destinations)
	assert.Equal(t, []string{"registry.example.com/team/b1:v1", "registry.example.com/team/b2:v1"}, yamlRules["src.io/b:v1"].Destinations)

	ruleC := yamlRules["src.io/c:v1"]
	assert.Equal(t, []string{"registry.example.com/team/c:v1"}, ruleC.Destinations)
	assert.Equal(t, []string{"linux/amd64", "linux/arm/v7"}, ruleC.Filter.Platforms)
	assert.True(t, ruleC.Filter.ShouldSkipUnknown())

	ruleD := yamlRules["src.io/d:v1"]
	assert.Equal(t, []string{"registry.example.com/team/d:v1"}, ruleD.Destinations)
	assert.Equal(t, []string{"linux"}, ruleD.Filter.OS)
	assert.Equal(t, []string{"amd64"}, ruleD.Filter.Arch)
	require.NotNil(t, ruleD.Filter.SkipUnknown)
	assert.False(t, *ruleD.Filter.SkipUnknown)

	jsonContent := `{
		"src.io/c:v1": {
			"dest": "${DEST_REPO}/c:v1",
			"platforms": ["linux/amd64", "linux/arm64"],
			"skip_unknown": true
		}
	}`
	var jsonOrigin map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(jsonContent), &jsonOrigin))

	jsonRules, err := NewImageRules(jsonOrigin)
	require.NoError(t, err)
	assert.Equal(t, []string{"registry.example.com/team/c:v1"}, jsonRules["src.io/c:v1"].Destinations)
	assert.Equal(t, []string{"linux/amd64", "linux/arm64"}, jsonRules["src.io/c:v1"].Filter.Platforms)
	assert.True(t, jsonRules["src.io/c:v1"].Filter.ShouldSkipUnknown())
}

func TestNewImageRulesValidationErrors(t *testing.T) {
	t.Run("unknown field rejected", func(t *testing.T) {
		_, err := NewImageRules(map[string]interface{}{
			"src.io/a:v1": map[string]interface{}{
				"dest":        "dst.io/a:v1",
				"skip_unkown": true,
			},
		})
		assert.Error(t, err)
	})

	t.Run("missing dest rejected", func(t *testing.T) {
		_, err := NewImageRules(map[string]interface{}{
			"src.io/a:v1": map[string]interface{}{
				"platforms": []interface{}{"linux/amd64"},
			},
		})
		assert.Error(t, err)
	})

	t.Run("invalid platform format rejected", func(t *testing.T) {
		_, err := NewImageRules(map[string]interface{}{
			"src.io/a:v1": map[string]interface{}{
				"dest":      "dst.io/a:v1",
				"platforms": []interface{}{"linux"},
			},
		})
		assert.Error(t, err)
	})
}

func TestManifestFilterMerge(t *testing.T) {
	global := ManifestFilter{
		OS:          []string{"linux"},
		Arch:        []string{"amd64"},
		SkipUnknown: boolPtr(true),
	}

	// Per-image platforms overrides global OS/Arch, inherits skip_unknown
	merged := global.Merge(ManifestFilter{
		Platforms: []string{"windows/amd64"},
	})
	assert.Equal(t, []string{"windows/amd64"}, merged.Platforms)
	assert.Empty(t, merged.OS)
	assert.Empty(t, merged.Arch)
	assert.True(t, merged.ShouldSkipUnknown())

	// Per-image skip_unknown=false overrides global true, inherits OS/Arch
	merged2 := global.Merge(ManifestFilter{
		SkipUnknown: boolPtr(false),
	})
	assert.Equal(t, []string{"linux"}, merged2.OS)
	assert.Equal(t, []string{"amd64"}, merged2.Arch)
	assert.False(t, merged2.ShouldSkipUnknown())

	// Per-image arch overrides global arch, inherits global os
	merged3 := global.Merge(ManifestFilter{
		Arch: []string{"arm64"},
	})
	assert.Equal(t, []string{"linux"}, merged3.OS)
	assert.Equal(t, []string{"arm64"}, merged3.Arch)
	assert.True(t, merged3.ShouldSkipUnknown())
}
