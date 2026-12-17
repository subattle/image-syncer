package types

import (
	"fmt"
	"strings"
)

// ManifestFilter controls which manifests/platforms are selected for synchronization.
type ManifestFilter struct {
	Platforms   []string `json:"platforms,omitempty" yaml:"platforms,omitempty"`
	OS          []string `json:"os,omitempty" yaml:"os,omitempty"`
	Arch        []string `json:"arch,omitempty" yaml:"arch,omitempty"`
	SkipUnknown *bool    `json:"skip_unknown,omitempty" yaml:"skip_unknown,omitempty"`
}

// Validate checks that platform specifications in the filter are well-formed.
func (f ManifestFilter) Validate() error {
	for _, p := range f.Platforms {
		parts := strings.Split(strings.TrimSpace(p), "/")
		if len(parts) < 2 || len(parts) > 3 {
			return fmt.Errorf("invalid platform %q: expected format os/arch or os/arch/variant", p)
		}
		for _, part := range parts {
			if strings.TrimSpace(part) == "" {
				return fmt.Errorf("invalid platform %q: empty segment", p)
			}
		}
	}
	return nil
}

// ShouldSkipUnknown returns whether unknown/empty platform and attestation manifests should be skipped.
func (f ManifestFilter) ShouldSkipUnknown() bool {
	return f.SkipUnknown != nil && *f.SkipUnknown
}

// HasPlatformFilters returns true if any platform, OS, or architecture filter is set.
func (f ManifestFilter) HasPlatformFilters() bool {
	return len(f.Platforms) > 0 || len(f.OS) > 0 || len(f.Arch) > 0
}

// Merge returns a new ManifestFilter by applying override on top of f.
// Setting Platforms in override replaces inherited OS/Arch unless override also specifies them,
// and setting OS or Arch in override clears inherited Platforms.
func (f ManifestFilter) Merge(override ManifestFilter) ManifestFilter {
	res := ManifestFilter{
		SkipUnknown: f.SkipUnknown,
	}

	if override.SkipUnknown != nil {
		res.SkipUnknown = override.SkipUnknown
	}

	switch {
	case len(override.Platforms) > 0:
		res.Platforms = override.Platforms
		res.OS = override.OS
		res.Arch = override.Arch
	case len(override.OS) > 0 || len(override.Arch) > 0:
		if len(override.OS) > 0 {
			res.OS = override.OS
		} else {
			res.OS = f.OS
		}
		if len(override.Arch) > 0 {
			res.Arch = override.Arch
		} else {
			res.Arch = f.Arch
		}
	default:
		res.Platforms = f.Platforms
		res.OS = f.OS
		res.Arch = f.Arch
	}

	return res
}
