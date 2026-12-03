package signature

import (
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"fmt"
	"slices"

	"github.com/buildkite/go-pipeline/jwkutil"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
)

// jwx's built-in ML-DSA signer only accepts a *mldsa.PrivateKey or a jwk.Key,
// so it can't sign with a key held behind a crypto.Signer, such as a KMS key.
// This wraps it to hand other crypto.Signers the JWS signing input directly.
func init() {
	for _, alg := range jwkutil.ValidAKPAlgorithms {
		builtin, err := jws.SignerFor(alg)
		if err != nil {
			panic(fmt.Sprintf("looking up jws signer for %s: %v", alg, err))
		}

		if err := jws.RegisterSigner(alg, mldsaSigner{builtin: builtin}); err != nil {
			panic(fmt.Sprintf("registering jws signer for %s: %v", alg, err))
		}
	}
}

type mldsaSigner struct{ builtin jws.Signer }

func (s mldsaSigner) Sign(key any, payload []byte) ([]byte, error) {
	switch key := key.(type) {
	case jwk.Key, *mldsa.PrivateKey:
		return s.builtin.Sign(key, payload)
	case crypto.Signer:
		// crypto.Hash(0) asks the signer to sign the message itself, as
		// ML-DSA does, rather than a digest of it.
		return key.Sign(rand.Reader, payload, crypto.Hash(0))
	default:
		return s.builtin.Sign(key, payload)
	}
}

// isMLDSA reports whether alg is one of the ML-DSA algorithms we support.
func isMLDSA(alg jwa.KeyAlgorithm) bool {
	return slices.ContainsFunc(jwkutil.ValidAKPAlgorithms, func(a jwa.SignatureAlgorithm) bool {
		return a.String() == alg.String()
	})
}
