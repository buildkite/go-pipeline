package jwkutil

import (
	"crypto/rand"
	"crypto/rsa"
	"testing"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
)

func TestKeyWeakness(t *testing.T) {
	t.Parallel()

	rsa2048, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey(rand.Reader, 2048) error = %v", err)
	}

	rsa3072, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatalf("rsa.GenerateKey(rand.Reader, 3072) error = %v", err)
	}

	cases := []struct {
		name string
		alg  jwa.KeyAlgorithm
		key  any
		want Weakness
	}{
		{"EdDSA", jwa.EdDSA(), nil, Weakened256BitCurve},
		{"ES256", jwa.ES256(), nil, Weakened256BitCurve},
		{"ES384", jwa.ES384(), nil, NotWeakened},
		{"ES512", jwa.ES512(), nil, NotWeakened},
		{"PS512 with a 2048-bit private key", jwa.PS512(), rsa2048, WeakenedSmallRSAKey},
		{"PS512 with a 2048-bit public key", jwa.PS512(), &rsa2048.PublicKey, WeakenedSmallRSAKey},
		{"RS256 with a 2048-bit key", jwa.RS256(), rsa2048, WeakenedSmallRSAKey},
		{"PS512 with a 3072-bit key", jwa.PS512(), rsa3072, NotWeakened},
		{"PS512 with an unknown key", jwa.PS512(), nil, NotWeakened},
		{"ML-DSA-65", jwa.MLDSA65(), nil, NotWeakened},
		{"ML-DSA-87", jwa.MLDSA87(), nil, NotWeakened},
		{"HS256", jwa.HS256(), nil, NotWeakened},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := KeyWeakness(tc.alg, tc.key); got != tc.want {
				t.Errorf("KeyWeakness(%v, %T) = %v, want %v", tc.alg, tc.key, got, tc.want)
			}
		})
	}
}

// TestNewKeyPairRSAIsNotWeakened checks that NewKeyPair generates RSA keys
// large enough not to be weakened.
func TestNewKeyPairRSAIsNotWeakened(t *testing.T) {
	t.Parallel()

	priv, _, err := NewKeyPair("test", jwa.PS512())
	if err != nil {
		t.Fatalf("NewKeyPair(%q, PS512) error = %v", "test", err)
	}

	key, _ := priv.Key(0)
	raw, err := jwk.Export[*rsa.PrivateKey](key)
	if err != nil {
		t.Fatalf("jwk.Export(key) error = %v", err)
	}

	if got := KeyWeakness(jwa.PS512(), raw); got != NotWeakened {
		t.Errorf("KeyWeakness(PS512, generated key) = %v, want %v", got, NotWeakened)
	}
}
