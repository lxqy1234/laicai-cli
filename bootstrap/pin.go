// Package bootstrap shares one pinned verification key with the npm launcher.
package bootstrap

import _ "embed"

//go:embed release.pub
var ReleaseKey string
