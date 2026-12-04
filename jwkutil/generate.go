package jwkutil

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"fmt"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
)

const symmetricKeyLength = 2048

// NewKeyPair generates a new key pair for the given algorithm and gives it the kid specified in
// `keyID`. The returned key sets contain the public and private keys and an error in that order.
func NewKeyPair(keyID string, alg jwa.SignatureAlgorithm) (jwk.Set, jwk.Set, error) {
	switch alg {
	case jwa.HS512():
		key := make([]byte, symmetricKeyLength)
		_, err := rand.Read(key)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to generate symmetric key: reading from crypto/rand: %w", err)
		}

		return newSymmetricKeyPair(keyID, key, alg)

	case jwa.ES512():
		return newECKeyPair(keyID, alg, elliptic.P521())

	case jwa.PS512():
		return newRSAKeyPair(keyID, alg)

	case jwa.EdDSA():
		return newEdwardsKeyPair(keyID, alg)

	case jwa.MLDSA65():
		return newMLDSAKeyPair(keyID, alg, mldsa.MLDSA65())

	case jwa.MLDSA87():
		return newMLDSAKeyPair(keyID, alg, mldsa.MLDSA87())

	default:
		return nil, nil, fmt.Errorf("unsupported algorithm: %s", alg)
	}
}

// NewSymmetricKeyPairFromString creates a symmetric key pair from the given key string and gives it
// the kid specified in `keyID`. Both returned jwk.Set values are the same symmetric key.
func NewSymmetricKeyPairFromString(id, key string, alg jwa.SignatureAlgorithm) (jwk.Set, jwk.Set, error) {
	return newSymmetricKeyPair(id, []byte(key), alg)
}

func newSymmetricKeyPair(id string, key []byte, alg jwa.SignatureAlgorithm) (jwk.Set, jwk.Set, error) {
	skey, err := jwk.Import[jwk.Key](key)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create symmetric key: %s", err)
	}

	err = setAll(skey, map[string]interface{}{
		jwk.AlgorithmKey: alg,
		jwk.KeyUsageKey:  jwk.ForSignature,
		jwk.KeyIDKey:     id,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to set key attributes: %s", err)
	}

	set := jwk.NewSet()
	if err := set.AddKey(skey); err != nil {
		return nil, nil, fmt.Errorf("failed to add key to set: %s", err)
	}

	return set, set, err
}

func newRSAKeyPair(id string, alg jwa.SignatureAlgorithm) (jwk.Set, jwk.Set, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate RSA private key: %s", err)
	}

	return newKeyPair(id, alg, priv)
}

func newECKeyPair(id string, alg jwa.SignatureAlgorithm, crv elliptic.Curve) (jwk.Set, jwk.Set, error) {

	priv, err := ecdsa.GenerateKey(crv, rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate EC private key: %s", err)
	}

	return newKeyPair(id, alg, priv)
}

func newEdwardsKeyPair(id string, alg jwa.SignatureAlgorithm) (jwk.Set, jwk.Set, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate Edwards private key: %s", err)
	}

	return newKeyPair(id, alg, priv)
}

func newMLDSAKeyPair(id string, alg jwa.SignatureAlgorithm, params mldsa.Parameters) (jwk.Set, jwk.Set, error) {
	priv, err := mldsa.GenerateKey(params)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate ML-DSA private key: %s", err)
	}

	return newKeyPair(id, alg, priv)
}

func newKeyPair(id string, alg jwa.SignatureAlgorithm, privKey any) (jwk.Set, jwk.Set, error) {
	privJWK, err := jwk.Import[jwk.Key](privKey)
	if err != nil {
		return nil, nil, fmt.Errorf("jwk.Import(%v) error = %v", privKey, err)
	}

	err = setAll(privJWK, map[string]interface{}{
		jwk.AlgorithmKey: alg,
		jwk.KeyIDKey:     id,
		jwk.KeyUsageKey:  jwk.ForSignature,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to set key attributes: %s", err)
	}

	pubJWK, err := jwk.PublicKeyOf(privJWK)
	if err != nil {
		return nil, nil, fmt.Errorf("jwk.PublicKeyOf(%v) error = %v", privJWK, err)
	}

	pubSet := jwk.NewSet()
	if err := pubSet.AddKey(pubJWK); err != nil {
		return nil, nil, fmt.Errorf("failed to add public key to set: %s", err)
	}

	privSet := jwk.NewSet()
	if err := privSet.AddKey(privJWK); err != nil {
		return nil, nil, fmt.Errorf("failed to add private key to set: %s", err)
	}

	return privSet, pubSet, nil
}

func setAll(key jwk.Key, values map[string]interface{}) error {
	for k, v := range values {
		if err := key.Set(k, v); err != nil {
			return fmt.Errorf("failed to set %s: %s", k, err)
		}
	}

	return nil
}
