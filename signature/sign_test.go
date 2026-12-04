package signature

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/buildkite/go-pipeline"
	"github.com/buildkite/go-pipeline/jwkutil"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
)

const (
	keyID             = "chartreuse" // chosen by fair dice roll (unimportant what the value actually is)
	fakeRepositoryURL = "fake-repo"
)

func TestSignVerify(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	step := &pipeline.CommandStep{
		Command: "llamas",
		Plugins: pipeline.Plugins{
			{
				Source: "some-plugin#v1.0.0",
				Config: nil,
			},
			{
				Source: "another-plugin#v3.4.5",
				Config: map[string]any{"llama": "Kuzco"},
			},
		},
		Env: map[string]string{
			"CONTEXT": "cats",
			"DEPLOY":  "0",
		},
	}

	stepToSign := &commandStepWithInvariants{
		CommandStep:   *step,
		RepositoryURL: "fake-repo",
		// The pipeline containing all the steps can define some top-level env
		// vars that work like defaults for all steps.
		OuterEnv: map[string]string{
			"DEPLOY": "1",
		},
	}
	stepToVerify := &commandStepWithInvariants{
		CommandStep:   *step,
		RepositoryURL: "fake-repo",
		// The backend combines the pipeline and step envs and adds several new
		// env vars of its own, and returns that when serving up the job to run.
		OuterEnv: map[string]string{
			"CONTEXT": "cats",
			"DEPLOY":  "0",
			"MISC":    "llama drama",
		},
	}

	cases := []struct {
		name              string
		alg               jwa.SignatureAlgorithm
		expectedSignature string
	}{
		{
			name:              "EdDSA Ed25519",
			alg:               jwa.EdDSA(),
			expectedSignature: "eyJhbGciOiJFZERTQSIsImtpZCI6IlRFU1RfRE9fTk9UX1VTRSJ9..VvC3kr18HKN8me3NvSJcG6m-Kco54n-088kq8bqF5eNIZVqbtuMhIzw_pp8UltASUvUcEypPnZJ3eYjzOeIVDQ",
		},
		{
			name: "RSA-PSS 512",
			alg:  jwa.PS512(),
		},
		{
			name: "ECDSA P-512",
			alg:  jwa.ES512(),
		},
		{
			name: "ML-DSA-65",
			alg:  jwa.MLDSA65(),
		},
		{
			name: "ML-DSA-87",
			alg:  jwa.MLDSA87(),
		},
	}

	keyName := "TEST_DO_NOT_USE"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			wd, err := os.Getwd()
			if err != nil {
				t.Fatalf("os.Getwd() error = %v", err)
			}

			// We load the key from disk so that we can have deterministic signatures - key generation is non-deterministic,
			// but signature itself is deterministic across keys for HS512 and EdDSA.
			keyPath := path.Join(wd, "fixtures", "keys", tc.alg.String())

			pubPath := path.Join(keyPath, fmt.Sprintf("%s-public.json", keyName))
			privPath := path.Join(keyPath, fmt.Sprintf("%s-private.json", keyName))

			sKey, err := jwkutil.LoadKey(privPath, keyName)
			if err != nil {
				t.Fatalf("jwkutil.LoadKey(%v, %v) error = %v", privPath, keyName, err)
			}

			sig, err := Sign(ctx, sKey, stepToSign)
			if err != nil {
				t.Fatalf("Sign(ctx, sKey, %v) error = %v", stepToSign, err)
			}

			if sig.Algorithm != tc.alg.String() {
				t.Errorf("Signature.Algorithm = %v, want %v", sig.Algorithm, tc.alg)
			}

			if slices.Contains([]jwa.SignatureAlgorithm{jwa.EdDSA(), jwa.HS512()}, tc.alg) {
				// These algorithms are deterministic across keys, so we can check the signature value
				if sig.Value != tc.expectedSignature {
					t.Errorf("Signature.Value = %v, want %v", sig.Value, tc.expectedSignature)
				}
			}

			vKey, err := jwkutil.LoadKey(pubPath, keyName)
			if err != nil {
				t.Fatalf("jwkutil.LoadKey(%v, %v) error = %v", pubPath, keyName, err)
			}

			verifier := jwk.NewSet()
			if err := verifier.AddKey(vKey); err != nil {
				t.Fatalf("verifier.AddKey(%v) error = %v", vKey, err)
			}

			if err := Verify(ctx, sig, verifier, stepToVerify); err != nil {
				t.Errorf("Verify(ctx, %v, verifier, %v) = %v", sig, stepToVerify, err)
			}
		})
	}
}

var _ crypto.Signer = testECDSASigner{}

type testECDSASigner struct {
	privateKey crypto.PrivateKey
	publickKey crypto.PublicKey
	alg        jwa.KeyAlgorithm
}

func (m testECDSASigner) Public() crypto.PublicKey { return m.publickKey }

func (m testECDSASigner) Sign(rand io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	return ecdsa.SignASN1(rand, m.privateKey.(*ecdsa.PrivateKey), digest)
}

func (m testECDSASigner) Algorithm() (jwa.KeyAlgorithm, bool) {
	return m.alg, true
}

type identifiedSigner struct{ testECDSASigner }

func (identifiedSigner) KeyID() string { return keyID }

func TestVerifyCryptoSignerWithJWKS(t *testing.T) {
	private, public, err := jwkutil.NewKeyPair(keyID, jwa.ES512())
	if err != nil {
		t.Fatal(err)
	}
	jwkKey, _ := private.Key(0)
	priv, err := jwk.Export[*ecdsa.PrivateKey](jwkKey)
	if err != nil {
		t.Fatal(err)
	}
	signer := identifiedSigner{testECDSASigner{privateKey: priv, publickKey: &priv.PublicKey, alg: jwa.ES512()}}
	fields := testFields{"command": "echo hello"}
	sig, err := Sign(t.Context(), signer, fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(t.Context(), sig, public, fields); err != nil {
		t.Fatalf("verifying with the signer's public JWKS: %v", err)
	}
}

// testMLDSASigner hides its key behind crypto.Signer, the way a KMS key does.
type testMLDSASigner struct {
	key *mldsa.PrivateKey
	alg jwa.SignatureAlgorithm
}

func (s testMLDSASigner) Public() crypto.PublicKey { return s.key.PublicKey() }

func (s testMLDSASigner) Sign(rand io.Reader, message []byte, opts crypto.SignerOpts) ([]byte, error) {
	return s.key.Sign(rand, message, opts)
}

func (s testMLDSASigner) Algorithm() (jwa.KeyAlgorithm, bool) { return s.alg, true }

func (testMLDSASigner) KeyID() string { return keyID }

func TestSignVerifyMLDSACryptoSigner(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		alg    jwa.SignatureAlgorithm
		params mldsa.Parameters
	}{
		{jwa.MLDSA65(), mldsa.MLDSA65()},
		{jwa.MLDSA87(), mldsa.MLDSA87()},
	} {
		t.Run(tc.alg.String(), func(t *testing.T) {
			t.Parallel()

			key, err := mldsa.GenerateKey(tc.params)
			if err != nil {
				t.Fatalf("mldsa.GenerateKey(%v) error = %v", tc.params, err)
			}
			signer := testMLDSASigner{key: key, alg: tc.alg}

			fields := testFields{"command": "echo hello"}
			sig, err := Sign(t.Context(), signer, fields)
			if err != nil {
				t.Fatalf("Sign(ctx, signer, %v) error = %v", fields, err)
			}
			if sig.Algorithm != tc.alg.String() {
				t.Errorf("Signature.Algorithm = %v, want %v", sig.Algorithm, tc.alg)
			}

			if err := Verify(t.Context(), sig, signer, fields); err != nil {
				t.Errorf("Verify(ctx, %v, signer, %v) = %v", sig, fields, err)
			}

			pub, err := jwk.Import[jwk.Key](key.PublicKey())
			if err != nil {
				t.Fatalf("jwk.Import(public key) error = %v", err)
			}
			if err := pub.Set(jwk.KeyIDKey, keyID); err != nil {
				t.Fatalf("pub.Set(%q, %q) error = %v", jwk.KeyIDKey, keyID, err)
			}
			set := jwk.NewSet()
			if err := set.AddKey(pub); err != nil {
				t.Fatalf("set.AddKey(pub) error = %v", err)
			}
			if err := Verify(t.Context(), sig, set, fields); err != nil {
				t.Errorf("Verify(ctx, %v, public JWKS, %v) = %v", sig, fields, err)
			}

			tampered := testFields{"command": "echo pwned"}
			if err := Verify(t.Context(), sig, signer, tampered); err == nil {
				t.Errorf("Verify(ctx, %v, signer, %v) = nil, want an error", sig, tampered)
			}
		})
	}
}

func TestSignVerifyCryptoSigner(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	step := &pipeline.CommandStep{
		Command: "llamas",
		Plugins: pipeline.Plugins{
			{
				Source: "some-plugin#v1.0.0",
				Config: nil,
			},
			{
				Source: "another-plugin#v3.4.5",
				Config: map[string]any{"llama": "Kuzco"},
			},
		},
		Env: map[string]string{
			"CONTEXT": "cats",
			"DEPLOY":  "0",
		},
	}

	stepToSign := &commandStepWithInvariants{
		CommandStep:   *step,
		RepositoryURL: "fake-repo",
		// The pipeline containing all the steps can define some top-level env
		// vars that work like defaults for all steps.
		OuterEnv: map[string]string{
			"DEPLOY": "1",
		},
	}
	stepToVerify := &commandStepWithInvariants{
		CommandStep:   *step,
		RepositoryURL: "fake-repo",
		// The backend combines the pipeline and step envs and adds several new
		// env vars of its own, and returns that when serving up the job to run.
		OuterEnv: map[string]string{
			"CONTEXT": "cats",
			"DEPLOY":  "0",
			"MISC":    "llama drama",
		},
	}

	cases := []struct {
		name           string
		privateKeyPath string
		publicKeyPath  string
		alg            jwa.SignatureAlgorithm
	}{
		{
			name:           "should sign using crypto.Signer",
			privateKeyPath: filepath.Join("fixtures", "crypto_signer", "P256", "private.pem"),
			publicKeyPath:  filepath.Join("fixtures", "crypto_signer", "P256", "public.pem"),
			alg:            jwa.ES256(),
		},
		{
			name:           "should sign using crypto.Signer with ES512",
			privateKeyPath: filepath.Join("fixtures", "crypto_signer", "P512", "private.pem"),
			publicKeyPath:  filepath.Join("fixtures", "crypto_signer", "P512", "public.pem"),
			alg:            jwa.ES512(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			pemPrivateKey, err := os.ReadFile(tc.privateKeyPath)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) error = %v", tc.privateKeyPath, err)
			}

			block, _ := pem.Decode([]byte(pemPrivateKey))
			x509Encoded := block.Bytes
			privateKey, err := x509.ParseECPrivateKey(x509Encoded)
			if err != nil {
				t.Fatalf("x509.ParseECPrivateKey(%v) error = %v", x509Encoded, err)
			}

			pemPublicKey, err := os.ReadFile(tc.publicKeyPath)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) error = %v", tc.publicKeyPath, err)
			}

			blockPub, _ := pem.Decode([]byte(pemPublicKey))
			x509EncodedPub := blockPub.Bytes
			genericPublicKey, err := x509.ParsePKIXPublicKey(x509EncodedPub)
			if err != nil {
				t.Fatalf("x509.ParsePKIXPublicKey(%v) error = %v", x509EncodedPub, err)
			}

			publicKey := genericPublicKey.(*ecdsa.PublicKey)

			sKey := testECDSASigner{
				privateKey: privateKey,
				publickKey: publicKey,
				alg:        tc.alg,
			}

			sig, err := Sign(ctx, sKey, stepToSign)
			if err != nil {
				t.Fatalf("Sign(ctx, sKey, %v) error = %v", stepToSign, err)
			}

			if sig.Algorithm != tc.alg.String() {
				t.Errorf("Signature.Algorithm = %v, want %v", sig.Algorithm, tc.alg)
			}

			if err := Verify(ctx, sig, sKey, stepToVerify); err != nil {
				t.Errorf("Verify(ctx, %v, verifier, %v) = %v", sig, stepToVerify, err)
			}

		})
	}
}

type testFields map[string]any

func (m testFields) SignedFields() (map[string]any, error) { return m, nil }

func (m testFields) ValuesForFields(fields []string) (map[string]any, error) {
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		v, ok := m[f]
		if !ok {
			return nil, fmt.Errorf("unknown field %q", f)
		}
		out[f] = v
	}
	return out, nil
}

func TestSignConcatenatedFields(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Tests that Sign is resilient to concatenation.
	// Specifically, these maps should all have distinct "content". (If you
	// simply wrote the strings one after the other, they could be equal.)

	maps := []testFields{
		{
			"foo": "bar",
			"qux": "zap",
		},
		{
			"foob": "ar",
			"qu":   "xzap",
		},
		{
			"foo": "barquxzap",
		},
		{
			// Try really hard to fake matching content
			"foo": string([]byte{'b', 'a', 'r', 3, 0, 0, 0, 'q', 'u', 'x', 3, 0, 0, 0, 'z', 'a', 'p'}),
		},
	}

	sigs := make(map[string][]testFields)

	keyStr, keyAlg := "alpacas", jwa.HS256()
	signer, _, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	for _, m := range maps {
		sig, err := Sign(ctx, key, m)
		if err != nil {
			t.Fatalf("Sign(ctx, key, %v) error = %v", m, err)
		}

		sigs[sig.Value] = append(sigs[sig.Value], m)
	}

	if len(sigs) != len(maps) {
		t.Error("some of the maps signed to the same value:")
		for _, ms := range sigs {
			if len(ms) == 1 {
				continue
			}
			t.Logf("had same signature: %v", ms)
		}
	}
}

func TestUnknownAlgorithm(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	keyStr, keyAlg := "alpacas", jwa.HS256()
	signer, _, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	unknownAlg := jwa.NewSignatureAlgorithm("rot13")
	if err := key.Set(jwk.AlgorithmKey, unknownAlg); err != nil {
		t.Fatalf("key.Set(%q, %v) error = %v", jwk.AlgorithmKey, unknownAlg, err)
	}

	step := &commandStepWithInvariants{
		CommandStep: pipeline.CommandStep{
			Command: "llamas",
		},
	}

	if _, err := Sign(ctx, key, step); err == nil {
		t.Errorf("Sign(ctx, key, %v) = %v, want non-nil error", step, err)
	}
}

func TestVerifyBadSignature(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cs := &commandStepWithInvariants{CommandStep: pipeline.CommandStep{Command: "llamas"}}

	sig := &pipeline.Signature{
		Algorithm:    "HS256",
		SignedFields: []string{"command"},
		Value:        "YWxwYWNhcw==", // base64("alpacas")
	}

	keyStr, keyAlg := "alpacas", jwa.HS256()
	_, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	if err := Verify(ctx, sig, verifier, cs); err == nil {
		t.Errorf("Verify(ctx, sig, verifier, %v) = %v, want non-nil error", cs, err)
	}
}

func TestSignUnknownStep(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	steps := pipeline.Steps{
		&pipeline.UnknownStep{
			Contents: "secret third thing",
		},
	}

	keyStr, keyAlg := "alpacas", jwa.HS256()
	signer, _, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	if err := SignSteps(ctx, steps, key, ""); !errors.Is(err, errSigningRefusedUnknownStepType) {
		t.Errorf(`SignSteps(ctx, %v, key, "") = %v, want %v`, steps, err, errSigningRefusedUnknownStepType)
	}
}

func TestSignVerifySecrets(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cases := []struct {
		name            string
		step            *pipeline.CommandStep
		repositoryURL   string
		pipelineSecrets pipeline.Secrets
	}{
		{
			name: "step secrets only",
			step: &pipeline.CommandStep{
				Command: "llamas",
				Secrets: pipeline.Secrets{
					pipeline.Secret{Key: "SECRET_NAME", EnvironmentVariable: "SECRET_ENV_VAR"},
				},
			},
			repositoryURL:   fakeRepositoryURL,
			pipelineSecrets: pipeline.Secrets{},
		},
		{
			name: "pipeline and step secrets",
			step: &pipeline.CommandStep{
				Command: "llamas",
				Secrets: pipeline.Secrets{
					pipeline.Secret{Key: "SECRET_NAME", EnvironmentVariable: "SECRET_ENV_VAR"},
				},
			},
			repositoryURL: fakeRepositoryURL,
			pipelineSecrets: pipeline.Secrets{
				pipeline.Secret{Key: "SECRET_NAME", EnvironmentVariable: "SECRET_ENV_VAR"},
			},
		},
		{
			name: "pipeline only",
			step: &pipeline.CommandStep{
				Command: "llamas",
				Secrets: pipeline.Secrets{},
			},
			repositoryURL: fakeRepositoryURL,
			pipelineSecrets: pipeline.Secrets{
				pipeline.Secret{Key: "SECRET_NAME", EnvironmentVariable: "SECRET_ENV_VAR"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			keyStr, keyAlg := "alpacas", jwa.HS256()
			signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
			if err != nil {
				t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
			}

			key, ok := signer.Key(0)
			if !ok {
				t.Fatalf("signer.Key(0) = _, false, want true")
			}

			stepToSign := &commandStepWithInvariants{
				CommandStep:   *tc.step,
				RepositoryURL: tc.repositoryURL,
			}
			stepToVerify := &commandStepWithInvariants{
				CommandStep:   *tc.step,
				RepositoryURL: tc.repositoryURL,
			}

			sig, err := Sign(ctx, key, stepToSign)
			if err != nil {
				t.Fatalf("Sign(ctx, key, %v) error = %v", stepToSign, err)
			}

			if err := Verify(ctx, sig, verifier, stepToVerify); err != nil {
				t.Errorf("Verify(ctx, %v, verifier, %v) = %v", sig, stepToVerify, err)
			}
		})
	}
}

func TestSignVerifyArtifactPaths(t *testing.T) {
	t.Parallel()

	signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, "alpacas", jwa.HS256())
	if err != nil {
		t.Fatal(err)
	}
	key, _ := signer.Key(0)
	step := &pipeline.CommandStep{Command: "llamas", ArtifactPaths: []string{"logs/*.txt", "coverage/*.json"}}
	if err := SignSteps(t.Context(), pipeline.Steps{step}, key, fakeRepositoryURL, WithArtifactPathsSigning(true)); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(step.Signature.SignedFields, "artifact_paths") {
		t.Fatalf("signed fields = %v, want artifact_paths", step.Signature.SignedFields)
	}

	for _, tc := range []struct {
		name, input string
		valid       bool
	}{
		{"same paths as backend string", `{"command":"llamas","artifact_paths":"logs/*.txt;coverage/*.json"}`, true},
		{"backend drops trailing separator", `{"command":"llamas","artifact_paths":"logs/*.txt;coverage/*.json;"}`, true},
		{"same paths through alias", `{"command":"llamas","artifacts":["logs/*.txt","coverage/*.json"]}`, true},
		{"changed source", `{"command":"llamas","artifact_paths":"logs/*.txt;private.txt"}`, false},
		{"removed source", `{"command":"llamas"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verifyStep := new(pipeline.CommandStep)
			if err := verifyStep.UnmarshalJSON([]byte(tc.input)); err != nil {
				t.Fatal(err)
			}
			verifyStep.Signature = step.Signature
			err := VerifyStep(t.Context(), verifyStep, verifier, fakeRepositoryURL)
			if (err == nil) != tc.valid {
				t.Fatalf("VerifyStep() error = %v, want valid = %t", err, tc.valid)
			}
		})
	}

	// An older signature that didn't cover artifact paths remains valid.
	legacy := &pipeline.CommandStep{Command: step.Command, ArtifactPaths: []string{"logs/*.txt"}}
	if err := SignSteps(t.Context(), pipeline.Steps{legacy}, key, fakeRepositoryURL); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(legacy.Signature.SignedFields, "artifact_paths") {
		t.Fatalf("legacy signature unexpectedly contains artifact_paths: %v", legacy.Signature.SignedFields)
	}
	if err := VerifyStep(t.Context(), legacy, verifier, fakeRepositoryURL); err != nil {
		t.Fatalf("legacy signature rejected: %v", err)
	}

	// Opt-in signs absence too, so an editor cannot add an upload source.
	noPaths := &pipeline.CommandStep{Command: step.Command}
	if err := SignSteps(t.Context(), pipeline.Steps{noPaths}, key, fakeRepositoryURL, WithArtifactPathsSigning(true)); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(noPaths.Signature.SignedFields, "artifact_paths") {
		t.Fatalf("signed fields without paths = %v, want artifact_paths", noPaths.Signature.SignedFields)
	}
	noPaths.ArtifactPaths = []string{"private.txt"}
	if err := VerifyStep(t.Context(), noPaths, verifier, fakeRepositoryURL); err == nil {
		t.Fatal("added artifact path verified against a signature covering no paths")
	}

	// Programmatic callers must not silently sign absence while marshaling an
	// upload source from the old inline field.
	oldModel := &pipeline.CommandStep{Command: step.Command, RemainingFields: map[string]any{"artifact_paths": "private.txt"}}
	if err := SignSteps(t.Context(), pipeline.Steps{oldModel}, key, fakeRepositoryURL, WithArtifactPathsSigning(true)); err == nil {
		t.Fatal("signed an empty path value despite an inline upload source")
	}
	oldModel.Signature = noPaths.Signature
	if err := VerifyStep(t.Context(), oldModel, verifier, fakeRepositoryURL); err == nil {
		t.Fatal("verified an empty path value despite an inline upload source")
	}
}

func TestSignVerifyCheckout(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cases := []struct {
		name string
		step *pipeline.CommandStep
	}{
		{
			name: "skip true",
			step: &pipeline.CommandStep{
				Command:  "llamas",
				Checkout: &pipeline.Checkout{Skip: ptr(true)},
			},
		},
		{
			name: "skip false",
			step: &pipeline.CommandStep{
				Command:  "llamas",
				Checkout: &pipeline.Checkout{Skip: ptr(false)},
			},
		},
		{
			name: "submodules only",
			step: &pipeline.CommandStep{
				Command:  "llamas",
				Checkout: &pipeline.Checkout{Submodules: ptr(true)},
			},
		},
		{
			name: "skip and submodules",
			step: &pipeline.CommandStep{
				Command:  "llamas",
				Checkout: &pipeline.Checkout{Skip: ptr(false), Submodules: ptr(true)},
			},
		},
		{
			name: "flags only",
			step: &pipeline.CommandStep{
				Command: "llamas",
				Checkout: &pipeline.Checkout{
					Flags: &pipeline.CheckoutFlags{
						Clone: ptr("--depth 1"),
						Fetch: ptr("--prune"),
					},
				},
			},
		},
		{
			name: "remaining fields only",
			step: &pipeline.CommandStep{
				Command: "llamas",
				Checkout: &pipeline.Checkout{
					RemainingFields: map[string]any{"future_field": "value"},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			keyStr, keyAlg := "alpacas", jwa.HS256()
			signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
			if err != nil {
				t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
			}

			key, ok := signer.Key(0)
			if !ok {
				t.Fatalf("signer.Key(0) = _, false, want true")
			}

			toSign := &commandStepWithInvariants{
				CommandStep:   *tc.step,
				RepositoryURL: fakeRepositoryURL,
			}
			toVerify := &commandStepWithInvariants{
				CommandStep:   *tc.step,
				RepositoryURL: fakeRepositoryURL,
			}

			sig, err := Sign(ctx, key, toSign)
			if err != nil {
				t.Fatalf("Sign(ctx, key, %v) error = %v", toSign, err)
			}

			if !slices.Contains(sig.SignedFields, "checkout") {
				t.Errorf("sig.SignedFields = %v, want it to contain %q", sig.SignedFields, "checkout")
			}

			if err := Verify(ctx, sig, verifier, toVerify); err != nil {
				t.Errorf("Verify(ctx, %v, verifier, %v) = %v", sig, toVerify, err)
			}
		})
	}
}

// TestSignVerifyCheckoutTamperDetection asserts that swapping checkout values
// between sign and verify fails verification, so the signer can't be ignored
// at the agent.
func TestSignVerifyCheckoutTamperDetection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	signStep := &pipeline.CommandStep{
		Command:  "llamas",
		Checkout: &pipeline.Checkout{Skip: ptr(true)},
	}
	verifyStep := &pipeline.CommandStep{
		Command:  "llamas",
		Checkout: &pipeline.Checkout{Skip: ptr(false)},
	}

	keyStr, keyAlg := "alpacas", jwa.HS256()
	signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	sig, err := Sign(ctx, key, &commandStepWithInvariants{CommandStep: *signStep, RepositoryURL: fakeRepositoryURL})
	if err != nil {
		t.Fatalf("Sign error = %v", err)
	}

	err = Verify(ctx, sig, verifier, &commandStepWithInvariants{CommandStep: *verifyStep, RepositoryURL: fakeRepositoryURL})
	if err == nil {
		t.Fatalf("Verify error = nil, want non-nil for tampered checkout")
	}
}

// TestSignVerifyCheckoutFlagsTamperDetection asserts that mutating a leaf of
// Checkout.Flags between sign and verify fails verification. Mirrors the Skip
// tamper test for the nested Flags shape, which goes through a different code
// path in EmptyToNilPtr / signature hashing.
func TestSignVerifyCheckoutFlagsTamperDetection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	signStep := &pipeline.CommandStep{
		Command: "llamas",
		Checkout: &pipeline.Checkout{
			Flags: &pipeline.CheckoutFlags{Clone: ptr("--depth 1")},
		},
	}
	verifyStep := &pipeline.CommandStep{
		Command: "llamas",
		Checkout: &pipeline.Checkout{
			Flags: &pipeline.CheckoutFlags{Clone: ptr("--depth 50")},
		},
	}

	keyStr, keyAlg := "alpacas", jwa.HS256()
	signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	sig, err := Sign(ctx, key, &commandStepWithInvariants{CommandStep: *signStep, RepositoryURL: fakeRepositoryURL})
	if err != nil {
		t.Fatalf("Sign error = %v", err)
	}

	err = Verify(ctx, sig, verifier, &commandStepWithInvariants{CommandStep: *verifyStep, RepositoryURL: fakeRepositoryURL})
	if err == nil {
		t.Fatalf("Verify error = nil, want non-nil for tampered checkout.flags.clone")
	}
}

// TestSignVerifyCheckoutRemainingFieldsTamperDetection asserts that mutating
// an inline RemainingFields value between sign and verify fails verification.
// RemainingFields goes through inlineFriendlyMarshalJSON's inline-merge path
// rather than the named-field path the Skip and Flags tamper tests exercise,
// so a refactor that drops inline merging from the canonical payload would
// pass those tests but fail this one.
func TestSignVerifyCheckoutRemainingFieldsTamperDetection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	signStep := &pipeline.CommandStep{
		Command: "llamas",
		Checkout: &pipeline.Checkout{
			RemainingFields: map[string]any{"future_field": "v1"},
		},
	}
	verifyStep := &pipeline.CommandStep{
		Command: "llamas",
		Checkout: &pipeline.Checkout{
			RemainingFields: map[string]any{"future_field": "v2"},
		},
	}

	keyStr, keyAlg := "alpacas", jwa.HS256()
	signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	sig, err := Sign(ctx, key, &commandStepWithInvariants{CommandStep: *signStep, RepositoryURL: fakeRepositoryURL})
	if err != nil {
		t.Fatalf("Sign error = %v", err)
	}

	err = Verify(ctx, sig, verifier, &commandStepWithInvariants{CommandStep: *verifyStep, RepositoryURL: fakeRepositoryURL})
	if err == nil {
		t.Fatalf("Verify error = nil, want non-nil for tampered checkout.RemainingFields")
	}
}

// TestVerifyLegacySignatureWithCheckoutFails asserts that a signature whose
// signed_fields omits "checkout" fails to verify a step that now carries
// non-empty Checkout data. This pins the operator-facing promise from the
// README "Checkout" section ("Pipelines signed before checkout was a signed
// field will fail to verify if the step now carries any non-empty Checkout
// data"); re-signing is the documented remediation.
func TestVerifyLegacySignatureWithCheckoutFails(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Sign with no checkout (the pre-#73 state).
	signStep := &pipeline.CommandStep{Command: "llamas"}
	// Verify with the same step but carrying checkout data (e.g. a pipeline
	// that always had `submodules: true` but was signed before checkout was
	// part of the signed payload).
	verifyStep := &pipeline.CommandStep{
		Command:  "llamas",
		Checkout: &pipeline.Checkout{Submodules: ptr(true)},
	}

	keyStr, keyAlg := "alpacas", jwa.HS256()
	signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
	if err != nil {
		t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	sig, err := Sign(ctx, key, &commandStepWithInvariants{CommandStep: *signStep, RepositoryURL: fakeRepositoryURL})
	if err != nil {
		t.Fatalf("Sign error = %v", err)
	}

	if slices.Contains(sig.SignedFields, "checkout") {
		t.Fatalf("sig.SignedFields = %v, want it to NOT contain %q (sign step has no checkout)", sig.SignedFields, "checkout")
	}

	err = Verify(ctx, sig, verifier, &commandStepWithInvariants{CommandStep: *verifyStep, RepositoryURL: fakeRepositoryURL})
	if err == nil {
		t.Fatalf("Verify error = nil, want error citing missing 'checkout' field")
	}
	if !strings.Contains(err.Error(), "checkout") {
		t.Errorf("Verify error = %q, want it to mention 'checkout'", err.Error())
	}
}

func TestSignVerifyEnv(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cases := []struct {
		name          string
		step          *pipeline.CommandStep
		repositoryURL string
		pipelineEnv   map[string]string
		verifyEnv     map[string]string
	}{
		{
			name: "step env only",
			step: &pipeline.CommandStep{
				Command: "llamas",
				Env: map[string]string{
					"CONTEXT": "cats",
					"DEPLOY":  "0",
				},
			},
			repositoryURL: fakeRepositoryURL,
			verifyEnv: map[string]string{
				"CONTEXT": "cats",
				"DEPLOY":  "0",
				"MISC":    "apple",
			},
		},
		{
			name: "pipeline env only",
			step: &pipeline.CommandStep{
				Command: "llamas",
			},
			pipelineEnv: map[string]string{
				"CONTEXT": "cats",
				"DEPLOY":  "0",
			},
			repositoryURL: fakeRepositoryURL,
			verifyEnv: map[string]string{
				"CONTEXT": "cats",
				"DEPLOY":  "0",
				"MISC":    "apple",
			},
		},
		{
			name: "step and pipeline env",
			step: &pipeline.CommandStep{
				Command: "llamas",
				Env: map[string]string{
					"CONTEXT": "cats",
					"DEPLOY":  "0",
				},
			},
			repositoryURL: fakeRepositoryURL,
			pipelineEnv: map[string]string{
				"CONTEXT": "dogs",
				"DEPLOY":  "1",
			},
			verifyEnv: map[string]string{
				"CONTEXT": "dogs",
				"DEPLOY":  "1",
				"MISC":    "apple",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			keyStr, keyAlg := "alpacas", jwa.HS256()
			signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
			if err != nil {
				t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
			}

			key, ok := signer.Key(0)
			if !ok {
				t.Fatalf("signer.Key(0) = _, false, want true")
			}

			stepToSign := &commandStepWithInvariants{
				CommandStep:   *tc.step,
				RepositoryURL: tc.repositoryURL,
				OuterEnv:      tc.pipelineEnv,
			}
			stepToVerify := &commandStepWithInvariants{
				CommandStep:   *tc.step,
				RepositoryURL: tc.repositoryURL,
				OuterEnv:      tc.verifyEnv,
			}

			sig, err := Sign(ctx, key, stepToSign)
			if err != nil {
				t.Fatalf("Sign(ctx, key, %v) error = %v", stepToSign, err)
			}

			if err := Verify(ctx, sig, verifier, stepToVerify); err != nil {
				t.Errorf("Verify(ctx, %v, verifier, %v) = %v", sig, stepToVerify, err)
			}
		})
	}
}

func TestSignVerify_NilVsEmpty(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cases := []struct {
		name       string
		stepSign   *pipeline.CommandStep
		stepVerify *pipeline.CommandStep
	}{
		{
			name: "env both non-empty",
			stepSign: &pipeline.CommandStep{
				Command: "llamas",
				Env: map[string]string{
					"CONTEXT": "cats",
					"DEPLOY":  "0",
				},
			},
			stepVerify: &pipeline.CommandStep{
				Command: "llamas",
				Env: map[string]string{
					"CONTEXT": "cats",
					"DEPLOY":  "0",
				},
			},
		},
		{
			name:       "env sign nil verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Env: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Env: nil},
		},
		{
			name:       "env sign empty verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Env: map[string]string{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Env: nil},
		},
		{
			name:       "env sign nil verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Env: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Env: map[string]string{}},
		},
		{
			name:       "env sign empty verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Env: map[string]string{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Env: map[string]string{}},
		},
		{
			name:       "plugins sign nil verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Plugins: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Plugins: nil},
		},
		{
			name:       "plugins sign nil verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Plugins: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Plugins: pipeline.Plugins{}},
		},
		{
			name:       "plugins sign empty verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Plugins: pipeline.Plugins{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Plugins: nil},
		},
		{
			name:       "plugins sign empty verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Plugins: pipeline.Plugins{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Plugins: pipeline.Plugins{}},
		},
		{
			name:       "matrix sign nil verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Matrix: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Matrix: nil},
		},
		{
			name:       "matrix sign nil verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Matrix: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Matrix: &pipeline.Matrix{}},
		},
		{
			name:       "matrix sign empty verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Matrix: &pipeline.Matrix{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Matrix: nil},
		},
		{
			name:       "matrix sign empty verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Matrix: &pipeline.Matrix{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Matrix: &pipeline.Matrix{}},
		},
		{
			name:       "checkout sign nil verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Checkout: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Checkout: nil},
		},
		{
			name:       "checkout sign nil verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Checkout: nil},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Checkout: &pipeline.Checkout{}},
		},
		{
			name:       "checkout sign empty verify nil",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Checkout: &pipeline.Checkout{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Checkout: nil},
		},
		{
			name:       "checkout sign empty verify empty",
			stepSign:   &pipeline.CommandStep{Command: "llamas", Checkout: &pipeline.Checkout{}},
			stepVerify: &pipeline.CommandStep{Command: "llamas", Checkout: &pipeline.Checkout{}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			keyStr, keyAlg := "alpacas", jwa.HS256()
			signer, verifier, err := jwkutil.NewSymmetricKeyPairFromString(keyID, keyStr, keyAlg)
			if err != nil {
				t.Fatalf("jwkutil.NewSymmetricKeyPairFromString(%q, %q, %q) error = %v", keyID, keyStr, keyAlg, err)
			}

			key, ok := signer.Key(0)
			if !ok {
				t.Fatalf("signer.Key(0) = _, false, want true")
			}

			toSign := &commandStepWithInvariants{
				CommandStep:   *tc.stepSign,
				RepositoryURL: fakeRepositoryURL,
			}
			toVerify := &commandStepWithInvariants{
				CommandStep:   *tc.stepVerify,
				RepositoryURL: fakeRepositoryURL,
			}

			sig, err := Sign(ctx, key, toSign)
			if err != nil {
				t.Fatalf("Sign(ctx, key, %v) error = %v", toSign, err)
			}

			if err := Verify(ctx, sig, verifier, toVerify); err != nil {
				t.Errorf("Verify(ctx, %v, verifier, %v) = %v", sig, toVerify, err)
			}
		})
	}
}

func TestSignatureStability(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// The idea here is to sign and verify a step that is likely to encode in a
	// non-stable way if there are ordering bugs.

	pluginSubCfg := make(map[string]any)
	pluginCfg := map[string]any{
		"subcfg": pluginSubCfg,
	}
	step := &pipeline.CommandStep{
		Command: "echo 'hello friend'",
		Env:     make(map[string]string),
		Plugins: pipeline.Plugins{&pipeline.Plugin{
			Source: "huge-config#v1.0.0",
			Config: pluginCfg,
		}},
	}

	env := make(map[string]string)

	// there are n! permutations of n items, but only one is correct
	// 128! is absurdly large, and we fill four maps...
	for range 128 {
		env[fmt.Sprintf("VAR%08x", rand.Uint32())] = fmt.Sprintf("VAL%08x", rand.Uint32())
		step.Env[fmt.Sprintf("VAR%08x", rand.Uint32())] = fmt.Sprintf("VAL%08x", rand.Uint32())
		pluginCfg[fmt.Sprintf("key%08x", rand.Uint32())] = fmt.Sprintf("value%08x", rand.Uint32())
		pluginSubCfg[fmt.Sprintf("key%08x", rand.Uint32())] = fmt.Sprintf("value%08x", rand.Uint32())
	}

	keyAlg := jwa.ES512()
	signer, verifier, err := jwkutil.NewKeyPair(keyID, keyAlg)
	if err != nil {
		t.Fatalf("jwk.NewKeyPair(%q, %q) error = %v", keyID, keyAlg, err)
	}

	key, ok := signer.Key(0)
	if !ok {
		t.Fatalf("signer.Key(0) = _, false, want true")
	}

	stepWithInvariants := &commandStepWithInvariants{
		CommandStep:   *step,
		RepositoryURL: fakeRepositoryURL,
		OuterEnv:      env,
	}

	sig, err := Sign(ctx, key, stepWithInvariants)
	if err != nil {
		t.Fatalf("Sign(ctx, key, %v) error = %v", stepWithInvariants, err)
	}

	if err := Verify(ctx, sig, verifier, stepWithInvariants); err != nil {
		t.Errorf("Verify(ctx, %v, verifier, %v) = %v", sig, stepWithInvariants, err)
	}
}

func TestDebugSigning(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	step := &pipeline.CommandStep{
		Command: "llamas",
		Plugins: pipeline.Plugins{
			{
				Source: "some-plugin#v1.0.0",
				Config: nil,
			},
			{
				Source: "another-plugin#v3.4.5",
				Config: map[string]any{"llama": "Kuzco"},
			},
		},
		Env: map[string]string{
			"CONTEXT": "cats",
			"DEPLOY":  "0",
		},
	}
	// The pipeline-level env that the agent uploads:
	signEnv := map[string]string{
		"DEPLOY": "1",
	}

	stepWithInvariants := &commandStepWithInvariants{
		CommandStep:   *step,
		RepositoryURL: "fake-repo",
		OuterEnv:      signEnv,
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd() error = %v", err)
	}

	// We load the key from disk so that we can have deterministic signatures - key generation is non-deterministic,
	// but signature itself is deterministic across keys for HS512 and EdDSA.
	keyPath := path.Join(wd, "fixtures", "keys", jwa.EdDSA().String())

	keyName := "TEST_DO_NOT_USE"
	privPath := path.Join(keyPath, fmt.Sprintf("%s-private.json", keyName))

	sKey, err := jwkutil.LoadKey(privPath, keyName)
	if err != nil {
		t.Fatalf("jwkutil.LoadKey(%q, %q) error = %v", privPath, keyName, err)
	}

	// Test that step payload is not logged when debugSigning is false
	logger := &fakeLogger{}
	_, err = Sign(ctx, sKey, stepWithInvariants, WithDebugSigning(false), WithLogger(logger))
	if err != nil {
		t.Fatalf("Sign(ctx, sKey, %v, WithEnv(%v), WithDebugSigning(false), WithLogger(logger)) error = %v", stepWithInvariants, signEnv, err)
	}

	logged := logger.buf.String()
	if want := "Public Key Thumbprint (sha256)"; !strings.Contains(logged, want) {
		t.Errorf("logger.buf.String() = %q, missing %q", logged, want)
	}
	if want := "Signed Step"; strings.Contains(logged, want) {
		t.Errorf("logger.buf.String() = %q, contains %q", logged, want)
	}

	// Test that step payload is logged when debugSigning is true
	logger = &fakeLogger{}
	_, err = Sign(ctx, sKey, stepWithInvariants, WithDebugSigning(true), WithLogger(logger))
	if err != nil {
		t.Fatalf("Sign(ctx, sKey, %v, WithEnv(%v), WithDebugSigning(true), WithLogger(logger)) error = %v", stepWithInvariants, signEnv, err)
	}

	logged = logger.buf.String()
	if want := "Public Key Thumbprint (sha256)"; !strings.Contains(logged, want) {
		t.Errorf("logger.buf.String() = %q, missing %q", logged, want)
	}
	if want := "Signed Step"; !strings.Contains(logged, want) {
		t.Errorf("logger.buf.String() = %q, missing %q", logged, want)
	}
}

type fakeLogger struct {
	buf strings.Builder
}

func (l *fakeLogger) Debug(f string, v ...any) {
	fmt.Fprintf(&l.buf, f, v...)
}
