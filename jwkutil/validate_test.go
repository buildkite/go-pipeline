package jwkutil

import (
	"testing"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
)

func TestValidateJWKDisallows(t *testing.T) {
	t.Parallel()

	globallyDisallowed := concat([]jwa.SignatureAlgorithm{
		jwa.NewSignatureAlgorithm("none"),
		jwa.NewSignatureAlgorithm("foo"),
		jwa.NewSignatureAlgorithm("bar"),
		jwa.NewSignatureAlgorithm("baz"),
	}, UnsupportedAlgorithms)

	cases := []struct {
		name           string
		key            jwk.Key
		allowedAlgs    []jwa.SignatureAlgorithm
		disallowedAlgs []jwa.SignatureAlgorithm
	}{
		{
			name:        "RSA only allows PS512",
			key:         newRSAJWK(t),
			allowedAlgs: ValidRSAAlgorithms,
			disallowedAlgs: concat(
				[]jwa.SignatureAlgorithm{jwa.RS256(), jwa.RS384(), jwa.RS512()}, // Specific to RSA, these are possible but we choose not to support them
				[]jwa.SignatureAlgorithm{jwa.PS256(), jwa.PS384()},              // We only allow 512 bit keys
				globallyDisallowed,
				ValidECAlgorithms,
				ValidOKPAlgorithms,
				ValidAKPAlgorithms,
			),
		},
		{
			name:        "EC only allows ES512",
			key:         newECJWK(t),
			allowedAlgs: ValidECAlgorithms,
			disallowedAlgs: concat(
				[]jwa.SignatureAlgorithm{jwa.ES256(), jwa.ES384()}, // We only allow 512 bit keys
				globallyDisallowed,
				ValidRSAAlgorithms,
				ValidOKPAlgorithms,
				ValidAKPAlgorithms,
			),
		},
		{
			name:        "OKP only allows EdDSA",
			key:         newOKPJWK(t),
			allowedAlgs: ValidOKPAlgorithms,
			disallowedAlgs: concat(
				globallyDisallowed,
				ValidRSAAlgorithms,
				ValidECAlgorithms,
				ValidAKPAlgorithms,
			),
		},
		{
			name:        "AKP only allows ML-DSA-65 and ML-DSA-87",
			key:         newAKPJWK(t),
			allowedAlgs: ValidAKPAlgorithms,
			disallowedAlgs: concat(
				globallyDisallowed,
				ValidRSAAlgorithms,
				ValidECAlgorithms,
				ValidOKPAlgorithms,
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for _, alg := range tc.allowedAlgs {
				err := tc.key.Set(jwk.AlgorithmKey, alg)
				if err != nil {
					t.Fatalf("key.Set(%v, %v) error = %v", jwk.AlgorithmKey, alg, err)
				}

				err = Validate(tc.key)
				if err != nil {
					alg, _ := tc.key.Algorithm()
					t.Errorf("Validate({keyType: %s, alg: %s}) error = %v", tc.key.KeyType(), alg, err)
				}
			}

			for _, alg := range tc.disallowedAlgs {
				err := tc.key.Set(jwk.AlgorithmKey, alg)
				if err != nil {
					t.Fatalf("key.Set(%v, %v) error = %v", jwk.AlgorithmKey, alg, err)
				}

				err = Validate(tc.key)
				if err == nil {
					alg, _ := tc.key.Algorithm()
					t.Errorf("Validate({keyType: %s, alg: %s}) expected error, got nil", tc.key.KeyType(), alg)
				}
			}
		})
	}
}
