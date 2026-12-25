//go:build !ngn_candidate

package engine

import _ "embed"

// DefaultNetSHA256 is the digest of the embedded network file.
const DefaultNetSHA256 = "b8ba4c8d0a9763d6430ca15806c389a2cf542f29bc4723a20f3ad4377f82dcb4"

const reportEmbeddedNetSHA256 = false
const candidateProfile = ""

//go:embed nets/ngn-h768-b8ba4c8d.nnue
var defaultNetBytes []byte

// DefaultNetBackend reports the embedded network's evaluator.
func DefaultNetBackend() (string, error) { return EvaluatorBackendNGNN3Name, nil }
