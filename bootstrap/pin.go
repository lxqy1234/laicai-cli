// Package bootstrap shares the pinned key and target list with the npm launcher.
package bootstrap

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed release.pub
var ReleaseKey string

//go:embed package.json
var packageJSON []byte

// CLI 2.0.x rejects even a correctly signed manifest containing Linux.
// Keep its existing channel intact and sign a separate Linux manifest.
var channels = sync.OnceValue(func() map[string]string {
	var pkg struct {
		Platforms map[string]struct{ Platform, Manifest string } `json:"laicaiPlatforms"`
	}
	if err := json.Unmarshal(packageJSON, &pkg); err != nil {
		panic(err) // malformed embedded package, never downloaded configuration
	}
	out := make(map[string]string, len(pkg.Platforms))
	for _, target := range pkg.Platforms {
		out[target.Platform] = target.Manifest
	}
	return out
})

// ManifestName is empty for unsupported targets. Inclusion here alone does
// not open a platform: a valid signature and a matching artifact are required.
func ManifestName(platform string) string { return channels()[platform] }
