package clientversion

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var rawVersion string

func String() string {
	return strings.TrimSpace(rawVersion)
}
