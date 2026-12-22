package cke

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var versionFile string

// Version represents the current CKE version.
var Version = strings.TrimSpace(versionFile)

// ConfigVersion represents the current configuration scheme
// of how CKE constructs its Kubernetes cluster.
const ConfigVersion = "2"
