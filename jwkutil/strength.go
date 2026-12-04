package jwkutil

import (
	"crypto"
	"crypto/rsa"

	"github.com/lestrrat-go/jwx/v4/jwa"
)

// MinRSAKeyBits is the smallest RSA key size that's still considered sound.
const MinRSAKeyBits = 3072

// Weakness is why recent advances in cryptanalysis may have significantly
// weakened a signing key, if they have.
type Weakness int

const (
	// NotWeakened covers everything else, including classical algorithms
	// that aren't quantum-resistant but aren't known to be weakened today.
	NotWeakened Weakness = iota

	// Weakened256BitCurve is EdDSA (Ed25519) or ES256 (P-256).
	Weakened256BitCurve

	// WeakenedSmallRSAKey is an RSA key smaller than MinRSAKeyBits.
	WeakenedSmallRSAKey
)

// KeyWeakness reports whether, and why, recent advances in cryptanalysis may
// have significantly weakened a signing algorithm, or for RSA, a key of that
// size. key can be any raw public or private key, or a crypto.Signer, and is
// only used to read the size of RSA keys.
func KeyWeakness(alg jwa.KeyAlgorithm, key any) Weakness {
	switch alg.String() {
	case jwa.EdDSA().String(), jwa.ES256().String():
		return Weakened256BitCurve

	case jwa.RS256().String(), jwa.RS384().String(), jwa.RS512().String(),
		jwa.PS256().String(), jwa.PS384().String(), jwa.PS512().String():
		if signer, ok := key.(interface{ Public() crypto.PublicKey }); ok {
			key = signer.Public()
		}

		if pub, ok := key.(*rsa.PublicKey); ok && pub.Size()*8 < MinRSAKeyBits {
			return WeakenedSmallRSAKey
		}
	}

	return NotWeakened
}
