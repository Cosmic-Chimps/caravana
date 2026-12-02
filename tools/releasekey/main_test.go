package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeygenSignVerify(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "release.key")
	line, err := keygen(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(keyFile); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the key file should be 0600: %v %v", fi, err)
	}
	if _, err := keygen(keyFile); err == nil {
		t.Fatal("keygen should refuse a file that exists")
	}
	// The public line is what the installer's pattern accepts (deploy/install/install.sh, key_ok).
	if !strings.HasPrefix(line, "MCowBQYDK2VwAyEA") || len(line) != 60 {
		t.Fatalf("public line %q isn't an Ed25519 SubjectPublicKeyInfo in base64", line)
	}

	priv, err := readPrivate(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := publicLine(priv); got != line {
		t.Fatalf("public: %q, keygen printed %q", got, line)
	}

	sums := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sums, []byte("abc  install.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := signFile(priv, sums); err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(sums + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	der, _ := base64.StdEncoding.DecodeString(line)
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(pub.(ed25519.PublicKey), []byte("abc  install.sh\n"), sig) {
		t.Fatal("the signature doesn't verify")
	}
}

func TestReadPrivateRefuses(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"not pem":    "hello",
		"public pem": "-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA\n-----END PUBLIC KEY-----\n",
	} {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-"))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readPrivate(path); err == nil {
			t.Errorf("%s: readPrivate should fail", name)
		}
	}
}

// TestOpenSSLVerifies checks the formats against openssl, which the installer and the updater use:
// a key openssl made signs here, and openssl checks the signature with the public line as PEM. It is
// skipped where openssl can't (macOS's LibreSSL; OpenSSL before 3.0 has no -rawin).
func TestOpenSSLVerifies(t *testing.T) {
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("no openssl")
	}
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "release.key")
	if out, err := exec.Command(openssl, "genpkey", "-algorithm", "ed25519", "-out", keyFile).CombinedOutput(); err != nil {
		t.Skipf("this openssl can't make an Ed25519 key: %s", out)
	}
	priv, err := readPrivate(keyFile)
	if err != nil {
		t.Fatalf("a key openssl made: %v", err)
	}
	line, err := publicLine(priv)
	if err != nil {
		t.Fatal(err)
	}
	sums := filepath.Join(dir, "SHA256SUMS")
	if err := os.WriteFile(sums, []byte("abc  install.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := signFile(priv, sums); err != nil {
		t.Fatal(err)
	}
	pubFile := filepath.Join(dir, "release-key.pub")
	var pubPEM bytes.Buffer
	der, _ := base64.StdEncoding.DecodeString(line)
	_ = pem.Encode(&pubPEM, &pem.Block{Type: "PUBLIC KEY", Bytes: der})
	if err := os.WriteFile(pubFile, pubPEM.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	verify := func() ([]byte, error) {
		return exec.Command(openssl, "pkeyutl", "-verify", "-pubin", "-inkey", pubFile, "-rawin",
			"-in", sums, "-sigfile", sums+".sig").CombinedOutput()
	}
	if out, err := verify(); err != nil {
		if strings.Contains(string(out), "rawin") {
			t.Skipf("this openssl has no -rawin: %s", out)
		}
		t.Fatalf("openssl should verify the signature: %v\n%s", err, out)
	}
	if err := os.WriteFile(sums, []byte("abd  install.sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := verify(); err == nil {
		t.Fatalf("openssl should refuse a changed file:\n%s", out)
	}
}
