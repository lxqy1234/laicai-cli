// Package version keeps build, Skill content and BI protocol versions independent.
package version

import (
	"regexp"
	"strconv"
	"strings"
)

const Protocol = "1.4.0"

// The Agent stamps these public values into a build before platform signing.
var (
	CLI      = "2.0.0-dev.4"
	Skills   = "2.0.0-dev.2"
	Sequence = "0"
)

// Only the production and numbered development/RC forms used by this project.
var valid = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})(?:-(dev|rc)\.(0|[1-9][0-9]{0,5}))?$`)

func Valid(s string) bool { return valid.MatchString(s) }

// Compare takes two validated versions. Stable follows rc, which follows dev.
func Compare(a, b string) int {
	x, y := valid.FindStringSubmatch(a), valid.FindStringSubmatch(b)
	for i := 1; i <= 5; i++ {
		if x[i] == y[i] {
			continue
		}
		if i == 4 {
			if x[i] == "" {
				return 1
			}
			if y[i] == "" {
				return -1
			}
			return strings.Compare(x[i], y[i])
		}
		l, _ := strconv.Atoi(x[i])
		r, _ := strconv.Atoi(y[i])
		return l - r
	}
	return 0
}
