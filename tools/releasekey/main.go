// Command releasekey makes and uses the key that signs Caravana's releases. tools/release.sh runs it;
// the release workflow signs with the key kept in the repository secret CARAVANA_RELEASE_KEY.
//
//	go run ./tools/releasekey keygen FILE        # a new private key in FILE (0600); prints its public key
//	go run ./tools/releasekey public FILE        # the public key of the private key in FILE, as one line
//	go run ./tools/releasekey sign KEYFILE FILE  # FILE.sig: the signature of FILE
//
// The key is Ed25519. The private key is a PKCS#8 PEM file, the format `openssl genpkey -algorithm
// ed25519` writes. The public key line is the base64 of its SubjectPublicKeyInfo, the body of the PEM
// file deploy/install/release-key.pub; the installer and the updater carry that line and check a
// signature with openssl, which reads the same formats:
//
//	openssl pkeyutl -verify -pubin -inkey release-key.pub -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig
//
// The signature file holds the 64 bytes of the Ed25519 signature, nothing else.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "releasekey:", err)
		os.Exit(2)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "keygen":
		line, err := keygen(args[1])
		if err != nil {
			return err
		}
		fmt.Println(line)
	case len(args) == 2 && args[0] == "public":
		key, err := readPrivate(args[1])
		if err != nil {
			return err
		}
		line, err := publicLine(key)
		if err != nil {
			return err
		}
		fmt.Println(line)
	case len(args) == 3 && args[0] == "sign":
		key, err := readPrivate(args[1])
		if err != nil {
			return err
		}
		return signFile(key, args[2])
	default:
		return errors.New("usage: releasekey keygen FILE | public FILE | sign KEYFILE FILE")
	}
	return nil
}

// keygen writes a new private key to path, which must not exist yet, and returns its public line.
func keygen(path string) (string, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("make a key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", fmt.Errorf("encode the key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("write the key: %w", err)
	}
	err = pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("write the key %s: %w", path, err)
	}
	return publicLine(priv)
}

// readPrivate reads an Ed25519 private key from a PKCS#8 PEM file.
func readPrivate(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the key: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("%s isn't a PEM private key (BEGIN PRIVATE KEY)", path)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("read the key %s: %w", path, err)
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s isn't an Ed25519 key", path)
	}
	return priv, nil
}

// publicLine is the base64 of the key's SubjectPublicKeyInfo: the body of its public PEM file.
func publicLine(priv ed25519.PrivateKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(priv.Public())
	if err != nil {
		return "", fmt.Errorf("encode the public key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(der), nil
}

// signFile writes path+".sig", the Ed25519 signature of the file's bytes.
func signFile(priv ed25519.PrivateKey, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read the file to sign: %w", err)
	}
	if err := os.WriteFile(path+".sig", ed25519.Sign(priv, data), 0o644); err != nil {
		return fmt.Errorf("write the signature: %w", err)
	}
	return nil
}
