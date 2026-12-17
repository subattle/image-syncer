package sync

import (
	"fmt"
	"io"
	"strings"

	"github.com/AliyunContainerService/image-syncer/pkg/utils/types"
	"github.com/opencontainers/go-digest"

	"github.com/containers/image/v5/manifest"
	specsv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/tidwall/gjson"
)

type ManifestInfo struct {
	Obj    manifest.Manifest
	Digest *digest.Digest

	// (manifest.Manifest).Serialize() does not in general reproduce the original blob if this object was loaded from one,
	// even if no modifications were made! Non-list type image seems cannot use the result to push to dest
	// repo while it is a part of list-type image.
	Bytes []byte
}

// GenerateManifestObj returns a new manifest object along with its byte serialization, and a sub manifest object array,
// and a digest array of sub manifests for list-type manifests.
// For list type manifest, the origin manifest info might be modified because of platform filters, and a nil manifest
// object will be returned if no sub manifest need to transport.
// For non-list type manifests, which doesn't match the filters, a nil manifest object will be returned.
func GenerateManifestObj(manifestBytes []byte, manifestType string, filter types.ManifestFilter,
	i *ImageSource, isSubManifest bool) (interface{}, []byte, []*ManifestInfo, error) {

	switch manifestType {
	case manifest.DockerV2Schema2MediaType:
		manifestObj, err := manifest.Schema2FromManifest(manifestBytes)
		if err != nil {
			return nil, nil, nil, err
		}

		// platform info stored in config blob
		if !isSubManifest && filter.HasPlatformFilters() && manifestObj.ConfigInfo().Digest != "" {
			blob, _, err := i.GetABlob(manifestObj.ConfigInfo())
			if err != nil {
				return nil, nil, nil, err
			}
			defer blob.Close()
			bytes, err := io.ReadAll(blob)
			if err != nil {
				return nil, nil, nil, err
			}
			results := gjson.GetManyBytes(bytes, "architecture", "os", "variant")

			if !platformValidate(filter,
				&manifest.Schema2PlatformSpec{
					Architecture: results[0].String(),
					OS:           results[1].String(),
					Variant:      results[2].String(),
				}) {
				return nil, nil, nil, nil
			}
		}

		return manifestObj, manifestBytes, nil, nil
	case manifest.DockerV2Schema1MediaType, manifest.DockerV2Schema1SignedMediaType:
		manifestObj, err := manifest.Schema1FromManifest(manifestBytes)
		if err != nil {
			return nil, nil, nil, err
		}

		// v1 only support architecture and this field is for information purposes and not currently used by the engine.
		if !isSubManifest && !platformValidate(filter,
			&manifest.Schema2PlatformSpec{Architecture: manifestObj.Architecture}) {
			return nil, nil, nil, nil
		}

		return manifestObj, manifestBytes, nil, nil
	case specsv1.MediaTypeImageManifest:
		manifestObj, err := manifest.OCI1FromManifest(manifestBytes)
		if err != nil {
			return nil, nil, nil, err
		}

		if !isSubManifest && filter.HasPlatformFilters() && manifestObj.ConfigInfo().Digest != "" {
			blob, _, err := i.GetABlob(manifestObj.ConfigInfo())
			if err != nil {
				return nil, nil, nil, err
			}
			defer blob.Close()
			bytes, err := io.ReadAll(blob)
			if err != nil {
				return nil, nil, nil, err
			}
			results := gjson.GetManyBytes(bytes, "architecture", "os", "variant")

			if !platformValidate(filter,
				&manifest.Schema2PlatformSpec{
					Architecture: results[0].String(),
					OS:           results[1].String(),
					Variant:      results[2].String(),
				}) {
				return nil, nil, nil, nil
			}
		}

		return manifestObj, manifestBytes, nil, nil
	case manifest.DockerV2ListMediaType:
		var subManifestInfoSlice []*ManifestInfo

		manifestSchemaListObj, err := manifest.Schema2ListFromManifest(manifestBytes)
		if err != nil {
			return nil, nil, nil, err
		}

		var filteredDescriptors []manifest.Schema2ManifestDescriptor

		for _, manifestDescriptorElem := range manifestSchemaListObj.Manifests {
			if filter.ShouldSkipUnknown() && isUnknownManifest(&manifestDescriptorElem.Platform, nil) {
				continue
			}

			// select platform/os/arch
			if !platformValidate(filter, &manifestDescriptorElem.Platform) {
				continue
			}

			filteredDescriptors = append(filteredDescriptors, manifestDescriptorElem)
			mfstBytes, mfstType, err := i.source.GetManifest(i.ctx, &manifestDescriptorElem.Digest)
			if err != nil {
				return nil, nil, nil, err
			}

			//TODO: will the sub manifest be list-type?
			subManifest, _, _, err := GenerateManifestObj(mfstBytes, mfstType,
				filter, i, true)
			if err != nil {
				return nil, nil, nil, err
			}

			if subManifest != nil {
				mfstObj, ok := subManifest.(manifest.Manifest)
				if !ok {
					return nil, nil, nil, fmt.Errorf("unexpected non-image sub manifest type: %v", mfstType)
				}
				digestCopy := manifestDescriptorElem.Digest
				subManifestInfoSlice = append(subManifestInfoSlice, &ManifestInfo{
					Obj:    mfstObj,
					Digest: &digestCopy,
					Bytes:  mfstBytes,
				})
			}
		}

		// no sub manifests need to transport
		if len(filteredDescriptors) == 0 {
			return nil, nil, nil, nil
		}

		// return a new Schema2List only when filtered
		if len(filteredDescriptors) != len(manifestSchemaListObj.Manifests) {
			manifestSchemaListObj.Manifests = filteredDescriptors
			newManifestBytes, err := manifestSchemaListObj.Serialize()
			if err != nil {
				return nil, nil, nil, err
			}
			return manifestSchemaListObj, newManifestBytes, subManifestInfoSlice, nil
		}

		return manifestSchemaListObj, manifestBytes, subManifestInfoSlice, nil
	case specsv1.MediaTypeImageIndex:
		var subManifestInfoSlice []*ManifestInfo

		ociIndexesObj, err := manifest.OCI1IndexFromManifest(manifestBytes)
		if err != nil {
			return nil, nil, nil, err
		}

		var filteredDescriptors []specsv1.Descriptor

		for _, descriptor := range ociIndexesObj.Manifests {
			var platform *manifest.Schema2PlatformSpec
			if descriptor.Platform != nil {
				platform = &manifest.Schema2PlatformSpec{
					Architecture: descriptor.Platform.Architecture,
					OS:           descriptor.Platform.OS,
					OSVersion:    descriptor.Platform.OSVersion,
					Variant:      descriptor.Platform.Variant,
				}
			}

			if filter.ShouldSkipUnknown() && isUnknownManifest(platform, descriptor.Annotations) {
				continue
			}

			// select platform/os/arch
			if !platformValidate(filter, platform) {
				continue
			}

			filteredDescriptors = append(filteredDescriptors, descriptor)

			mfstBytes, mfstType, innerErr := i.source.GetManifest(i.ctx, &descriptor.Digest)
			if innerErr != nil {
				return nil, nil, nil, innerErr
			}

			//TODO: will the sub manifest be list-type?
			subManifest, _, _, innerErr := GenerateManifestObj(mfstBytes, mfstType,
				filter, i, true)
			if innerErr != nil {
				return nil, nil, nil, innerErr
			}

			if subManifest != nil {
				mfstObj, ok := subManifest.(manifest.Manifest)
				if !ok {
					return nil, nil, nil, fmt.Errorf("unexpected non-image sub manifest type: %v", mfstType)
				}
				digestCopy := descriptor.Digest
				subManifestInfoSlice = append(subManifestInfoSlice, &ManifestInfo{
					Obj:    mfstObj,
					Digest: &digestCopy,
					Bytes:  mfstBytes,
				})
			}
		}

		// no sub manifests need to transport
		if len(filteredDescriptors) == 0 {
			return nil, nil, nil, nil
		}

		// return a new OCI index only when filtered
		if len(filteredDescriptors) != len(ociIndexesObj.Manifests) {
			ociIndexesObj.Manifests = filteredDescriptors
			newManifestBytes, err := ociIndexesObj.Serialize()
			if err != nil {
				return nil, nil, nil, err
			}
			return ociIndexesObj, newManifestBytes, subManifestInfoSlice, nil
		}

		return ociIndexesObj, manifestBytes, subManifestInfoSlice, nil
	default:
		return nil, nil, nil, fmt.Errorf("unsupported manifest type: %v", manifestType)
	}
}

// isUnknownManifest returns true if the manifest descriptor represents an attestation manifest
// or has missing/unknown OS or architecture.
func isUnknownManifest(platform *manifest.Schema2PlatformSpec, annotations map[string]string) bool {
	if annotations["vnd.docker.reference.type"] == "attestation-manifest" {
		return true
	}
	if platform == nil {
		return true
	}
	if platform.OS == "" || strings.EqualFold(platform.OS, "unknown") {
		return true
	}
	if platform.Architecture == "" || strings.EqualFold(platform.Architecture, "unknown") {
		return true
	}
	return false
}

// compare first:second to pat, second is optional
func colonMatch(pat string, first string, second string) bool {
	if first == "" || strings.Index(pat, first) != 0 {
		return false
	}

	return len(first) == len(pat) || (pat[len(first)] == ':' && pat[len(first)+1:] == second)
}

// platformSpecMatch matches a platform specification like "linux/amd64", "linux/arm/v7",
// "linux/arm:v7", or "windows:10.0.17763/amd64".
func platformSpecMatch(spec string, platform *manifest.Schema2PlatformSpec) bool {
	if platform == nil || platform.OS == "" || platform.Architecture == "" {
		return false
	}

	parts := strings.Split(strings.TrimSpace(spec), "/")
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}

	osSpec := strings.TrimSpace(parts[0])
	archSpec := strings.TrimSpace(parts[1])
	if len(parts) == 3 {
		archSpec = archSpec + ":" + strings.TrimSpace(parts[2])
	}

	return colonMatch(osSpec, platform.OS, platform.OSVersion) &&
		colonMatch(archSpec, platform.Architecture, platform.Variant)
}

// Match platform selector according to the source image and its platform.
// If platform.OS is not specified, the manifest will never be filtered by OS list, the same with platform.Architecture.
func platformValidate(filter types.ManifestFilter, platform *manifest.Schema2PlatformSpec) bool {
	if platform == nil {
		return !filter.HasPlatformFilters()
	}

	if len(filter.Platforms) != 0 {
		matched := false
		for _, p := range filter.Platforms {
			if platformSpecMatch(p, platform) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	osMatched := true
	archMatched := true

	if len(filter.OS) != 0 && platform.OS != "" {
		osMatched = false
		for _, o := range filter.OS {
			// match os:osversion
			if colonMatch(o, platform.OS, platform.OSVersion) {
				osMatched = true
			}
		}
	}

	if len(filter.Arch) != 0 && platform.Architecture != "" {
		archMatched = false
		for _, a := range filter.Arch {
			// match architecture:variant
			if colonMatch(a, platform.Architecture, platform.Variant) {
				archMatched = true
			}
		}
	}

	return osMatched && archMatched
}
