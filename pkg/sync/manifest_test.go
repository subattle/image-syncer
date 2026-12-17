package sync

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	utiltypes "github.com/AliyunContainerService/image-syncer/pkg/utils/types"
	"github.com/containers/image/v5/manifest"
	"github.com/containers/image/v5/types"
	"github.com/opencontainers/go-digest"
	specsv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeImageSource struct {
	types.ImageSource
	manifests map[digest.Digest]struct {
		bytes     []byte
		mediaType string
		err       error
	}
	blobs map[digest.Digest][]byte
}

func (f *fakeImageSource) GetManifest(_ context.Context, instanceDigest *digest.Digest) ([]byte, string, error) {
	if instanceDigest == nil {
		return nil, "", errors.New("unexpected nil digest")
	}
	entry, ok := f.manifests[*instanceDigest]
	if !ok {
		return nil, "", errors.New("manifest not found")
	}
	return entry.bytes, entry.mediaType, entry.err
}

func (f *fakeImageSource) GetBlob(_ context.Context, info types.BlobInfo, _ types.BlobInfoCache) (io.ReadCloser, int64, error) {
	b, ok := f.blobs[info.Digest]
	if !ok {
		return nil, -1, errors.New("blob not found")
	}
	return io.NopCloser(strings.NewReader(string(b))), int64(len(b)), nil
}

func mustSchema2Manifest(t *testing.T, configDigest digest.Digest) []byte {
	t.Helper()
	b, err := json.Marshal(manifest.Schema2{
		SchemaVersion: 2,
		MediaType:     manifest.DockerV2Schema2MediaType,
		ConfigDescriptor: manifest.Schema2Descriptor{
			MediaType: manifest.DockerV2Schema2ConfigMediaType,
			Size:      10,
			Digest:    configDigest,
		},
		LayersDescriptors: []manifest.Schema2Descriptor{},
	})
	require.NoError(t, err)
	return b
}

func mustOCI1Manifest(t *testing.T, configDigest digest.Digest) []byte {
	t.Helper()
	b, err := json.Marshal(specsv1.Manifest{
		MediaType: specsv1.MediaTypeImageManifest,
		Config: specsv1.Descriptor{
			MediaType: specsv1.MediaTypeImageConfig,
			Size:      10,
			Digest:    configDigest,
		},
	})
	require.NoError(t, err)
	return b
}

func TestGenerateManifestObjOCIImageIndexSkipUnknownAndNilPlatform(t *testing.T) {
	amd64Digest := digest.FromString("amd64-manifest")
	arm64Digest := digest.FromString("arm64-manifest")
	attestDigest := digest.FromString("attest-manifest")
	nilPlatformDigest := digest.FromString("nil-platform-manifest")

	amd64Config := digest.FromString("amd64-config")
	arm64Config := digest.FromString("arm64-config")
	attestConfig := digest.FromString("attest-config")

	amd64Bytes := mustSchema2Manifest(t, amd64Config)
	arm64Bytes := mustOCI1Manifest(t, arm64Config)
	attestBytes := mustOCI1Manifest(t, attestConfig)

	index := specsv1.Index{
		MediaType: specsv1.MediaTypeImageIndex,
		Manifests: []specsv1.Descriptor{
			{
				MediaType: manifest.DockerV2Schema2MediaType,
				Digest:    amd64Digest,
				Platform:  &specsv1.Platform{OS: "linux", Architecture: "amd64"},
			},
			{
				MediaType: specsv1.MediaTypeImageManifest,
				Digest:    arm64Digest,
				Platform:  &specsv1.Platform{OS: "linux", Architecture: "arm64"},
			},
			{
				MediaType: specsv1.MediaTypeImageManifest,
				Digest:    attestDigest,
				Platform:  &specsv1.Platform{OS: "unknown", Architecture: "unknown"},
				Annotations: map[string]string{
					"vnd.docker.reference.type": "attestation-manifest",
				},
			},
			{
				MediaType: specsv1.MediaTypeImageManifest,
				Digest:    nilPlatformDigest,
				Platform:  nil,
			},
		},
	}
	indexBytes, err := json.Marshal(index)
	require.NoError(t, err)

	src := &ImageSource{
		ctx: context.Background(),
		source: &fakeImageSource{
			manifests: map[digest.Digest]struct {
				bytes     []byte
				mediaType string
				err       error
			}{
				amd64Digest:       {bytes: amd64Bytes, mediaType: manifest.DockerV2Schema2MediaType},
				arm64Digest:       {bytes: arm64Bytes, mediaType: specsv1.MediaTypeImageManifest},
				attestDigest:      {bytes: attestBytes, mediaType: specsv1.MediaTypeImageManifest},
				nilPlatformDigest: {bytes: attestBytes, mediaType: specsv1.MediaTypeImageManifest},
			},
		},
	}

	t.Run("skipUnknownManifest filters unknown and nil platform", func(t *testing.T) {
		skip := true
		obj, outBytes, subInfos, err := GenerateManifestObj(indexBytes, specsv1.MediaTypeImageIndex,
			utiltypes.ManifestFilter{SkipUnknown: &skip}, src, false)
		require.NoError(t, err)
		require.NotNil(t, obj)
		assert.Len(t, subInfos, 2)
		assert.Equal(t, amd64Digest, *subInfos[0].Digest)
		assert.Equal(t, arm64Digest, *subInfos[1].Digest)

		parsed, err := manifest.OCI1IndexFromManifest(outBytes)
		require.NoError(t, err)
		assert.Len(t, parsed.Manifests, 2)
	})

	t.Run("platforms list selects exact os/arch pairs and ignores unknown/nil", func(t *testing.T) {
		obj, outBytes, subInfos, err := GenerateManifestObj(indexBytes, specsv1.MediaTypeImageIndex,
			utiltypes.ManifestFilter{Platforms: []string{"linux/arm64"}}, src, false)
		require.NoError(t, err)
		require.NotNil(t, obj)
		require.Len(t, subInfos, 1)
		assert.Equal(t, arm64Digest, *subInfos[0].Digest)

		parsed, err := manifest.OCI1IndexFromManifest(outBytes)
		require.NoError(t, err)
		assert.Len(t, parsed.Manifests, 1)
	})

	t.Run("os/arch filter does not panic on nil platform and does not swap os/arch", func(t *testing.T) {
		obj, outBytes, subInfos, err := GenerateManifestObj(indexBytes, specsv1.MediaTypeImageIndex,
			utiltypes.ManifestFilter{OS: []string{"linux"}, Arch: []string{"amd64"}}, src, false)
		require.NoError(t, err)
		require.NotNil(t, obj)
		require.Len(t, subInfos, 1)
		assert.Equal(t, amd64Digest, *subInfos[0].Digest)

		parsed, err := manifest.OCI1IndexFromManifest(outBytes)
		require.NoError(t, err)
		assert.Len(t, parsed.Manifests, 1)
	})

	t.Run("no filters keeps all manifests and preserves original bytes", func(t *testing.T) {
		obj, outBytes, subInfos, err := GenerateManifestObj(indexBytes, specsv1.MediaTypeImageIndex,
			utiltypes.ManifestFilter{}, src, false)
		require.NoError(t, err)
		require.NotNil(t, obj)
		assert.Len(t, subInfos, 4)
		assert.Equal(t, indexBytes, outBytes)
	})

	t.Run("sub manifest error is propagated", func(t *testing.T) {
		badSrc := &ImageSource{
			ctx: context.Background(),
			source: &fakeImageSource{
				manifests: map[digest.Digest]struct {
					bytes     []byte
					mediaType string
					err       error
				}{
					amd64Digest: {bytes: []byte("not-json"), mediaType: manifest.DockerV2Schema2MediaType},
				},
			},
		}
		_, _, _, err := GenerateManifestObj(indexBytes, specsv1.MediaTypeImageIndex,
			utiltypes.ManifestFilter{OS: []string{"linux"}, Arch: []string{"amd64"}}, badSrc, false)
		assert.Error(t, err)
	})
}

func TestGenerateManifestObjDockerListSkipUnknown(t *testing.T) {
	amd64Digest := digest.FromString("docker-amd64")
	armv7Digest := digest.FromString("docker-armv7")
	unknownDigest := digest.FromString("docker-unknown")

	amd64Bytes := mustSchema2Manifest(t, digest.FromString("cfg1"))
	armv7Bytes := mustSchema2Manifest(t, digest.FromString("cfg2"))
	unknownBytes := mustSchema2Manifest(t, digest.FromString("cfg3"))

	list := manifest.Schema2List{
		SchemaVersion: 2,
		MediaType:     manifest.DockerV2ListMediaType,
		Manifests: []manifest.Schema2ManifestDescriptor{
			{
				Schema2Descriptor: manifest.Schema2Descriptor{
					MediaType: manifest.DockerV2Schema2MediaType,
					Digest:    amd64Digest,
				},
				Platform: manifest.Schema2PlatformSpec{OS: "linux", Architecture: "amd64"},
			},
			{
				Schema2Descriptor: manifest.Schema2Descriptor{
					MediaType: manifest.DockerV2Schema2MediaType,
					Digest:    armv7Digest,
				},
				Platform: manifest.Schema2PlatformSpec{OS: "linux", Architecture: "arm", Variant: "v7"},
			},
			{
				Schema2Descriptor: manifest.Schema2Descriptor{
					MediaType: manifest.DockerV2Schema2MediaType,
					Digest:    unknownDigest,
				},
				Platform: manifest.Schema2PlatformSpec{OS: "unknown", Architecture: "unknown"},
			},
		},
	}
	listBytes, err := json.Marshal(list)
	require.NoError(t, err)

	src := &ImageSource{
		ctx: context.Background(),
		source: &fakeImageSource{
			manifests: map[digest.Digest]struct {
				bytes     []byte
				mediaType string
				err       error
			}{
				amd64Digest:   {bytes: amd64Bytes, mediaType: manifest.DockerV2Schema2MediaType},
				armv7Digest:   {bytes: armv7Bytes, mediaType: manifest.DockerV2Schema2MediaType},
				unknownDigest: {bytes: unknownBytes, mediaType: manifest.DockerV2Schema2MediaType},
			},
		},
	}

	skip := true
	obj, outBytes, subInfos, err := GenerateManifestObj(listBytes, manifest.DockerV2ListMediaType,
		utiltypes.ManifestFilter{SkipUnknown: &skip}, src, false)
	require.NoError(t, err)
	require.NotNil(t, obj)
	require.Len(t, subInfos, 2)
	assert.Equal(t, amd64Digest, *subInfos[0].Digest)
	assert.Equal(t, armv7Digest, *subInfos[1].Digest)

	parsed, err := manifest.Schema2ListFromManifest(outBytes)
	require.NoError(t, err)
	assert.Len(t, parsed.Manifests, 2)

	// Select specifically linux/arm/v7 using platform spec
	obj2, outBytes2, subInfos2, err := GenerateManifestObj(listBytes, manifest.DockerV2ListMediaType,
		utiltypes.ManifestFilter{Platforms: []string{"linux/arm/v7"}}, src, false)
	require.NoError(t, err)
	require.NotNil(t, obj2)
	require.Len(t, subInfos2, 1)
	assert.Equal(t, armv7Digest, *subInfos2[0].Digest)

	parsed2, err := manifest.Schema2ListFromManifest(outBytes2)
	require.NoError(t, err)
	assert.Len(t, parsed2.Manifests, 1)
	assert.Equal(t, armv7Digest, parsed2.Manifests[0].Digest)
}
