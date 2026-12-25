//go:build ngn_candidate

package engine

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
)

// The candidate build target supplies these files through a Go overlay.
//
//go:embed candidate_assets/net.nnue
var defaultNetBytes []byte

//go:embed candidate_assets/profile.txt
var candidateProfile string

// DefaultNetSHA256 is the digest of the embedded network file.
var DefaultNetSHA256 = fmt.Sprintf("%x", sha256.Sum256(defaultNetBytes))

const reportEmbeddedNetSHA256 = true

// DefaultNetBackend reports the embedded network's evaluator.
func DefaultNetBackend() (string, error) {
	net, err := LoadDefaultNet()
	if err != nil {
		return "", err
	}
	return net.backendName(), nil
}
